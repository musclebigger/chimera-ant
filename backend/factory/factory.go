// Package factory assembles the layers into a runnable orchestration: tasks
// from the orchestrator run on harness instances from a registry, each run in
// its own environment on the shared workspace, with the system prompt, the
// warehouse and the permissions bound to its instance. It is the only place
// that knows every layer, and it knows each harness only through the unified
// harness.Harness interface.
package factory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"harness"
	"orchestrator"
	"permission"
	"prompt"
	"workspace"
)

// HarnessKey is the Task.Meta key naming the registered harness a task runs on.
const HarnessKey = "harness"

// WarehouseTree is the workspace tree that warehouses are in, one directory
// per warehouse. The workspace must provide it once any instance has or may
// access a warehouse.
const WarehouseTree = "warehouses"

// Meta keys carrying a delegated task's authority. They are set by the
// delegator and persisted with the task.
const (
	scopeKey          = "factory.scope"      // JSON permission.Grants: workspace access handed down
	warehouseScopeKey = "factory.warehouses" // JSON permission.Grants: warehouse access handed down
	lineageKey        = "factory.lineage"    // JSON []string of ancestor task IDs, root first
)

// Assign returns a copy of t that runs on the harness registered as name.
func Assign(t orchestrator.Task, name string) orchestrator.Task {
	t.Meta = maps.Clone(t.Meta)
	if t.Meta == nil {
		t.Meta = map[string]string{}
	}
	t.Meta[HarnessKey] = name
	return t
}

// Assembly lists the parts New puts together.
type Assembly struct {
	// Workspace is where every agent of the orchestration works. Required.
	Workspace workspace.Workspace
	// Harnesses holds the harness instances tasks run on. Required.
	Harnesses *harness.Registry
	// Prompts holds the prompt fragments that Bind refers to. Required when
	// Bind is not empty.
	Prompts *prompt.Library
	// Bind gives a harness instance, by registered name, a system prompt:
	// the listed fragments composed in order. Instances not listed get none.
	Bind map[string][]string
	// Warehouses gives a harness instance, by registered name, its own
	// warehouse: a directory in the workspace's WarehouseTree, named by a
	// single path element, where its agent keeps what it builds up across
	// runs. The instance has full access to it, whoever delegated its task.
	// Instances not listed have none.
	Warehouses map[string]string
	// Policies gives a harness instance, by registered name, what its tasks
	// may do at run time. An instance without a policy can access no part of
	// the workspace, no other warehouse, and delegate to no one.
	Policies map[string]permission.Policy
}

// New returns an orchestrator engine whose tasks run on the assembled
// harnesses.
//
// Each task must name its harness (see Assign); the name is resolved when the
// task runs, so harnesses may be registered after the engine is built. A task
// naming an unregistered harness fails without retry. System prompts are
// composed and warehouses and policies validated here, once, so a binding to
// a missing fragment, a malformed warehouse name or a malformed policy fails
// New.
//
// A task whose workspace write access overlaps a running task's waits in the
// queue until that task's run ends (see admission). Warehouse access never
// makes a task wait: concurrent writers are the storage's concern. The
// engine's admission belongs to the assembly: a WithAdmission among opts is
// overridden.
func New(a Assembly, opts ...orchestrator.Option) (*orchestrator.Engine, error) {
	switch {
	case a.Workspace == nil:
		return nil, errors.New("factory: nil workspace")
	case a.Harnesses == nil:
		return nil, errors.New("factory: nil harness registry")
	case len(a.Bind) > 0 && a.Prompts == nil:
		return nil, errors.New("factory: prompt bindings without a prompt library")
	}
	prompts := make(map[string]string, len(a.Bind))
	for name, fragments := range a.Bind {
		text, err := a.Prompts.Compose(fragments...)
		if err != nil {
			return nil, fmt.Errorf("factory: system prompt for %q: %w", name, err)
		}
		prompts[name] = text
	}
	for name, w := range a.Warehouses {
		if !isWarehouseName(w) {
			return nil, fmt.Errorf("factory: warehouse of %q: %q is not a single path element", name, w)
		}
	}
	policies := make(map[string]permission.Policy, len(a.Policies))
	for name, p := range a.Policies {
		files, err := p.Files.Normalize()
		if err != nil {
			return nil, fmt.Errorf("factory: policy for %q: %w", name, err)
		}
		warehouses, err := p.Warehouses.Normalize()
		if err != nil {
			return nil, fmt.Errorf("factory: policy for %q: warehouses: %w", name, err)
		}
		if slices.ContainsFunc(warehouses, func(g permission.Grant) bool { return g.Path == "." }) {
			return nil, fmt.Errorf("factory: policy for %q: warehouses: granting \".\" would grant every warehouse", name)
		}
		p.Files, p.Warehouses = files, warehouses
		policies[name] = p
	}
	b := &bridge{
		ws:         a.Workspace,
		reg:        a.Harnesses,
		prompts:    prompts,
		warehouses: maps.Clone(a.Warehouses),
		policies:   policies,
		leases:     permission.NewLeases(),
	}
	return orchestrator.New(b, slices.Concat(opts, []orchestrator.Option{orchestrator.WithAdmission(admission{b})})...)
}

