package factory_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"collaboration"
	"factory"
	"harness"
	"workspace"
)

// fakeWorkspace opens environments that execute nothing and remember what
// they were opened with.
type fakeWorkspace struct{}

func (fakeWorkspace) Open(_ context.Context, setup workspace.Setup) (workspace.Env, error) {
	return &fakeEnv{setup: setup}, nil
}

type fakeEnv struct{ setup workspace.Setup }

func (*fakeEnv) Run(context.Context, string, []string, map[string]string, []byte, func([]byte)) ([]byte, error) {
	return nil, errors.New("the fake environment runs nothing")
}
func (*fakeEnv) Path(name string) string         { return name }
func (*fakeEnv) WriteFile(string, []byte) error  { return nil }
func (*fakeEnv) ReadFile(string) ([]byte, error) { return nil, os.ErrNotExist }
func (*fakeEnv) Locate(tree, p string) string    { return "/" + tree + "/" + p }
func (*fakeEnv) Close() error                    { return nil }

// build puts a together on the fake workspace.
func build(t *testing.T, a factory.Assembly) *factory.Unit {
	t.Helper()
	a.Workspace = fakeWorkspace{}
	u, err := factory.Build(a)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// round is a first round of the instance registered as name, on input, in a
// collaboration it started.
func round(name, input string) collaboration.Round {
	return collaboration.Round{ID: "c." + name, Agent: name, Input: input, Conversation: "c-" + name, Entry: name}
}

// output runs a round of the instance registered as name on u and returns its
// output.
func output(t *testing.T, u *factory.Unit, name string) string {
	t.Helper()
	out, err := u.RunRound(context.Background(), round(name, ""), nil)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(out)
}

func register(t *testing.T, reg *harness.Registry, name string, h harness.Harness) {
	t.Helper()
	if err := reg.Register(name, h); err != nil {
		t.Fatal(err)
	}
}

// fn adapts a function to harness.Harness.
type fn func(context.Context, harness.Request) (harness.Response, error)

func (f fn) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	return f(ctx, req)
}

func echo(prefix string) harness.Harness {
	return fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		return harness.Response{Output: append([]byte(prefix), req.Input...)}, nil
	})
}

func TestRunsByName(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "a", echo("a:"))
	register(t, reg, "b", echo("b:"))
	u := build(t, factory.Assembly{Harnesses: reg})
	for _, name := range []string{"a", "b"} {
		out, err := u.RunRound(context.Background(), round(name, "x"), nil)
		if err != nil || string(out) != name+":x" {
			t.Fatalf("%s: %v, output %q", name, err, out)
		}
	}
}

func TestUnregisteredInstanceFails(t *testing.T) {
	u := build(t, factory.Assembly{Harnesses: harness.NewRegistry()})
	_, err := u.RunRound(context.Background(), round("missing", ""), nil)
	if !errors.Is(err, harness.ErrNotFound) || !strings.Contains(err.Error(), `"missing"`) {
		t.Fatalf("err %v: want harness.ErrNotFound naming the instance", err)
	}
}

func TestInstanceRegisteredAfterBuild(t *testing.T) {
	reg := harness.NewRegistry()
	u := build(t, factory.Assembly{Harnesses: reg})
	register(t, reg, "late", echo("late"))
	if got := output(t, u, "late"); got != "late" {
		t.Fatalf("output %q", got)
	}
}

func TestHarnessErrorsAreReturnedAsTheyAre(t *testing.T) {
	bad := fmt.Errorf("bad prompt: %w", harness.ErrPermanent)
	reg := harness.NewRegistry()
	register(t, reg, "bad", fn(func(context.Context, harness.Request) (harness.Response, error) {
		return harness.Response{}, bad
	}))
	u := build(t, factory.Assembly{Harnesses: reg})
	if _, err := u.RunRound(context.Background(), round("bad", ""), nil); err != bad {
		t.Fatalf("err %v, want the harness's own error", err)
	}
}

func TestProgressReachesEmit(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "chatty", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		req.Emit("progress", []byte("50%"))
		return harness.Response{}, nil
	}))
	u := build(t, factory.Assembly{Harnesses: reg})
	var events []string
	if _, err := u.RunRound(context.Background(), round("chatty", ""), func(kind string, data []byte) {
		events = append(events, kind+":"+string(data))
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(events, []string{"progress:50%"}) {
		t.Fatalf("events %v", events)
	}
	if _, err := u.RunRound(context.Background(), round("chatty", ""), nil); err != nil { // nil emit discards
		t.Fatal(err)
	}
}

func TestContextReachesTheHarness(t *testing.T) {
	stop := errors.New("stop")
	reg := harness.NewRegistry()
	register(t, reg, "slow", fn(func(ctx context.Context, _ harness.Request) (harness.Response, error) {
		<-ctx.Done()
		return harness.Response{}, context.Cause(ctx)
	}))
	u := build(t, factory.Assembly{Harnesses: reg})
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(stop)
	if _, err := u.RunRound(ctx, round("slow", ""), nil); err != stop {
		t.Fatalf("err %v, want the cause the harness saw", err)
	}
}

func TestNilRegistryFailsBuild(t *testing.T) {
	if _, err := factory.Build(factory.Assembly{Workspace: fakeWorkspace{}}); err == nil {
		t.Fatal("nil registry accepted")
	}
}

func TestNilWorkspaceFailsBuild(t *testing.T) {
	if _, err := factory.Build(factory.Assembly{Harnesses: harness.NewRegistry()}); err == nil {
		t.Fatal("an assembly without a workspace was accepted")
	}
}
