package factory_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"factory"
	"harness"
	"orchestrator"
	"permission"
)

const (
	read  = permission.Read
	write = permission.Write
)

// showMounts replies with the mounts its environment was opened with, as
// "ro:path" / "rw:path" separated by spaces, a path in a tree other than the
// workspace prefixed with "tree:".
var showMounts = fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
	var parts []string
	for _, m := range req.Env.(*fakeEnv).mounts {
		mode := "rw:"
		if m.ReadOnly {
			mode = "ro:"
		}
		if m.Tree != "" {
			mode += m.Tree + ":"
		}
		parts = append(parts, mode+m.Path)
	}
	return harness.Response{Output: []byte(strings.Join(parts, " "))}, nil
})

// delegateTo delegates its input to worker with the given file access,
// awaits the result and replies with it — or with the delegation error.
func delegateTo(worker string, files ...harness.FileAccess) harness.Harness {
	return fn(func(ctx context.Context, req harness.Request) (harness.Response, error) {
		id, err := req.Delegator.Delegate(worker, req.Input, files...)
		if err != nil {
			return harness.Response{Output: []byte("error: " + err.Error())}, nil
		}
		resp, err := req.Delegator.Await(ctx, id)
		if err != nil {
			return harness.Response{}, err
		}
		return resp, nil
	})
}

func assembleWith(t *testing.T, reg *harness.Registry, p map[string]permission.Policy, opts ...orchestrator.Option) *orchestrator.Engine {
	t.Helper()
	return assemble(t, factory.Assembly{Workspace: fakeWorkspace{}, Harnesses: reg, Policies: p}, opts...)
}

func output(t *testing.T, e *orchestrator.Engine, name string) string {
	t.Helper()
	snap := runOn(t, e, name, orchestrator.Task{})
	if snap.State != orchestrator.StateSucceeded {
		t.Fatalf("%s: state %s: %s", name, snap.State, snap.Err)
	}
	return string(snap.Output)
}

func TestTaskGetsItsPolicyAsMounts(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "coder", showMounts)
	register(t, reg, "stranger", showMounts)
	e := assembleWith(t, reg, map[string]permission.Policy{
		"coder": {Files: permission.Grants{{Path: "src", Access: write}, {Path: ".", Access: read}}},
	})
	if got := output(t, e, "coder"); got != "ro:. rw:src" {
		t.Fatalf("coder mounts %q", got)
	}
	if got := output(t, e, "stranger"); got != "" {
		t.Fatalf("an instance without a policy got mounts %q", got)
	}
}

