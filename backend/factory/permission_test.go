package factory_test

import (
	"context"
	"strings"
	"testing"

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
	for _, m := range req.Env.(*fakeEnv).setup.Mounts {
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