// isWarehouseName reports whether w names a warehouse: one clean path element.
func isWarehouseName(w string) bool {
	return w != "" && w != "." && w != ".." && !strings.ContainsAny(w, `/\`)
}

// bridge adapts the assembly to the orchestrator's single Harness.
type bridge struct {
	ws         workspace.Workspace
	reg        *harness.Registry
	prompts    map[string]string // harness name -> composed system prompt
	warehouses map[string]string // harness name -> its own warehouse
	policies   map[string]permission.Policy
	leases     *permission.Leases
}

// authority is what a task may do: its place in the delegation tree and its
// access to the workspace and to warehouses.
type authority struct {
	lineage    []string          // ancestor task IDs, root first
	files      permission.Grants // workspace access
	warehouses permission.Grants // warehouse access, its own warehouse included
}

func (b *bridge) Run(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	name := run.Meta[HarnessKey]
	h, ok := b.reg.Get(name)
	if !ok {
		return orchestrator.Outcome{}, permanent{fmt.Errorf("factory: %w: %q", harness.ErrNotFound, name)}
	}
	auth, err := b.authorityOf(run.Meta)
	if err != nil {
		return orchestrator.Outcome{}, permanent{err}
	}
	warehouses := mounts(WarehouseTree, auth.warehouses)
	env, err := b.ws.Open(ctx, append(mounts("", auth.files), warehouses...))
	if err != nil {
		return orchestrator.Outcome{}, fmt.Errorf("factory: open workspace: %w", err)
	}
	defer env.Close()

	dirs := make([]harness.Dir, len(warehouses))
	for i, m := range warehouses {
		dirs[i] = harness.Dir{Path: env.Locate(m.Tree, m.Path), Write: !m.ReadOnly}
	}
	resp, err := h.Run(ctx, harness.Request{
		Input:        run.Input,
		SystemPrompt: joinPrompts(b.prompts[name], warehouseGuide(b.warehouses[name], warehouses, dirs)),
		Env:          env,
		Dirs:         dirs,
		Events:       func(ev harness.Event) { run.Emit(ev.Kind, ev.Data) },
		Delegator: delegator{
			b:    b,
			orch: run.Orchestrator,
			self: name,
			task: run.TaskID,
			auth: auth,
		},
	})
	if err != nil {
		if errors.Is(err, harness.ErrPermanent) {
			return orchestrator.Outcome{}, permanent{err}
		}
		return orchestrator.Outcome{}, err
	}
	return orchestrator.Succeeded(resp.Output), nil
}

// authorityOf returns a task's authority: its lineage from what its delegator,
// if any, stored on it; its workspace access, its policy narrowed to what was
// handed down; and its warehouse access, the same way, plus its own warehouse,
// which is never narrowed.
func (b *bridge) authorityOf(meta map[string]string) (authority, error) {
	var (
		auth   authority
		name   = meta[HarnessKey]
		policy = b.policies[name]
	)
	if s, ok := meta[lineageKey]; ok {
		if err := json.Unmarshal([]byte(s), &auth.lineage); err != nil {
			return authority{}, fmt.Errorf("factory: task lineage: %w", err)
		}
	}
	// A delegated task gets no more than was handed down; a delegator that
	// stored nothing for a tree handed down nothing of it.
	delegated := auth.lineage != nil
	files, err := handedDown(meta, scopeKey, delegated, policy.Files)
	if err != nil {
		return authority{}, err
	}
	warehouses, err := handedDown(meta, warehouseScopeKey, delegated, policy.Warehouses)
	if err != nil {
		return authority{}, err
	}
	if own, ok := b.warehouses[name]; ok {
		warehouses = append(warehouses, permission.Grant{Path: own, Access: permission.Write})
	}
	auth.files, auth.warehouses = files, warehouses
	return auth, nil
}

// handedDown returns the part of granted within the scope a delegator stored
// on a task under key: all of granted for a task nobody delegated.
func handedDown(meta map[string]string, key string, delegated bool, granted permission.Grants) (permission.Grants, error) {
	s, ok := meta[key]
	switch {
	case !ok && !delegated:
		return slices.Clone(granted), nil
	case !ok:
		return nil, nil
	}
	var scope permission.Grants
	if err := json.Unmarshal([]byte(s), &scope); err != nil {
		return nil, fmt.Errorf("factory: task scope %s: %w", key, err)
	}
	scope, err := scope.Normalize()
	if err != nil {
		return nil, fmt.Errorf("factory: task scope %s: %w", key, err)
	}
	return permission.Intersect(granted, scope), nil
}

// mounts turns grants in a tree into workspace mounts: one per path at its
// strongest access, shallowest first so nested mounts layer correctly. A
// read-write mount inside a read-only one is how write access to part of a
// readable tree is expressed.
func mounts(tree string, g permission.Grants) []workspace.Mount {
	strongest := map[string]permission.Access{}
	for _, gr := range g {
		strongest[gr.Path] = max(strongest[gr.Path], gr.Access)
	}
	out := make([]workspace.Mount, 0, len(strongest))
	for p, a := range strongest {
		out = append(out, workspace.Mount{Tree: tree, Path: p, ReadOnly: a < permission.Write})
	}
	slices.SortFunc(out, func(a, b workspace.Mount) int {
		return cmp.Or(cmp.Compare(depth(a.Path), depth(b.Path)), strings.Compare(a.Path, b.Path))
	})
	return out
}

func depth(p string) int {
	if p == "." {
		return 0
	}
	return strings.Count(p, "/") + 1
}

// permanent marks err as orchestrator.ErrPermanent without changing its text.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

func (p permanent) Is(target error) bool { return target == orchestrator.ErrPermanent }
