// Package factory assembles the components into a unit that runs agents:
// harness instances from a registry, each run in its own environment on the
// shared workspace, with the system prompt, the warehouse and the permissions
// bound to its instance, working together as the assembly's team (see
// Unit.Collaborate). It is the only place that knows every component it
// assembles, and it knows each harness only through the unified
// harness.Harness interface.
//
// How runs are scheduled — concurrency, retries, waiting for write access,
// pausing, persistence — is not its concern: a unit runs what it is asked to,
// when it is asked to.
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
	"permission"
	"prompt"
	"workspace"
)

// WarehouseTree is the workspace tree that warehouses are in, one directory
// per warehouse. The workspace must provide it once any instance has or may
// access a warehouse.
const WarehouseTree = "warehouses"

// Assembly lists the parts Build puts together.
type Assembly struct {
	// Workspace is where every agent of the unit works. Required.
	// Collaborations need it to keep scratch space (workspace.Setup.Home):
	// each agent's conversation is kept there between its rounds.
	Workspace workspace.Workspace
	// Harnesses holds the harness instances the unit runs. Required.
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
	// Policies gives a harness instance, by registered name, what its runs
	// may do, whom it may contact in a collaboration included. An instance
	// without a policy can access no part of the workspace, no other
	// warehouse, and contact no one.
	Policies map[string]permission.Policy
	// Style is how the instances work together in a collaboration (see
	// Unit.Collaborate), and Topics are the topics of a collaboration.Bus.
	Style  collaboration.Style
	Topics map[string]collaboration.Topic
	// MaxRounds caps how many rounds the agents of one collaboration take in
	// all, so that they cannot go on forever. 0 means 50.
	MaxRounds int
}

// Unit is an assembly put together: it runs its harness instances, alone or
// as rounds of a collaboration of its team. It is safe for concurrent use.
type Unit struct {
	ws         workspace.Workspace
	reg        *harness.Registry
	prompts    map[string]string // harness name -> composed system prompt
	team       collaboration.Team
	warehouses map[string]string // harness name -> its own warehouse
	policies   map[string]permission.Policy
}

// Build puts a together.
//
// Instances are looked up by name when they run, so harnesses may be
// registered after the unit is built. System prompts are composed and
// warehouses, policies and the team validated here, once, so a binding to a
// missing fragment, a malformed warehouse name, a malformed policy or a
// malformed team fails Build.
func Build(a Assembly) (*Unit, error) {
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
	return &Unit{
		ws:         a.Workspace,
		reg:        a.Harnesses,
		prompts:    prompts,
		team:       team,
		warehouses: maps.Clone(a.Warehouses),
		policies:   policies,
	}, nil
}

// Run runs the instance registered as name once on input, on its own, its
// conversation discarded. Progress the harness reports goes to emit, which
// may be nil. An instance not registered fails with harness.ErrNotFound;
// harness errors are returned as they are.
func (u *Unit) Run(ctx context.Context, name string, input []byte, emit func(kind string, data []byte)) ([]byte, error) {
	return u.run(ctx, name, input, emit, nil)
}

// RunRound runs a round of a collaboration of the unit's team on its agent,
// like Run, keeping the agent's conversation in the workspace home the round
// names, continued when the round says so, and telling the agent its part in
// the collaboration.
func (u *Unit) RunRound(ctx context.Context, r collaboration.Round, emit func(kind string, data []byte)) ([]byte, error) {
	return u.run(ctx, r.Agent, []byte(r.Input), emit, &r)
}

// Collaborate runs the collaboration with the given ID of the unit's team
// (see collaboration.Team.Run): input goes, as a message from the user, to
// the instance registered as entry, and the agents work on it together, their
// rounds run through rounds, until entry answers. An entry not registered
// fails with harness.ErrNotFound.
func (u *Unit) Collaborate(ctx context.Context, id string, rounds collaboration.Rounds, emit func(kind string, data []byte), entry, input string) (string, error) {
	if _, ok := u.reg.Get(entry); !ok {
		return "", fmt.Errorf("factory: %w: %q", harness.ErrNotFound, entry)
	}
	return u.team.Run(ctx, id, rounds, emit, entry, input)
}

// Files returns the workspace access runs of the instance registered as name
// have: its policy's, normalized.
func (u *Unit) Files(name string) permission.Grants {
	return u.policies[name].Files
}

// run runs the instance registered as name once, in an environment exposing
// what it may access, as round r of a collaboration unless r is nil.
func (u *Unit) run(ctx context.Context, name string, input []byte, emit func(kind string, data []byte), r *collaboration.Round) ([]byte, error) {
	h, ok := u.reg.Get(name)
	if !ok {
		return nil, fmt.Errorf("factory: %w: %q", harness.ErrNotFound, name)
	}
	files, warehouses := u.access(name)
	warehouseMounts := mounts(WarehouseTree, warehouses)
	setup := workspace.Setup{Mounts: append(mounts("", files), warehouseMounts...)}
	if r != nil {
		setup.Home = r.Conversation
	}
	env, err := u.ws.Open(ctx, setup)
	if err != nil {
		return nil, fmt.Errorf("factory: open workspace: %w", err)
	}
	defer env.Close()

	dirs := make([]harness.Dir, len(warehouseMounts))
	for i, m := range warehouseMounts {
		dirs[i] = harness.Dir{Path: env.Locate(m.Tree, m.Path), Write: !m.ReadOnly}
	}
	req := harness.Request{
		Input:        input,
		SystemPrompt: joinPrompts(u.prompts[name], warehouseGuide(u.warehouses[name], warehouseMounts, dirs)),
		Env:          env,
		Dirs:         dirs,
	}
	if emit != nil {
		req.Events = func(ev harness.Event) { emit(ev.Kind, ev.Data) }
	}
	if r != nil {
		req.SystemPrompt = joinPrompts(req.SystemPrompt, u.team.Guide(name, r.Entry))
		req.Conversation = harness.Keep
		if r.Continue {
			req.Conversation = harness.Continue
		}
	}
	resp, err := h.Run(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Output, nil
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

// isWarehouseName reports whether w names a warehouse: one clean path element.
func isWarehouseName(w string) bool {
	return w != "" && w != "." && w != ".." && !strings.ContainsAny(w, `/\`)
}

// access returns what the instance registered as name may access: its policy's
// workspace access, and its policy's warehouse access plus its own warehouse.
func (u *Unit) access(name string) (files, warehouses permission.Grants) {
	policy := u.policies[name]
	warehouses = slices.Clone(policy.Warehouses)
	if own, ok := u.warehouses[name]; ok {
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
