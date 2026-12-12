// Package factory assembles the layers into a runnable orchestration: tasks
// from the orchestrator run on harness instances from a registry, each run in
// its own environment on the shared workspace, with the system prompt, the
// warehouse and the permissions bound to its instance. Instances collaborate
// by messaging each other (see Collaborate). It is the only place that knows
// every layer, and it knows each harness only through the unified
// harness.Harness interface.
package factory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"collaboration"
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

// Assign returns a copy of t that runs once on the harness registered as name.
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
	// Collaborations need it to keep scratch space (workspace.Setup.Home):
	// each agent's conversation is kept there between its rounds.
	Workspace workspace.Workspace
	// Harnesses holds the harness instances tasks run on. Required.
	Harnesses *harness.Registry
	// Prompts holds the prompt fragments that Bind refers to. Required when
	// Bind is not empty.
	Prompts *prompt.Library
	// Bind gives a harness instance, by registered name, a system prompt:
	// the listed fragments composed in order. Instances not listed get none.
	Bind map[string][]string
	// Descriptions say, by registered name, what an instance does, as the
	// agents it works with see it: its Agent Card, in A2A terms.
	Descriptions map[string]string
	// Warehouses gives a harness instance, by registered name, its own
	// warehouse: a directory in the workspace's WarehouseTree, named by a
	// single path element, where its agent keeps what it builds up across
	// runs. The instance has full access to it. Instances not listed have
	// none.
	Warehouses map[string]string
	// Policies gives a harness instance, by registered name, what its tasks
	// may do at run time, whom it may contact in a collaboration included. An
	// instance without a policy can access no part of the workspace, no other
	// warehouse, and contact no one.
	Policies map[string]permission.Policy
	// Style is how the instances work together in a collaboration (see
	// Collaborate), and Topics are the topics of a collaboration.Bus.
	Style  collaboration.Style
	Topics map[string]collaboration.Topic
	// MaxRounds caps how many rounds the agents of one collaboration take in
	// all, so that they cannot go on forever. 0 means 50.
	MaxRounds int
}

// New returns an orchestrator engine whose tasks run on the assembled
// harnesses.
//
// Each task either names its harness (see Assign) or starts a collaboration
// (see Collaborate); names are resolved when the task runs, so harnesses may
// be registered after the engine is built. A task naming an unregistered
// harness fails without retry. System prompts are composed and warehouses and
// policies and the team validated here, once, so a binding to a missing
// fragment, a malformed warehouse name, a malformed policy or a malformed
// team fails New.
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
	contacts := make(map[string][]string, len(a.Policies))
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
		contacts[name] = p.Contacts
	}
	team := collaboration.Team{
		Style:        a.Style,
		Contacts:     contacts,
		Descriptions: maps.Clone(a.Descriptions),
		Topics:       maps.Clone(a.Topics),
		MaxRounds:    a.MaxRounds,
	}
	if err := team.Validate(); err != nil {
		return nil, fmt.Errorf("factory: %w", err)
	}
	b := &bridge{
		ws:         a.Workspace,
		reg:        a.Harnesses,
		prompts:    prompts,
		team:       team,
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
	team       collaboration.Team
	warehouses map[string]string // harness name -> its own warehouse
	policies   map[string]permission.Policy
	leases     *permission.Leases
}

func (b *bridge) Run(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	if entry, ok := run.Meta[collaborationKey]; ok {
		return b.collaborate(ctx, run, entry)
	}
	return b.runAgent(ctx, run)
}

// runAgent runs a task once on the harness it names, in an environment
// exposing what the harness's instance may access.
func (b *bridge) runAgent(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	name := run.Meta[HarnessKey]
	h, ok := b.reg.Get(name)
	if !ok {
		return orchestrator.Outcome{}, permanent{fmt.Errorf("factory: %w: %q", harness.ErrNotFound, name)}
	}
	files, warehouses := b.access(name)
	warehouseMounts := mounts(WarehouseTree, warehouses)
	home, isRound := run.Meta[homeKey]
	env, err := b.ws.Open(ctx, workspace.Setup{
		Mounts: append(mounts("", files), warehouseMounts...),
		Home:   home,
	})
	if err != nil {
		return orchestrator.Outcome{}, fmt.Errorf("factory: open workspace: %w", err)
	}
	defer env.Close()

	dirs := make([]harness.Dir, len(warehouseMounts))
	for i, m := range warehouseMounts {
		dirs[i] = harness.Dir{Path: env.Locate(m.Tree, m.Path), Write: !m.ReadOnly}
	}
	req := harness.Request{
		Input:        run.Input,
		SystemPrompt: joinPrompts(b.prompts[name], warehouseGuide(b.warehouses[name], warehouseMounts, dirs)),
		Env:          env,
		Dirs:         dirs,
		Events:       func(ev harness.Event) { run.Emit(ev.Kind, ev.Data) },
	}
	if isRound {
		req.SystemPrompt = joinPrompts(req.SystemPrompt, b.team.Guide(name, run.Meta[entryKey]))
		req.Conversation = harness.Keep
		if _, ok := run.Meta[continueKey]; ok {
			req.Conversation = harness.Continue
		}
	}
	resp, err := h.Run(ctx, req)
	if err != nil {
		if errors.Is(err, harness.ErrPermanent) {
			return orchestrator.Outcome{}, permanent{err}
		}
		return orchestrator.Outcome{}, err
	}
	return orchestrator.Succeeded(resp.Output), nil
}

// joinPrompts joins the non-empty parts of a system prompt with blank lines.
func joinPrompts(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

// access returns what the instance registered as name may access: its policy's
// workspace access, and its policy's warehouse access plus its own warehouse.
func (b *bridge) access(name string) (files, warehouses permission.Grants) {
	policy := b.policies[name]
	warehouses = slices.Clone(policy.Warehouses)
	if own, ok := b.warehouses[name]; ok {
		warehouses = append(warehouses, permission.Grant{Path: own, Access: permission.Write})
	}
	return policy.Files, warehouses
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
