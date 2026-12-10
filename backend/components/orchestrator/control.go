package orchestrator

import "errors"

// ControlCause is the cancellation cause the engine attaches to an attempt's
// context. A harness can tell why it was stopped with, for example,
// errors.Is(context.Cause(ctx), orchestrator.CausePaused).
type ControlCause struct{ reason string }

func (c *ControlCause) Error() string { return "orchestrator: " + c.reason }

var (
	// CausePaused: the task was paused; Run is re-invoked on resume.
	CausePaused = &ControlCause{"paused"}
	// CauseCancelled: the task was cancelled; it will not run again.
	CauseCancelled = &ControlCause{"cancelled"}
	// CauseTimeout: the task's deadline elapsed; it is settling.
	CauseTimeout = &ControlCause{"timeout"}
	// CauseShutdown: the engine is shutting down. With a Store the task is
	// re-queued when an engine starts on the same store.
	CauseShutdown = &ControlCause{"shutdown"}
)

// ErrPermanent marks a harness error as not worth retrying. Wrap it:
//
//	return orchestrator.Outcome{}, fmt.Errorf("bad input: %w", orchestrator.ErrPermanent)
var ErrPermanent = errors.New("orchestrator: permanent failure")

// Errors returned by the engine's control surface.
var (
	ErrNotFound    = errors.New("orchestrator: task not found")
	ErrDuplicateID = errors.New("orchestrator: duplicate task id")
	ErrTerminal    = errors.New("orchestrator: task is finished or finishing")
	ErrNotTerminal = errors.New("orchestrator: task has not finished")
	ErrNotPaused   = errors.New("orchestrator: task is not paused")
	ErrNotStarted  = errors.New("orchestrator: engine not started")
	ErrStarted     = errors.New("orchestrator: engine already started")
	ErrStopped     = errors.New("orchestrator: engine shut down")
	// ErrDeadlock fails a task, or a Wait, whose waiting would never end
	// because the tasks involved wait for each other in a cycle.
	ErrDeadlock = errors.New("orchestrator: deadlock")
)
