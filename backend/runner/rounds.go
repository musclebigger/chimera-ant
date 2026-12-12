package runner

import (
	"context"
	"errors"
	"fmt"

	"collaboration"
	"runner/orchestrator"
)

// rounds runs the rounds of a collaboration as child tasks of its task.
type rounds struct {
	run orchestrator.Run // the collaboration task's
}

func (r rounds) Start(round collaboration.Round) error {
	meta := map[string]string{homeKey: round.Conversation, entryKey: round.Entry}
	if round.Continue {
		meta[continueKey] = "true"
	}
	task := Assign(orchestrator.Task{ID: round.ID, Input: []byte(round.Input), Meta: meta}, round.Agent)
	if _, err := r.run.Orchestrator.Submit(task); err != nil && !errors.Is(err, orchestrator.ErrDuplicateID) {
		return err
	}
	return nil
}

func (r rounds) Wait(ctx context.Context, id string) (collaboration.Result, error) {
	snap, err := r.run.Orchestrator.Wait(ctx, id)
	if err != nil {
		return collaboration.Result{}, err
	}
	if snap.State != orchestrator.StateSucceeded {
		return collaboration.Result{Failure: fmt.Sprintf("%s: %s", snap.State, snap.Err)}, nil
	}
	return collaboration.Result{Succeeded: true, Output: string(snap.Output)}, nil
}

func (r rounds) Cancel(id string) {
	// A round that has ended has nothing to cancel.
	_ = r.run.Orchestrator.Cancel(id)
}

// Resumable reports whether the collaboration task runs again after being
// interrupted for cause: after a pause, or when an engine starts on the same
// store after a shutdown.
func (rounds) Resumable(cause error) bool {
	return errors.Is(cause, orchestrator.CausePaused) || errors.Is(cause, orchestrator.CauseShutdown)
}
