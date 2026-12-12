// Package runner runs an assembled unit (see factory) on its scheduling
// engine, package runner/orchestrator: every task either runs one of the
// unit's instances once (see Assign) or starts a collaboration of its team
// (see Collaborate), and every round of a collaboration is a task of its own.
// The engine brings the scheduling — concurrency, retries, pausing, timeouts,
// triggers, persistence — and runner adds that a task whose workspace writes
// overlap a running task's waits for it (see admission).
package runner

import (
	"context"
	"errors"
	"maps"

	"collaboration"
	"factory"
	"harness"
	"permission"
	"runner/orchestrator"
)

// HarnessKey is the Task.Meta key naming the instance a task runs on.
const HarnessKey = "harness"

// Meta keys of collaborations. collaborationKey makes a task a collaboration
// (see Collaborate), naming the instance it starts with. A round of a
// collaboration keeps its agent's conversation in the home named by homeKey,
// continued when continueKey is set, and carries the instance the
// collaboration started with under entryKey, which decides the agent's part.
const (
	collaborationKey = "runner.collaboration"
	homeKey          = "runner.home"
	continueKey      = "runner.continue"
	entryKey         = "runner.entry"
)

// New returns an orchestrator engine whose tasks run on u.
//
// A task naming an instance that is not registered fails without retry, and
// so does a harness error wrapping harness.ErrPermanent; other errors are
// retried as the engine's options say. The engine's admission is runner's: a
// WithAdmission among opts is overridden.
func New(u *factory.Unit, opts ...orchestrator.Option) (*orchestrator.Engine, error) {
	if u == nil {
		return nil, errors.New("runner: nil unit")
	}
	a := admission{u: u, leases: permission.NewLeases()}
	return orchestrator.New(unit{u}, append(opts, orchestrator.WithAdmission(a))...)
}

// Assign returns a copy of t that runs once on the instance registered as
// name.
func Assign(t orchestrator.Task, name string) orchestrator.Task {
	return withMeta(t, func(meta map[string]string) {
		meta[HarnessKey] = name
	})
}

// Collaborate returns a copy of t that starts a collaboration of the unit's
// team (see factory.Unit.Collaborate): t's input goes, as a message from the
// user, to the instance registered as entry, and the agents work on it
// together until entry answers. The task succeeds with that answer.
//
// Every round of the collaboration is a task of its own on the engine, a child
// of the collaboration task, with an ID derived from t's: it gets the full
// scheduling semantics, waiting for write access included, and a
// collaboration re-run after a pause or a restart picks up its rounds instead
// of running them again. Cancelling the collaboration, or its timing out,
// cancels the rounds in flight; a collaboration that fails cannot be retried
// into succeeding, so it fails without retry.
func Collaborate(t orchestrator.Task, entry string) orchestrator.Task {
	return withMeta(t, func(meta map[string]string) {
		delete(meta, HarnessKey)
		meta[collaborationKey] = entry
	})
}

// withMeta returns a copy of t whose Meta, a copy of t's, set has changed.
func withMeta(t orchestrator.Task, set func(map[string]string)) orchestrator.Task {
	t.Meta = maps.Clone(t.Meta)
	if t.Meta == nil {
		t.Meta = map[string]string{}
	}
	set(t.Meta)
	return t
}

// unit adapts a factory unit to the orchestrator's Harness.
type unit struct {
	u *factory.Unit
}

func (h unit) Run(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	if entry, ok := run.Meta[collaborationKey]; ok {
		answer, err := h.u.Collaborate(ctx, run.TaskID, rounds{run}, run.Emit, entry, string(run.Input))
		if err != nil {
			return orchestrator.Outcome{}, classify(err, collaboration.ErrFailed)
		}
		return orchestrator.Succeeded([]byte(answer)), nil
	}
	var (
		out []byte
		err error
	)
	if home, ok := run.Meta[homeKey]; ok {
		_, cont := run.Meta[continueKey]
		out, err = h.u.RunRound(ctx, collaboration.Round{
			ID:           run.TaskID,
			Agent:        run.Meta[HarnessKey],
			Input:        string(run.Input),
			Conversation: home,
			Continue:     cont,
			Entry:        run.Meta[entryKey],
		}, run.Emit)
	} else {
		out, err = h.u.Run(ctx, run.Meta[HarnessKey], run.Input, run.Emit)
	}
	if err != nil {
		return orchestrator.Outcome{}, classify(err, harness.ErrPermanent)
	}
	return orchestrator.Succeeded(out), nil
}

// classify marks err as permanent when retrying cannot help: an instance that
// is not registered, or an error wrapping final.
func classify(err, final error) error {
	if errors.Is(err, harness.ErrNotFound) || errors.Is(err, final) {
		return permanent{err}
	}
	return err
}

// permanent marks err as orchestrator.ErrPermanent without changing its text.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

func (p permanent) Is(target error) bool { return target == orchestrator.ErrPermanent }
