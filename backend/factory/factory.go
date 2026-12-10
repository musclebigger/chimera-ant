// Package factory assembles the layers into a runnable orchestration: tasks
// from the orchestrator run on harness instances from a registry, each run in
// its own environment on the shared workspace, with the system prompt and the
// permissions bound to its instance. It is the only place that knows every
// layer, and it knows each harness only through the unified harness.Harness
// interface.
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

// Meta keys carrying a delegated task's authority. They are set by the
// delegator and persisted with the task.
const (
	scopeKey   = "factory.scope"   // JSON permission.Grants handed down by the delegator
	lineageKey = "factory.lineage" // JSON []string of ancestor task IDs, root first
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
	// Policies gives a harness instance, by registered name, what its tasks
	// may do at run time. An instance without a policy can access no part of
	// the workspace and delegate to no one.
	Policies map[string]permission.Policy
}

// New returns an orchestrator engine whose tasks run on the assembled
// harnesses.
//
// Each task must name its harness (see Assign); the name is resolved when the
// task runs, so harnesses may be registered after the engine is built. A task
// naming an unregistered harness fails without retry. System prompts are
// composed and policies validated here, once, so a binding to a missing
// fragment or a malformed policy fails New.
//
// A task whose write access overlaps a running task's waits in the queue until
// that task's run ends (see admission). The engine's admission belongs to the
// assembly: a WithAdmission among opts is overridden.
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
	policies := make(map[string]permission.Policy, len(a.Policies))
	for name, p := range a.Policies {
		files, err := p.Files.Normalize()
		if err != nil {
			return nil, fmt.Errorf("factory: policy for %q: %w", name, err)
		}
		p.Files = files
		policies[name] = p
	}
	b := &bridge{
		ws:       a.Workspace,
		reg:      a.Harnesses,
		prompts:  prompts,
		policies: policies,
		leases:   permission.NewLeases(),
	}
	return orchestrator.New(b, slices.Concat(opts, []orchestrator.Option{orchestrator.WithAdmission(admission{b})})...)
}

// bridge adapts the assembly to the orchestrator's single Harness.
type bridge struct {
	ws       workspace.Workspace
	reg      *harness.Registry
	prompts  map[string]string // harness name -> composed system prompt
	policies map[string]permission.Policy
	leases   *permission.Leases
}

func (b *bridge) Run(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	name := run.Meta[HarnessKey]
	h, ok := b.reg.Get(name)
	if !ok {
		return orchestrator.Outcome{}, permanent{fmt.Errorf("factory: %w: %q", harness.ErrNotFound, name)}
	}
	lineage, grants, err := b.authorityOf(run.Meta)
	if err != nil {
		return orchestrator.Outcome{}, permanent{err}
	}
	env, err := b.ws.Open(ctx, mounts(grants))
	if err != nil {
		return orchestrator.Outcome{}, fmt.Errorf("factory: open workspace: %w", err)
	}
	defer env.Close()

	resp, err := h.Run(ctx, harness.Request{
		Input:        run.Input,
		SystemPrompt: b.prompts[name],
		Env:          env,
		Events:       func(ev harness.Event) { run.Emit(ev.Kind, ev.Data) },
		Delegator: delegator{
			b:       b,
			orch:    run.Orchestrator,
			self:    name,
			task:    run.TaskID,
			lineage: lineage,
			grants:  grants,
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

// grantsFor returns the file access of a task on harness name: its policy,
// narrowed to the scope handed down when the task was delegated.
func (b *bridge) grantsFor(name string, scope permission.Grants) permission.Grants {
	files := b.policies[name].Files
	if scope == nil {
		return files
	}
	return permission.Intersect(files, scope)
}

// authorityOf returns a task's lineage and file access, from its harness and
// what its delegator, if any, stored on it.
func (b *bridge) authorityOf(meta map[string]string) (lineage []string, grants permission.Grants, err error) {
	lineage, scope, err := authority(meta)
	if err != nil {
		return nil, nil, err
	}
	return lineage, b.grantsFor(meta[HarnessKey], scope), nil
}

// authority decodes the lineage and scope a delegator stored on a task. A task
// nobody delegated has neither.
func authority(meta map[string]string) (lineage []string, scope permission.Grants, err error) {
	if s, ok := meta[lineageKey]; ok {
		if err := json.Unmarshal([]byte(s), &lineage); err != nil {
			return nil, nil, fmt.Errorf("factory: task lineage: %w", err)
		}
	}
	if s, ok := meta[scopeKey]; ok {
		scope = permission.Grants{}
		if err := json.Unmarshal([]byte(s), &scope); err != nil {
			return nil, nil, fmt.Errorf("factory: task scope: %w", err)
		}
		if scope, err = scope.Normalize(); err != nil {
			return nil, nil, fmt.Errorf("factory: task scope: %w", err)
		}
	}
	return lineage, scope, nil
}

// mounts turns grants into workspace mounts: one per path at its strongest
// access, shallowest first so nested mounts layer correctly. A read-write
// mount inside a read-only one is how write access to part of a readable tree
// is expressed.
func mounts(g permission.Grants) []workspace.Mount {
	strongest := map[string]permission.Access{}
	for _, gr := range g {
		strongest[gr.Path] = max(strongest[gr.Path], gr.Access)
	}
	out := make([]workspace.Mount, 0, len(strongest))
	for p, a := range strongest {
		out = append(out, workspace.Mount{Path: p, ReadOnly: a < permission.Write})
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
