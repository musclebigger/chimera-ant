package factory

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"collaboration"
	"harness"
	"orchestrator"
)

// Meta keys of collaborations. collaborationKey makes a task a collaboration
// (see Collaborate), naming the instance it starts with. A round of a
// collaboration keeps its agent's conversation in the home named by homeKey,
// continued when continueKey is set, and carries the instance the
// collaboration started with under entryKey, which decides the agent's part.
const (
	collaborationKey = "factory.collaboration"
	homeKey          = "factory.home"
	continueKey      = "factory.continue"
	entryKey         = "factory.entry"
)

// Collaborate returns a copy of t that starts a collaboration of the
// assembly's team (see collaboration.Team.Run): t's input goes, as a message
// from the user, to the harness registered as entry, and the agents work on it
// together until entry answers. The task succeeds with that answer.
//
// Every round of the collaboration is a task of its own on the engine, a child
// of the collaboration task, with an ID derived from t's: it gets the full
// scheduling semantics, write access included, and a collaboration re-run
// after a pause or a restart picks up its rounds instead of running them
// again. Each agent's conversation is kept in a home of the workspace between
// its rounds. Cancelling the collaboration, or its timing out, cancels the
// rounds in flight; a collaboration that fails cannot be retried into
// succeeding, so it fails without retry.
func Collaborate(t orchestrator.Task, entry string) orchestrator.Task {
	t.Meta = maps.Clone(t.Meta)
	if t.Meta == nil {
		t.Meta = map[string]string{}
	}
	delete(t.Meta, HarnessKey)
	t.Meta[collaborationKey] = entry
	return t
}

// collaborate runs a collaboration task.
func (b *bridge) collaborate(ctx context.Context, run orchestrator.Run, entry string) (orchestrator.Outcome, error) {
	if _, ok := b.reg.Get(entry); !ok {
		return orchestrator.Outcome{}, permanent{fmt.Errorf("factory: %w: %q", harness.ErrNotFound, entry)}
	}
	answer, err := b.team.Run(ctx, run.TaskID, rounds{run}, run.Emit, entry, string(run.Input))
	switch {
	case errors.Is(err, collaboration.ErrFailed):
		return orchestrator.Outcome{}, permanent{err}
	case err != nil:
		return orchestrator.Outcome{}, err
	}
	return orchestrator.Succeeded([]byte(answer)), nil
}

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
