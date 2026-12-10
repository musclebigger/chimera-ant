package factory

import (
	"context"
	"fmt"

	"harness"
	"orchestrator"
)

// delegator implements harness.Delegator on the orchestrator: each delegated
// piece of work is a child task of the delegating one, so it gets the full
// scheduling semantics — concurrency, retries, deadlines, pause, persistence.
type delegator struct {
	reg  *harness.Registry
	orch orchestrator.Orchestrator // scoped to the delegating task
}

func (d delegator) Delegate(name string, input []byte) (string, error) {
	if _, ok := d.reg.Get(name); !ok {
		return "", fmt.Errorf("factory: %w: %q", harness.ErrNotFound, name)
	}
	return d.orch.Submit(Assign(orchestrator.Task{Input: input}, name))
}

func (d delegator) Await(ctx context.Context, id string) (harness.Response, error) {
	snap, err := d.orch.Wait(ctx, id)
	if err != nil {
		return harness.Response{}, err
	}
	if snap.State != orchestrator.StateSucceeded {
		return harness.Response{}, fmt.Errorf("factory: delegated task %s on %q %s: %s",
			id, snap.Meta[HarnessKey], snap.State, snap.Err)
	}
	return harness.Response{Output: snap.Output}, nil
}

func (d delegator) Cancel(id string) error {
	return d.orch.Cancel(id)
}
