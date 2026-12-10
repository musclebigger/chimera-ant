// Package factory assembles the layers: it runs tasks from the orchestrator
// on harness instances taken from a harness registry. It is the only place
// that knows both sides, and it knows each harness only through the unified
// harness.Harness interface.
package factory

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"harness"
	"orchestrator"
)

// HarnessKey is the Task.Meta key naming the registered harness a task runs on.
const HarnessKey = "harness"

// Assign returns a copy of t that runs on the harness registered as name.
func Assign(t orchestrator.Task, name string) orchestrator.Task {
	t.Meta = maps.Clone(t.Meta)
	if t.Meta == nil {
		t.Meta = map[string]string{}
	}
	t.Meta[HarnessKey] = name
	return t
}

// New returns an orchestrator engine whose tasks run on the harnesses in reg.
// Each task must name its harness (see Assign); the name is resolved when the
// task runs, so harnesses may be registered after the engine is built. A task
// naming an unregistered harness fails without retry.
func New(reg *harness.Registry, opts ...orchestrator.Option) (*orchestrator.Engine, error) {
	if reg == nil {
		return nil, errors.New("factory: nil registry")
	}
	return orchestrator.New(bridge{reg: reg}, opts...)
}

// bridge adapts the registry to the orchestrator's single Harness.
type bridge struct {
	reg *harness.Registry
}

func (b bridge) Run(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	name := run.Meta[HarnessKey]
	h, ok := b.reg.Get(name)
	if !ok {
		return orchestrator.Outcome{}, permanent{fmt.Errorf("factory: %w: %q", harness.ErrNotFound, name)}
	}
	resp, err := h.Run(ctx, harness.Request{
		Input:     run.Input,
		Events:    func(ev harness.Event) { run.Emit(ev.Kind, ev.Data) },
		Delegator: delegator{reg: b.reg, orch: run.Orchestrator},
	})
	if err != nil {
		if errors.Is(err, harness.ErrPermanent) {
			return orchestrator.Outcome{}, permanent{err}
		}
		return orchestrator.Outcome{}, err
	}
	return orchestrator.Succeeded(resp.Output), nil
}

// permanent marks err as orchestrator.ErrPermanent without changing its text.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

func (p permanent) Is(target error) bool { return target == orchestrator.ErrPermanent }
