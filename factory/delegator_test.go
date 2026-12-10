package factory_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"harness"
	"orchestrator"
)

// supervisor delegates its input to each named worker, awaits them all and
// joins their outputs.
func supervisor(workers ...string) harness.Harness {
	return fn(func(ctx context.Context, req harness.Request) (harness.Response, error) {
		var ids []string
		for _, w := range workers {
			id, err := req.Delegator.Delegate(w, req.Input)
			if err != nil {
				return harness.Response{}, err
			}
			ids = append(ids, id)
		}
		var outs []string
		for _, id := range ids {
			resp, err := req.Delegator.Await(ctx, id)
			if err != nil {
				return harness.Response{}, err
			}
			outs = append(outs, string(resp.Output))
		}
		return harness.Response{Output: []byte(strings.Join(outs, ","))}, nil
	})
}

func TestDelegateAndAwait(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "a", echo("a:"))
	register(t, reg, "b", echo("b:"))
	register(t, reg, "boss", supervisor("a", "b"))
	e := build(t, reg, orchestrator.WithConcurrency(3))

	snap := runOn(t, e, "boss", orchestrator.Task{Input: []byte("x")})
	if snap.State != orchestrator.StateSucceeded || string(snap.Output) != "a:x,b:x" {
		t.Fatalf("state %s output %q", snap.State, snap.Output)
	}
	var children []string
	for _, s := range e.List() {
		if s.Parent == snap.ID {
			children = append(children, s.Meta["harness"])
		}
	}
	if len(children) != 2 {
		t.Fatalf("children %v: delegated work must be child tasks of the delegator", children)
	}
}

func TestDelegateToUnregisteredHarness(t *testing.T) {
	var delegateErr error
	reg := harness.NewRegistry()
	register(t, reg, "boss", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		_, delegateErr = req.Delegator.Delegate("missing", nil)
		return harness.Response{}, nil
	}))
	e := build(t, reg)
	runOn(t, e, "boss", orchestrator.Task{})
	if !errors.Is(delegateErr, harness.ErrNotFound) {
		t.Fatalf("delegate: %v, want ErrNotFound", delegateErr)
	}
	if n := len(e.List()); n != 1 {
		t.Fatalf("%d tasks: no child task may be created for an unknown harness", n)
	}
}

func TestAwaitReportsFailedWork(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "broken", fn(func(context.Context, harness.Request) (harness.Response, error) {
		return harness.Response{}, errors.New("worker exploded")
	}))
	register(t, reg, "boss", supervisor("broken"))
	e := build(t, reg, orchestrator.WithConcurrency(2))

	snap := runOn(t, e, "boss", orchestrator.Task{})
	if snap.State != orchestrator.StateFailed {
		t.Fatalf("state %s, want failed", snap.State)
	}
	for _, want := range []string{"broken", "failed", "worker exploded"} {
		if !strings.Contains(snap.Err, want) {
			t.Fatalf("err %q lacks %q", snap.Err, want)
		}
	}
}

func TestCancelDelegatedWork(t *testing.T) {
	started := make(chan struct{})
	reg := harness.NewRegistry()
	register(t, reg, "slow", fn(func(ctx context.Context, _ harness.Request) (harness.Response, error) {
		close(started)
		<-ctx.Done()
		return harness.Response{}, ctx.Err()
	}))
	register(t, reg, "boss", fn(func(ctx context.Context, req harness.Request) (harness.Response, error) {
		id, err := req.Delegator.Delegate("slow", nil)
		if err != nil {
			return harness.Response{}, err
		}
		<-started
		if err := req.Delegator.Cancel(id); err != nil {
			return harness.Response{}, err
		}
		_, err = req.Delegator.Await(ctx, id)
		return harness.Response{Output: []byte(err.Error())}, nil
	}))
	e := build(t, reg, orchestrator.WithConcurrency(2))

	snap := runOn(t, e, "boss", orchestrator.Task{})
	if snap.State != orchestrator.StateSucceeded || !strings.Contains(string(snap.Output), "cancelled") {
		t.Fatalf("state %s, await error %q: want the child reported as cancelled", snap.State, snap.Output)
	}
}
