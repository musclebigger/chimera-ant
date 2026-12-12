// Package orchestrator is a harness-agnostic automation orchestration framework.
//
// It owns the scheduling semantics of running units of work — concurrency
// limits, priority queueing, retries with backoff, pause/resume/cancel,
// deadlines with graceful settling, triggers, cross-task orchestration and
// optional persistence — and nothing else. What a unit of work actually does is
// delegated entirely to a Harness, the single plug point. The framework never
// interprets a task's payload and ships no built-in harness or store.
package orchestrator

import (
	"maps"
	"slices"
	"time"
)

// State is a task's lifecycle state.
//
//	Submit → Queued → Running → Succeeded | Failed | Cancelled
//	                  Running ⇄ Paused           (via Queued on resume)
//	                  Running → Settling → TimedOut
//
// Queued means waiting for a free concurrency slot. Settling means the task's
// deadline elapsed and the engine is draining the in-flight attempt.
type State int

const (
	// StateUnknown is the zero value; a submitted task never reports it.
	StateUnknown State = iota
	StateQueued
	StateRunning
	StatePaused
	StateSettling
	StateSucceeded
	StateFailed
	StateTimedOut
	StateCancelled
)

var stateNames = [...]string{
	StateUnknown:   "unknown",
	StateQueued:    "queued",
	StateRunning:   "running",
	StatePaused:    "paused",
	StateSettling:  "settling",
	StateSucceeded: "succeeded",
	StateFailed:    "failed",
	StateTimedOut:  "timed_out",
	StateCancelled: "cancelled",
}

func (s State) String() string {
	if s >= 0 && int(s) < len(stateNames) {
		return stateNames[s]
	}
	return "unknown"
}

// IsTerminal reports whether s is a final state the task never leaves.
func (s State) IsTerminal() bool { return s >= StateSucceeded }

// Task describes a unit of work to orchestrate. Input is opaque: the framework
// hands it to the Harness unchanged and never inspects it.
type Task struct {
	// ID uniquely identifies the task. Left empty, Submit generates one.
	// Deterministic IDs make submission idempotent (see Trigger).
	ID    string
	Input []byte
	// Priority orders the wait queue: lower runs first; ties are FIFO.
	Priority int
	// MaxAttempts bounds retries. 0 uses the engine default.
	MaxAttempts int
	// Timeout is the task's wall-clock budget, measured from its first start
	// and spanning every attempt, backoff and pause. A task resumed after its
	// deadline times out immediately. 0 means no deadline.
	Timeout time.Duration
	// Parent is the ID of the task that spawned this one, if any. Set
	// automatically when a harness submits through Run.Orchestrator.
	Parent string
	// Meta is free-form caller data, carried along and persisted untouched.
	Meta map[string]string
}

// Snapshot is the observable state of a task at one instant. It is also the
// unit of persistence: a Store saves and returns Snapshots.
type Snapshot struct {
	Task
	State      State
	Attempt    int // 1-based number of the current or last attempt; 0 = never started
	EnqueuedAt time.Time
	StartedAt  time.Time // first start; anchors the deadline
	DeadlineAt time.Time // zero when the task has no timeout
	EndedAt    time.Time // set on reaching a terminal state
	Output     []byte    // output of the last completed attempt
	Err        string    // error of the last failed attempt, or the control cause
	Blocked    string    // why a queued task cannot start yet (see Admission); empty otherwise
}

// Clone returns a deep copy sharing no mutable memory with s.
func (s Snapshot) Clone() Snapshot {
	s.Task = s.Task.clone()
	s.Output = slices.Clone(s.Output)
	return s
}

func (t Task) clone() Task {
	t.Input = slices.Clone(t.Input)
	t.Meta = maps.Clone(t.Meta)
	return t
}
