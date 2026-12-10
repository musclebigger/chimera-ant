package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Trigger produces tasks over time. It covers both trigger styles:
//
//   - interval triggers keep the last fire time in the cursor and return a
//     task whenever enough time has passed;
//   - event triggers keep a watermark of the last event they consumed in the
//     cursor and return one task per newer event.
//
// The engine calls Poll once when the trigger starts and then every Interval.
// It submits the returned tasks and, only if all were accepted, stores next as
// the new cursor — persistently when the engine has a Store. A crash between
// the two re-delivers the batch, so give tasks deterministic IDs (derived from
// the event or the fire time): resubmitting a known ID is silently skipped,
// which makes each fire take effect exactly once.
type Trigger interface {
	// Name identifies the trigger; it must be unique within an engine and
	// stable across restarts, since it keys the cursor.
	Name() string
	// Interval is the polling period. It must be positive.
	Interval() time.Duration
	// Poll returns the tasks due now and the cursor to store after they are
	// submitted. cursor is the last stored value, or "" on the very first poll.
	Poll(ctx context.Context, now time.Time, cursor string) (tasks []Task, next string, err error)
}

type triggerRun struct {
	t      Trigger
	cancel context.CancelFunc // nil until launched
	done   chan struct{}      // closed when the trigger goroutine exits; nil until launched
}

// AddTrigger registers t. Triggers added before Start begin with it; added
// later, they begin immediately.
func (e *Engine) AddTrigger(t Trigger) error {
	if t == nil || t.Name() == "" || t.Interval() <= 0 {
		return errors.New("orchestrator: trigger needs a name and a positive interval")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.phase == phaseStopped {
		return ErrStopped
	}
	if _, dup := e.triggers[t.Name()]; dup {
		return fmt.Errorf("orchestrator: duplicate trigger %q", t.Name())
	}
	tr := &triggerRun{t: t}
	e.triggers[t.Name()] = tr
	if e.phase == phaseRunning {
		e.launchTriggerLocked(tr)
	}
	return nil
}

// RemoveTrigger unregisters a trigger and returns once it has stopped: no poll
// of it is running and none will start. Its cursor is kept, so a trigger added
// later under the same name continues where this one stopped. It must not be
// called from the trigger's own Poll.
func (e *Engine) RemoveTrigger(name string) error {
	e.mu.Lock()
	tr, ok := e.triggers[name]
	if !ok {
		e.mu.Unlock()
		return fmt.Errorf("orchestrator: unknown trigger %q", name)
	}
	delete(e.triggers, name)
	if tr.cancel != nil {
		tr.cancel()
	}
	e.mu.Unlock()
	if tr.done != nil {
		<-tr.done
	}
	return nil
}

func (e *Engine) launchTriggerLocked(tr *triggerRun) {
	ctx, cancel := context.WithCancel(e.root)
	tr.cancel, tr.done = cancel, make(chan struct{})
	e.wg.Go(func() {
		defer close(tr.done)
		defer cancel()
		e.runTrigger(ctx, tr.t)
	})
}

func (e *Engine) runTrigger(ctx context.Context, t Trigger) {
	ticker := time.NewTicker(t.Interval())
	defer ticker.Stop()
	for {
		e.fire(ctx, t)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (e *Engine) fire(ctx context.Context, t Trigger) {
	key := "trigger/" + t.Name()
	cursor, err := e.getCursor(ctx, key)
	if err != nil {
		e.triggerError(ctx, t, err)
		return
	}
	tasks, next, err := t.Poll(ctx, time.Now(), cursor)
	if err != nil {
		e.triggerError(ctx, t, err)
		return
	}
	for _, task := range tasks {
		if _, err := e.Submit(task); err != nil && !errors.Is(err, ErrDuplicateID) {
			e.triggerError(ctx, t, err)
			return // cursor not advanced: the batch is retried next tick
		}
	}
	if next != cursor {
		if err := e.setCursor(ctx, key, next); err != nil {
			e.triggerError(ctx, t, err)
		}
	}
}

// triggerError reports a trigger failure unless it is just the trigger or the
// engine stopping.
func (e *Engine) triggerError(ctx context.Context, t Trigger, err error) {
	if ctx.Err() != nil || errors.Is(err, ErrStopped) {
		return
	}
	e.cfg.onError(fmt.Errorf("orchestrator: trigger %q: %w", t.Name(), err))
}

func (e *Engine) getCursor(ctx context.Context, key string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.store == nil {
		return e.cursors[key], nil
	}
	return e.cfg.store.GetCursor(ctx, key)
}

func (e *Engine) setCursor(ctx context.Context, key, value string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.store == nil {
		e.cursors[key] = value
		return nil
	}
	return e.cfg.store.SetCursor(ctx, key, value)
}