func TestDelegationHandsDownAccess(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []harness.FileAccess
		want  string
	}{
		{"whole", nil, "ro:. rw:src"},
		{"narrowed", []harness.FileAccess{{Path: "src/auth", Write: true}}, "rw:src/auth"},
		{"read only", []harness.FileAccess{{Path: "src", Write: false}}, "ro:src"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := harness.NewRegistry()
			register(t, reg, "boss", delegateTo("worker", tc.files...))
			register(t, reg, "worker", showMounts)
			e := assembleWith(t, reg, map[string]permission.Policy{
				"boss": {
					Files:      permission.Grants{{Path: ".", Access: read}, {Path: "src", Access: write}},
					DelegateTo: []string{"worker"},
				},
				// The worker's own policy is broader; the boss's authority caps it.
				"worker": {Files: permission.Grants{{Path: ".", Access: write}}},
			}, orchestrator.WithConcurrency(2))
			if got := output(t, e, "boss"); got != tc.want {
				t.Fatalf("worker mounts %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkerPolicyCapsHandedDownAccess(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "boss", delegateTo("worker"))
	register(t, reg, "worker", showMounts)
	e := assembleWith(t, reg, map[string]permission.Policy{
		"boss":   {Files: permission.Grants{{Path: ".", Access: write}}, DelegateTo: []string{"worker"}},
		"worker": {Files: permission.Grants{{Path: "docs", Access: read}}},
	}, orchestrator.WithConcurrency(2))
	if got := output(t, e, "boss"); got != "ro:docs" {
		t.Fatalf("worker mounts %q, want its own policy's ro:docs", got)
	}
}

func TestDelegationDenied(t *testing.T) {
	for _, tc := range []struct {
		name   string
		boss   harness.Harness
		policy permission.Policy
	}{
		{"widening", delegateTo("worker", harness.FileAccess{Path: "src", Write: true}),
			permission.Policy{Files: permission.Grants{{Path: "src", Access: read}}, DelegateTo: []string{"worker"}}},
		{"not allowed", delegateTo("worker"),
			permission.Policy{Files: permission.Grants{{Path: ".", Access: write}}}},
		{"escaping path", delegateTo("worker", harness.FileAccess{Path: "../outside"}),
			permission.Policy{Files: permission.Grants{{Path: ".", Access: write}}, DelegateTo: []string{"worker"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := harness.NewRegistry()
			register(t, reg, "boss", tc.boss)
			register(t, reg, "worker", showMounts)
			e := assembleWith(t, reg, map[string]permission.Policy{"boss": tc.policy}, orchestrator.WithConcurrency(2))
			if got := output(t, e, "boss"); !strings.HasPrefix(got, "error:") {
				t.Fatalf("delegation went through: %q", got)
			}
			if n := len(e.List()); n != 1 {
				t.Fatalf("%d tasks: a denied delegation must not create one", n)
			}
		})
	}
}

func TestDelegationLimits(t *testing.T) {
	var errs []error
	reg := harness.NewRegistry()
	register(t, reg, "worker", showMounts)
	register(t, reg, "boss", fn(func(ctx context.Context, req harness.Request) (harness.Response, error) {
		for range 2 {
			_, err := req.Delegator.Delegate("worker", nil)
			errs = append(errs, err)
		}
		return harness.Response{}, nil
	}))
	e := assembleWith(t, reg, map[string]permission.Policy{
		"boss": {DelegateTo: []string{"worker"}, MaxChildren: 1},
	}, orchestrator.WithConcurrency(2))
	output(t, e, "boss")
	if errs[0] != nil || !errors.Is(errs[1], permission.ErrDenied) {
		t.Fatalf("errors %v, want the second delegation denied", errs)
	}
}

func TestDelegationDepthLimit(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "boss", delegateTo("middle"))
	register(t, reg, "middle", delegateTo("leaf"))
	register(t, reg, "leaf", showMounts)
	e := assembleWith(t, reg, map[string]permission.Policy{
		"boss":   {DelegateTo: []string{"middle"}},
		"middle": {DelegateTo: []string{"leaf"}, MaxDepth: 1},
	}, orchestrator.WithConcurrency(3))
	if got := output(t, e, "boss"); !strings.Contains(got, "depth") {
		t.Fatalf("a task at depth 1 delegated past MaxDepth 1: %q", got)
	}
}

func TestOverlappingWriterWaits(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	reg := harness.NewRegistry()
	register(t, reg, "holder", fn(func(context.Context, harness.Request) (harness.Response, error) {
		close(started)
		<-release
		return harness.Response{}, nil
	}))
	register(t, reg, "writer", showMounts)
	register(t, reg, "reader", showMounts)
	e := assembleWith(t, reg, map[string]permission.Policy{
		"holder": {Files: permission.Grants{{Path: "src", Access: write}}},
		"writer": {Files: permission.Grants{{Path: "src/auth", Access: write}}},
		"reader": {Files: permission.Grants{{Path: "src", Access: read}}},
	}, orchestrator.WithConcurrency(3))
	if _, err := e.Submit(factory.Assign(orchestrator.Task{ID: "holder"}, "holder")); err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := e.Submit(factory.Assign(orchestrator.Task{ID: "writer"}, "writer")); err != nil {
		t.Fatal(err)
	}
	if got := output(t, e, "reader"); got != "ro:src" { // reading is never held up
		t.Fatalf("reader mounts %q", got)
	}
	snap, _ := e.Get("writer")
	if snap.State != orchestrator.StateQueued || !strings.Contains(snap.Blocked, "holder") {
		t.Fatalf("writer: state %s, blocked %q: want it queued behind holder", snap.State, snap.Blocked)
	}
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	snap, err := e.Wait(ctx, "writer")
	if err != nil || snap.State != orchestrator.StateSucceeded || string(snap.Output) != "rw:src/auth" {
		t.Fatalf("writer: %v, state %s, output %q", err, snap.State, snap.Output)
	}
}

func TestSiblingWritersTakeTurnsButDescendantsWriteAlongside(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 2)
	reg := harness.NewRegistry()
	register(t, reg, "slow", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		started <- string(req.Input)
		if string(req.Input) == "first" {
			<-release
		}
		return harness.Response{}, nil
	}))
	register(t, reg, "boss", fn(func(ctx context.Context, req harness.Request) (harness.Response, error) {
		first, err := req.Delegator.Delegate("slow", []byte("first"), harness.FileAccess{Path: "src/auth", Write: true})
		if err != nil {
			return harness.Response{}, err
		}
		if <-started != "first" {
			return harness.Response{}, errors.New("the first sibling did not start first")
		}
		second, err := req.Delegator.Delegate("slow", []byte("second"), harness.FileAccess{Path: "src", Write: true})
		if err != nil {
			return harness.Response{}, err
		}
		select {
		case <-started:
			return harness.Response{}, errors.New("overlapping siblings ran at the same time")
		case <-time.After(100 * time.Millisecond):
		}
		close(release)
		for _, id := range []string{first, second} {
			if _, err := req.Delegator.Await(ctx, id); err != nil {
				return harness.Response{}, err
			}
		}
		return harness.Response{}, nil
	}))
	e := assembleWith(t, reg, map[string]permission.Policy{
		// The boss writes src itself while its delegates write inside it.
		"boss": {Files: permission.Grants{{Path: "src", Access: write}}, DelegateTo: []string{"slow"}},
		"slow": {Files: permission.Grants{{Path: ".", Access: write}}},
	}, orchestrator.WithConcurrency(3))
	output(t, e, "boss")
}

