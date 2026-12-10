package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var _ Orchestrator = (*Engine)(nil)

// Submit registers t and queues it. It fails with ErrDuplicateID if a task
// with the same ID is known — including finished tasks not yet forgotten,
// which makes submission with deterministic IDs idempotent.
func (e *Engine) Submit(t Task) (string, error) {
	if t.Timeout < 0 || t.MaxAttempts < 0 {
		return "", errors.New("orchestrator: negative Timeout or MaxAttempts")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.liveLocked(); err != nil {
		return "", err
	}
	if t.ID == "" {
		t.ID = e.cfg.newID()
	}
	if _, dup := e.tasks[t.ID]; dup {
		return "", ErrDuplicateID
	}
	en := &entry{
		snap: Snapshot{Task: t.clone(), EnqueuedAt: time.Now()},
		done: make(chan struct{}),
	}
	e.tasks[t.ID] = en
	e.enqueueLocked(en)
	e.setStateLocked(en, StateQueued)
	e.dispatchLocked()
	return t.ID, nil
}

// Pause implements Orchestrator.
func (e *Engine) Pause(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.tasks[id]
	if !ok {
		return ErrNotFound
	}
	switch {
	case en.snap.State.IsTerminal():
		return ErrTerminal
	case en.active:
		switch en.intent {
		case intentCancel, intentTimeout:
			return ErrTerminal
		case intentNone:
			en.intent = intentPause
			en.cancel(CausePaused)
		}
		en.resumeOnPark = false
		return nil
	case en.snap.State == StatePaused:
		return nil
	default: // queued
		e.dequeueLocked(en)
		e.setStateLocked(en, StatePaused)
		return nil
	}
}

// Resume implements Orchestrator.
func (e *Engine) Resume(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.tasks[id]
	if !ok {
		return ErrNotFound
	}
	switch {
	case en.snap.State.IsTerminal():
		return ErrTerminal
	case en.active && en.intent == intentPause:
		en.resumeOnPark = true
		return nil
	case en.active || en.snap.State != StatePaused:
		return ErrNotPaused
	}
	if err := e.liveLocked(); err != nil {
		return err
	}
	e.enqueueLocked(en)
	e.setStateLocked(en, StateQueued)
	e.dispatchLocked()
	return nil
}

// Cancel implements Orchestrator.
func (e *Engine) Cancel(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.tasks[id]
	if !ok {
		return ErrNotFound
	}
	switch {
	case en.snap.State.IsTerminal():
		return ErrTerminal
	case en.active:
		switch en.intent {
		case intentTimeout:
			return ErrTerminal
		case intentNone:
			en.cancel(CauseCancelled)
		}
		en.intent = intentCancel
		return nil
	default: // queued or paused
		e.dequeueLocked(en)
		e.finishLocked(en, StateCancelled, en.snap.Output, CauseCancelled.Error())
		return nil
	}
}

// Get implements Orchestrator.
func (e *Engine) Get(id string) (Snapshot, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.tasks[id]
	if !ok {
		return Snapshot{}, false
	}
	return en.snap.Clone(), true
}

// List implements Orchestrator.
func (e *Engine) List() []Snapshot {
	e.mu.Lock()
	out := make([]Snapshot, 0, len(e.tasks))
	for _, en := range e.tasks {
		out = append(out, en.snap.Clone())
	}
	e.mu.Unlock()
	slices.SortFunc(out, func(a, b Snapshot) int {
		if c := a.EnqueuedAt.Compare(b.EnqueuedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Wait implements Orchestrator.
func (e *Engine) Wait(ctx context.Context, id string) (Snapshot, error) {
	en, ok := e.lookup(id)
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	return e.await(ctx, nil, en)
}

func (e *Engine) lookup(id string) (*entry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.tasks[id]
	return en, ok
}

// await blocks until en is terminal, ctx is done, the engine stops, or — for a
// Wait made by a harness — the harness's own run is interrupted, in which case
// the error is that run's cancellation cause.
func (e *Engine) await(ctx, run context.Context, en *entry) (Snapshot, error) {
	e.mu.Lock()
	var stopped, interrupted <-chan struct{}
	if e.root != nil {
		stopped = e.root.Done()
	}
	if run != nil {
		interrupted = run.Done()
	}
	e.mu.Unlock()

	var err error
	select {
	case <-en.done:
	case <-ctx.Done():
		err = context.Cause(ctx) // ctx.Err() unless a cause was set; a harness usually passes its run's ctx
	case <-interrupted:
		err = context.Cause(run)
	case <-stopped:
		select {
		case <-en.done:
		default:
			err = ErrStopped
		}
	}
	e.mu.Lock()
	snap := en.snap.Clone()
	e.mu.Unlock()
	return snap, err
}

// Forget removes a finished task from memory and from the Store. Afterwards its
// ID may be submitted again.
func (e *Engine) Forget(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.tasks[id]
	if !ok {
		return ErrNotFound
	}
	if !en.snap.State.IsTerminal() {
		return ErrNotTerminal
	}
	if e.cfg.store != nil {
		if err := e.cfg.store.DeleteTask(context.Background(), id); err != nil {
			return fmt.Errorf("orchestrator: delete task %s: %w", id, err)
		}
	}
	delete(e.tasks, id)
	return nil
}

// scoped is the Orchestrator a harness receives for one drive of one task:
// submitted tasks are attributed to that task, and its Waits lend the task's
// concurrency slot (see slots.go).
type scoped struct {
	e   *Engine
	en  *entry
	gen uint64
	run context.Context
}

func (s scoped) Submit(t Task) (string, error) {
	if t.Parent == "" {
		t.Parent = s.en.snap.ID
	}
	return s.e.Submit(t)
}

func (s scoped) Wait(ctx context.Context, id string) (Snapshot, error) {
	target, ok := s.e.lookup(id)
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	select {
	case <-target.done: // already finished: no need to give up the slot
		return s.e.await(ctx, s.run, target)
	default:
	}
	counted, err := s.e.lend(s.en, s.gen, id)
	if err != nil {
		snap, _ := s.e.Get(id)
		return snap, err
	}
	snap, err := s.e.await(ctx, s.run, target)
	if counted {
		s.e.reclaim(s.en, s.gen, s.run, id)
	}
	return snap, err
}

func (s scoped) Pause(id string) error          { return s.e.Pause(id) }
func (s scoped) Resume(id string) error         { return s.e.Resume(id) }
func (s scoped) Cancel(id string) error         { return s.e.Cancel(id) }
func (s scoped) Get(id string) (Snapshot, bool) { return s.e.Get(id) }
func (s scoped) List() []Snapshot               { return s.e.List() }
