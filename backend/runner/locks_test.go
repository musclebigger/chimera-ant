package runner_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"factory"
	"harness"
	"permission"
	"runner"
)

const (
	read  = permission.Read
	write = permission.Write
)

func files(path string, access permission.Access) permission.Policy {
	return permission.Policy{Files: permission.Grants{{Path: path, Access: access}}}
}

// TestConcurrencyCapsRunningRounds has a lead give three workers work at
// once, with room for two rounds at a time: the third starts only once one of
// the first two is done.
func TestConcurrencyCapsRunningRounds(t *testing.T) {
	worker := newBlocking()
	reg := harness.NewRegistry()
	register(t, reg, "lead", lead(`<send to="a">x</send><send to="b">x</send><send to="c">x</send>`))
	for _, name := range []string{"a", "b", "c"} {
		register(t, reg, name, worker)
	}
	u := build(t, factory.Assembly{Harnesses: reg, Policies: leading("a", "b", "c")})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, _, err := collaborate(t, u, runner.Options{Concurrency: 2}, "lead", "go"); err != nil {
			t.Error(err)
		}
	}()
	waitFor(t, worker.started)
	waitFor(t, worker.started)
	select {
	case <-worker.started:
		t.Fatal("a third round started beside two")
	case <-time.After(100 * time.Millisecond):
	}
	worker.release <- struct{}{}
	waitFor(t, worker.started)
	close(worker.release)
	waitFor(t, done)
}

// TestOverlappingWritersTakeTurns has a lead give work at once to a holder
// writing src/a, a wide writer of src, a narrow writer of src/b and a reader
// of src. The reader goes ahead; the wide writer waits for the holder, and
// the narrow writer, though it overlaps no running round, waits for the wide
// one queued before it, so that wide writers are not starved.
func TestOverlappingWritersTakeTurns(t *testing.T) {
	holder := newBlocking()
	readerRan := make(chan struct{})
	reg := harness.NewRegistry()
	register(t, reg, "lead",
		lead(`<send to="holder">x</send><send to="wide">x</send><send to="narrow">x</send><send to="reader">x</send>`))
	register(t, reg, "holder", fn(func(ctx context.Context, req harness.Request) (harness.Response, error) {
		req.Emit("hello", []byte("holder"))
		return holder.Run(ctx, req)
	}))
	register(t, reg, "wide", reply("wide", "ok"))
	register(t, reg, "narrow", reply("narrow", "ok"))
	register(t, reg, "reader", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		req.Emit("hello", []byte("reader"))
		close(readerRan)
		return harness.Response{Output: []byte("ok")}, nil
	}))
	policies := leading("holder", "wide", "narrow", "reader")
	policies["holder"], policies["wide"], policies["narrow"] = files("src/a", write), files("src", write), files("src/b", write)
	policies["reader"] = files("src", read)
	u := build(t, factory.Assembly{Harnesses: reg, Policies: policies})

	done := make(chan *events, 1)
	go func() {
		_, evs, err := collaborate(t, u, runner.Options{}, "lead", "go")
		if err != nil {
			t.Error(err)
		}
		done <- evs
	}()
	waitFor(t, holder.started)
	waitFor(t, readerRan) // reading is never held up
	close(holder.release)
	var evs *events
	select {
	case evs = <-done:
	case <-time.After(testTimeout):
		t.Fatal("the collaboration did not end")
	}

	round := evs.rounds()
	blockedBy := map[string]string{}
	for _, ev := range evs.list() {
		if ev.Kind == "blocked" {
			blockedBy[ev.Round] = string(ev.Data)
		}
	}
	if len(blockedBy) != 2 || !strings.HasSuffix(blockedBy[round["wide"]], round["holder"]) ||
		!strings.HasSuffix(blockedBy[round["narrow"]], round["wide"]) {
		t.Fatalf("blocked %v (rounds %v): want wide waiting for holder, narrow for wide", blockedBy, round)
	}
	if evs.index(round["wide"], "state.running") < evs.index(round["holder"], "state.succeeded") ||
		evs.index(round["narrow"], "state.running") < evs.index(round["wide"], "state.succeeded") {
		t.Fatalf("events %v: want holder, then wide, then narrow", evs.list())
	}
}

// TestWarehouseWritersDoNotWait: concurrent writers of a warehouse are the
// storage's concern, not the runner's.
func TestWarehouseWritersDoNotWait(t *testing.T) {
	holder := newBlocking()
	writerRan := make(chan struct{})
	reg := harness.NewRegistry()
	register(t, reg, "lead", lead(`<send to="holder">x</send><send to="writer">x</send>`))
	register(t, reg, "holder", holder)
	register(t, reg, "writer", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		close(writerRan)
		return harness.Response{Output: []byte("ok")}, nil
	}))
	policies := leading("holder", "writer")
	policies["writer"] = permission.Policy{Warehouses: permission.Grants{{Path: "busy", Access: write}}}
	u := build(t, factory.Assembly{Harnesses: reg, Policies: policies, Warehouses: map[string]string{"holder": "busy"}})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, _, err := collaborate(t, u, runner.Options{}, "lead", "go"); err != nil {
			t.Error(err)
		}
	}()
	waitFor(t, holder.started)
	waitFor(t, writerRan)
	close(holder.release)
	waitFor(t, done)
}
