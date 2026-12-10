package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Engine runs tasks through a Harness. Create one with New, call Start, use the
// Orchestrator methods, and finish with Shutdown. An Engine is single-use: once
// shut down it cannot be restarted; with a Store, a new Engine resumes the work.
type Engine struct {
	h   Harness
	cfg config
	bus *eventBus

	mu       sync.Mutex
	phase    phase
	root     context.Context // parent of every attempt and trigger; cancelled by Shutdown
	stop     context.CancelCauseFunc
	wg       sync.WaitGroup // drive and trigger goroutines
	tasks    map[string]*entry
	queue    []*entry // waiting for a slot, ordered by (Priority, seq)
	reclaims []*entry // running entries waiting to take their lent slot back, FIFO
	running  int      // slots in use: active entries minus those lending theirs
	seq      uint64
	cursors  map[string]string // trigger cursors when there is no Store
	triggers map[string]*triggerRun
}

type phase int

const (
	phaseIdle phase = iota
	phaseRunning
	phaseStopped
)

// intent is a pending control request against a running task. It is the
// authority on why an attempt was interrupted; the context cause only carries
// it to the harness.
type intent int

const (
	intentNone intent = iota
	intentPause
	intentCancel
	intentTimeout
)

type entry struct {
	snap Snapshot
	seq  uint64        // queue order within a priority
	done chan struct{} // closed on reaching a terminal state

	queued       bool   // present in Engine.queue
	active       bool   // a drive goroutine owns the entry
	gen          uint64 // drive generation; fences stale timers and Waits
	cancel       context.CancelCauseFunc
	intent       intent
	resumeOnPark bool // Resume arrived while a pause was in flight

	// Slot lending (see slots.go). An active entry holds a slot except while
	// its harness is blocked in at least one Wait.
	waiters int           // Waits in progress in the current drive
	lent    bool          // the slot is lent out
	grant   chan struct{} // non-nil while queued in Engine.reclaims; closed on grant or withdrawal

	// Who this task waits for, for deadlock detection (see admission.go).
	blockedBy []string       // while queued: the tasks Admission said it waits for
	awaiting  map[string]int // while active: tasks its harness is in Wait on, with counts
}

// New returns an Engine that runs tasks through h.
func New(h Harness, opts ...Option) (*Engine, error) {
	if h == nil {
		return nil, errors.New("orchestrator: nil harness")
	}
	cfg := defaultConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	switch {
	case cfg.concurrency < 1:
		return nil, errors.New("orchestrator: concurrency must be at least 1")
	case cfg.maxAttempts < 1:
		return nil, errors.New("orchestrator: max attempts must be at least 1")
	case cfg.backoff == nil, cfg.onError == nil, cfg.newID == nil:
		return nil, errors.New("orchestrator: nil option function")
	}
	return &Engine{
		h:        h,
		cfg:      cfg,
		bus:      newEventBus(cfg.sink),
		tasks:    map[string]*entry{},
		cursors:  map[string]string{},
		triggers: map[string]*triggerRun{},
	}, nil
}

// Start restores persisted state (when a Store is configured), starts the
// registered triggers and begins dispatching. ctx bounds the restore only; the
// engine runs until Shutdown.
func (e *Engine) Start(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch e.phase {
	case phaseRunning:
		return ErrStarted
	case phaseStopped:
		return ErrStopped
	}
	if e.cfg.store != nil {
		records, err := e.cfg.store.ListTasks(ctx)
		if err != nil {
			return fmt.Errorf("orchestrator: restore tasks: %w", err)
		}
		e.restoreLocked(records)
	}
	e.root, e.stop = context.WithCancelCause(context.WithoutCancel(ctx))
	e.phase = phaseRunning
	e.bus.start()
	for _, tr := range e.triggers {
		e.launchTriggerLocked(tr)
	}
	e.dispatchLocked()
	return nil
}

// restoreLocked loads persisted records. Terminal tasks are kept as history,
// paused ones stay paused, and everything that was queued or in flight when the
// previous engine stopped is queued again; an interrupted attempt is re-run
// under the same attempt number, as after a pause.
func (e *Engine) restoreLocked(records []Snapshot) {
	for _, s := range records {
		if s.ID == "" {
			continue
		}
		en := &entry{snap: s.Clone(), done: make(chan struct{})}
		e.tasks[s.ID] = en
		switch {
		case s.State.IsTerminal():
			close(en.done)
		case s.State == StatePaused:
		default:
			en.snap.State = StateQueued
			e.saveLocked(en)
			e.enqueueLocked(en)
		}
	}
}

// Shutdown stops dispatching, interrupts in-flight attempts with CauseShutdown,
// stops triggers, and waits for all of them to return and for the event sink to
// drain — or for ctx to be done, in which case it returns ctx.Err() and leaves
// the stragglers behind.
func (e *Engine) Shutdown(ctx context.Context) error {
	e.mu.Lock()
	prev := e.phase
	e.phase = phaseStopped
	if prev == phaseRunning {
		e.stop(CauseShutdown)
	}
	e.mu.Unlock()
	if prev != phaseRunning {
		return nil
	}

	idle := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(idle)
	}()
	select {
	case <-idle:
	case <-ctx.Done():
		return ctx.Err()
	}
	e.bus.close()
	return nil
}

// liveLocked reports whether the engine accepts new work.
func (e *Engine) liveLocked() error {
	switch e.phase {
	case phaseIdle:
		return ErrNotStarted
	case phaseStopped:
		return ErrStopped
	}
	return nil
}

// setStateLocked records a state change: persists it, emits it, and releases
// waiters when the state is terminal.
func (e *Engine) setStateLocked(en *entry, s State) {
	now := time.Now()
	en.snap.State = s
	if s.IsTerminal() {
		en.snap.EndedAt = now
	}
	e.saveLocked(en)
	e.emit(en.snap.ID, "state."+s.String(), nil, now)
	if s.IsTerminal() {
		close(en.done)
	}
}

func (e *Engine) finishLocked(en *entry, s State, output []byte, errMsg string) {
	en.snap.Output = output
	en.snap.Err = errMsg
	e.setStateLocked(en, s)
}

func (e *Engine) saveLocked(en *entry) {
	if e.cfg.store == nil {
		return
	}
	if err := e.cfg.store.SaveTask(context.Background(), en.snap.Clone()); err != nil {
		e.cfg.onError(fmt.Errorf("orchestrator: save task %s: %w", en.snap.ID, err))
	}
}

func (e *Engine) emit(taskID, kind string, data []byte, at time.Time) {
	e.bus.push(Event{TaskID: taskID, Kind: kind, Data: data, Time: at})
}
