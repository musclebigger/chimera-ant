package orchestrator

import (
	"context"
	"time"
)

// Harness is the single plug point of the framework: it performs one attempt
// of one task. The framework does not know or care what that means — an LLM
// agent loop, a CLI subprocess, a script, anything.
//
// Contract:
//   - Run must return promptly once ctx is done. Pause, cancel, timeout and
//     shutdown are all delivered by cancelling ctx; context.Cause(ctx) says
//     which (see the Cause* values). A harness that ignores ctx stalls control.
//   - Pause interrupts the attempt and later re-invokes Run with the same
//     Attempt number. Continuing where it left off is the harness's own
//     concern; the framework only guarantees re-invocation.
//   - Returning a nil error with Outcome.State == StateSucceeded completes the
//     task, even if a control request raced with it: finished work is never
//     discarded. Anything else is a failed attempt. A failed attempt is retried
//     (within the attempt budget) when Outcome.Retryable is set, or when the
//     error is non-nil and does not wrap ErrPermanent.
//   - A panic inside Run fails the task without retry.
type Harness interface {
	Run(ctx context.Context, run Run) (Outcome, error)
}

// HarnessFunc adapts an ordinary function to the Harness interface.
type HarnessFunc func(ctx context.Context, run Run) (Outcome, error)

// Run calls f(ctx, run).
func (f HarnessFunc) Run(ctx context.Context, run Run) (Outcome, error) { return f(ctx, run) }

// Run is everything a harness receives for one attempt. All fields are copies
// the harness may keep or mutate.
type Run struct {
	TaskID  string
	Attempt int // 1-based
	Input   []byte
	Meta    map[string]string
	// Emit publishes a progress event to the engine's event sink. Safe for
	// concurrent use; a no-op when no sink is configured.
	Emit func(kind string, data []byte)
	// Orchestrator drives other tasks — the cross-task orchestration API.
	// Tasks submitted through it get Parent set to this task's ID.
	Orchestrator Orchestrator
}

// Outcome is a harness's verdict on one attempt.
type Outcome struct {
	// State is StateSucceeded or StateFailed; any other value counts as failed.
	State  State
	Output []byte
	// Retryable marks a failure as transient and worth another attempt.
	Retryable bool
}

// Succeeded returns a successful Outcome.
func Succeeded(output []byte) Outcome { return Outcome{State: StateSucceeded, Output: output} }

// Failed returns a failed Outcome.
func Failed(output []byte, retryable bool) Outcome {
	return Outcome{State: StateFailed, Output: output, Retryable: retryable}
}

// Event is a progress or lifecycle notification delivered to the event sink.
//
// Engine-generated kinds are "state.<state>" on every state change (for
// example "state.running") and "retry" when a failed attempt is retried.
// Every other kind comes from a harness via Run.Emit.
type Event struct {
	TaskID string
	Kind   string
	Data   []byte
	Time   time.Time
}

// Orchestrator is the control surface. Callers use it through *Engine; a
// harness gets one in Run for cross-task orchestration.
type Orchestrator interface {
	// Submit registers a task and queues it. It returns the task ID.
	Submit(t Task) (string, error)
	// Pause holds a queued task, or interrupts a running one, until Resume.
	// For a running task the request is asynchronous: the task reports
	// StatePaused once the in-flight attempt has returned.
	Pause(id string) error
	// Resume re-queues a paused task, or withdraws a pending pause request.
	Resume(id string) error
	// Cancel stops a task permanently. Asynchronous for a running task.
	Cancel(id string) error
	// Get returns a task's current snapshot.
	Get(id string) (Snapshot, bool)
	// List returns snapshots of all known tasks, oldest first.
	List() []Snapshot
	// Wait blocks until the task reaches a terminal state, ctx is done, or the
	// engine shuts down, and returns the latest snapshot.
	//
	// Through Run.Orchestrator, a harness's Wait also returns when the
	// harness's own run is interrupted (with the run's cancellation cause),
	// and while it blocks the waiting task lends its concurrency slot to the
	// queue, so waiting on children can never starve them.
	Wait(ctx context.Context, id string) (Snapshot, error)
}