func TestCannotTouchWorkNotDelegated(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "idle", showMounts)
	register(t, reg, "meddler", fn(func(ctx context.Context, req harness.Request) (harness.Response, error) {
		victim := string(req.Input)
		_, awaitErr := req.Delegator.Await(ctx, victim)
		cancelErr := req.Delegator.Cancel(victim)
		if !errors.Is(awaitErr, permission.ErrDenied) || !errors.Is(cancelErr, permission.ErrDenied) {
			return harness.Response{}, errors.New("touched a task it did not delegate")
		}
		return harness.Response{}, nil
	}))
	e := assembleWith(t, reg, nil)
	victim := runOn(t, e, "idle", orchestrator.Task{})
	if snap := runOn(t, e, "meddler", orchestrator.Task{Input: []byte(victim.ID)}); snap.State != orchestrator.StateSucceeded {
		t.Fatalf("state %s: %s", snap.State, snap.Err)
	}
}

func TestMalformedPolicyFailsNew(t *testing.T) {
	_, err := factory.New(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Policies:  map[string]permission.Policy{"x": {Files: permission.Grants{{Path: "../etc", Access: read}}}},
	})
	if err == nil {
		t.Fatal("a policy reaching outside the workspace was accepted")
	}
}

func TestNilWorkspaceFailsNew(t *testing.T) {
	if _, err := factory.New(factory.Assembly{Harnesses: harness.NewRegistry()}); err == nil {
		t.Fatal("an assembly without a workspace was accepted")
	}
}
