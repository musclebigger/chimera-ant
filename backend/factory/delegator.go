package factory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"harness"
	"orchestrator"
	"permission"
)

// delegator implements harness.Delegator on the orchestrator: each delegated
// piece of work is a child task of the delegating one, so it gets the full
// scheduling semantics — concurrency, retries, deadlines, pause, persistence.
//
// Every action is checked against the delegating task's authority: whom its
// policy lets it delegate to and how far, and the file access it holds, which
// it can hand down whole or narrowed but never widened. Its warehouse access,
// its own warehouse included, is handed down whole; the delegate's own
// warehouse is its own regardless. A task can only await or cancel work it
// delegated itself. Delegated work whose write access overlaps a running
// task's waits in the queue, like any other task.
type delegator struct {
	b    *bridge
	orch orchestrator.Orchestrator // scoped to the delegating task
	self string                    // harness name of the delegating task
	task string                    // delegating task ID
	auth authority                 // the delegating task's authority
}

func (d delegator) Delegate(name string, input []byte, files ...harness.FileAccess) (string, error) {
	if _, ok := d.b.reg.Get(name); !ok {
		return "", fmt.Errorf("factory: %w: %q", harness.ErrNotFound, name)
	}
	if err := d.b.policies[d.self].CheckDelegation(name, len(d.auth.lineage), d.children()); err != nil {
		return "", err
	}
	scope, err := d.scope(files)
	if err != nil {
		return "", err
	}
	meta := map[string]string{}
	for key, v := range map[string]any{
		scopeKey:          scope,
		warehouseScopeKey: d.auth.warehouses,
		lineageKey:        append(slices.Clone(d.auth.lineage), d.task),
	} {
		data, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		meta[key] = string(data)
	}
	return d.orch.Submit(Assign(orchestrator.Task{Input: input, Meta: meta}, name))
}

// scope returns the file access to hand down: all of the delegator's own, or
// the requested part of it.
func (d delegator) scope(files []harness.FileAccess) (permission.Grants, error) {
	if len(files) == 0 {
		return slices.Clone(d.auth.files), nil
	}
	requested := make(permission.Grants, 0, len(files))
	for _, f := range files {
		access := permission.Read
		if f.Write {
			access = permission.Write
		}
		requested = append(requested, permission.Grant{Path: f.Path, Access: access})
	}
	requested, err := requested.Normalize()
	if err != nil {
		return nil, err
	}
	if !d.auth.files.Covers(requested) {
		return nil, fmt.Errorf("%w: requested file access exceeds the delegator's own", permission.ErrDenied)
	}
	return requested, nil
}

// children counts the tasks this task has delegated so far, across attempts.
func (d delegator) children() int {
	n := 0
	for _, s := range d.orch.List() {
		if s.Parent == d.task {
			n++
		}
	}
	return n
}

func (d delegator) Await(ctx context.Context, id string) (harness.Response, error) {
	if err := d.own(id); err != nil {
		return harness.Response{}, err
	}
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
	if err := d.own(id); err != nil {
		return err
	}
	return d.orch.Cancel(id)
}

// own reports whether id is a task this task delegated.
func (d delegator) own(id string) error {
	if snap, ok := d.orch.Get(id); !ok || snap.Parent != d.task {
		return fmt.Errorf("%w: task %s was not delegated by this task", permission.ErrDenied, id)
	}
	return nil
}
