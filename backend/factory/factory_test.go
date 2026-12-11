package factory_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"factory"
	"harness"
	"orchestrator"
	"permission"
	"workspace"
)

const testTimeout = 5 * time.Second

// build assembles reg on a fake workspace, letting every registered harness
// delegate to every other one and access no files.
func build(t *testing.T, reg *harness.Registry, opts ...orchestrator.Option) *orchestrator.Engine {
	t.Helper()
	policies := map[string]permission.Policy{}
	for _, name := range reg.Names() {
		policies[name] = permission.Policy{DelegateTo: reg.Names()}
	}
	return assemble(t, factory.Assembly{Workspace: fakeWorkspace{}, Harnesses: reg, Policies: policies}, opts...)
}

// fakeWorkspace opens environments that execute nothing and remember the
// mounts they were opened with.
type fakeWorkspace struct{}

func (fakeWorkspace) Open(_ context.Context, mounts []workspace.Mount) (workspace.Env, error) {
	return &fakeEnv{mounts: mounts}, nil
}

type fakeEnv struct{ mounts []workspace.Mount }

func (*fakeEnv) Run(context.Context, string, []string, map[string]string, []byte, func([]byte)) ([]byte, error) {
	return nil, errors.New("the fake environment runs nothing")
}
func (*fakeEnv) Path(name string) string         { return name }
func (*fakeEnv) WriteFile(string, []byte) error  { return nil }
func (*fakeEnv) ReadFile(string) ([]byte, error) { return nil, os.ErrNotExist }
func (*fakeEnv) Locate(tree, p string) string    { return "/" + tree + "/" + p }
func (*fakeEnv) Close() error                    { return nil }

func assemble(t *testing.T, a factory.Assembly, opts ...orchestrator.Option) *orchestrator.Engine {
	t.Helper()
	e, err := factory.New(a, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		if err := e.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	return e
}

func runOn(t *testing.T, e *orchestrator.Engine, name string, task orchestrator.Task) orchestrator.Snapshot {
	t.Helper()
	id, err := e.Submit(factory.Assign(task, name))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	snap, err := e.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return snap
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

func TestRoutesByName(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "a", echo("a:"))
	register(t, reg, "b", echo("b:"))
	e := build(t, reg)
	for _, name := range []string{"a", "b"} {
		snap := runOn(t, e, name, orchestrator.Task{Input: []byte("x")})
		if snap.State != orchestrator.StateSucceeded || string(snap.Output) != name+":x" {
			t.Fatalf("%s: state %s output %q", name, snap.State, snap.Output)
		}
	}
}

func TestUnregisteredHarnessFailsWithoutRetry(t *testing.T) {
	e := build(t, harness.NewRegistry(), orchestrator.WithMaxAttempts(3))
	snap := runOn(t, e, "missing", orchestrator.Task{})
	if snap.State != orchestrator.StateFailed || snap.Attempt != 1 {
		t.Fatalf("state %s attempt %d, want failed after 1", snap.State, snap.Attempt)
	}
	if !strings.Contains(snap.Err, `"missing"`) {
		t.Fatalf("err %q does not name the harness", snap.Err)
	}
}

func TestHarnessRegisteredAfterBuild(t *testing.T) {
	reg := harness.NewRegistry()
	e := build(t, reg)
	register(t, reg, "late", echo(""))
	if snap := runOn(t, e, "late", orchestrator.Task{}); snap.State != orchestrator.StateSucceeded {
		t.Fatalf("state %s", snap.State)
	}
}

func TestErrorRetryMapping(t *testing.T) {
	var transient, permanent atomic.Int32
	reg := harness.NewRegistry()
	register(t, reg, "transient", fn(func(context.Context, harness.Request) (harness.Response, error) {
		if transient.Add(1) < 3 {
			return harness.Response{}, errors.New("flaky")
		}
		return harness.Response{}, nil
	}))
	register(t, reg, "permanent", fn(func(context.Context, harness.Request) (harness.Response, error) {
		permanent.Add(1)
		return harness.Response{}, fmt.Errorf("bad prompt: %w", harness.ErrPermanent)
	}))
	e := build(t, reg, orchestrator.WithMaxAttempts(3), orchestrator.WithBackoff(func(int) time.Duration { return 0 }))

	if snap := runOn(t, e, "transient", orchestrator.Task{}); snap.State != orchestrator.StateSucceeded || snap.Attempt != 3 {
		t.Fatalf("transient: state %s attempt %d, want succeeded on 3", snap.State, snap.Attempt)
	}
	snap := runOn(t, e, "permanent", orchestrator.Task{})
	if snap.State != orchestrator.StateFailed || permanent.Load() != 1 {
		t.Fatalf("permanent: state %s calls %d, want failed after 1", snap.State, permanent.Load())
	}
	if strings.Count(snap.Err, "permanent failure") != 1 {
		t.Fatalf("err %q: error text must not be altered", snap.Err)
	}
}

func TestEventsReachTheEngine(t *testing.T) {
	var mu sync.Mutex
	var kinds []string
	reg := harness.NewRegistry()
	register(t, reg, "chatty", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		req.Emit("progress", []byte("50%"))
		return harness.Response{}, nil
	}))
	e := build(t, reg, orchestrator.WithEventSink(func(ev orchestrator.Event) {
		mu.Lock()
		kinds = append(kinds, ev.Kind+":"+string(ev.Data))
		mu.Unlock()
	}))
	runOn(t, e, "chatty", orchestrator.Task{})
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if err := e.Shutdown(ctx); err != nil { // drains the sink
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(kinds, "progress:50%") {
		t.Fatalf("events %v lack the harness progress event", kinds)
	}
}

func TestCancelReachesTheHarness(t *testing.T) {
	started := make(chan struct{})
	var cause atomic.Value
	reg := harness.NewRegistry()
	register(t, reg, "slow", fn(func(ctx context.Context, _ harness.Request) (harness.Response, error) {
		close(started)
		<-ctx.Done()
		cause.Store(context.Cause(ctx))
		return harness.Response{}, ctx.Err()
	}))
	e := build(t, reg)
	id, err := e.Submit(factory.Assign(orchestrator.Task{}, "slow"))
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	snap, err := e.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != orchestrator.StateCancelled || !errors.Is(cause.Load().(error), orchestrator.CauseCancelled) {
		t.Fatalf("state %s cause %v", snap.State, cause.Load())
	}
}

func TestAssignDoesNotMutateTheTask(t *testing.T) {
	meta := map[string]string{"k": "v"}
	task := factory.Assign(orchestrator.Task{Meta: meta}, "a")
	if _, leaked := meta[factory.HarnessKey]; leaked {
		t.Fatal("Assign mutated the caller's Meta")
	}
	if task.Meta["k"] != "v" || task.Meta[factory.HarnessKey] != "a" {
		t.Fatalf("meta %v", task.Meta)
	}
}

func TestNilRegistry(t *testing.T) {
	if _, err := factory.New(factory.Assembly{Workspace: fakeWorkspace{}}); err == nil {
		t.Fatal("nil registry accepted")
	}
}
