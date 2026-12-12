package orchestrator_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"runner/orchestrator"
)

// locks is a fair Admission over named exclusive resources, which a task lists
// in Meta["needs"], comma-separated.
type locks struct {
	mu       sync.Mutex
	held     map[string]string // resource -> holder
	admitted int
	released int
}

func newLocks() *locks { return &locks{held: map[string]string{}} }

func needs(s orchestrator.Snapshot) []string {
	var out []string
	for r := range strings.SplitSeq(s.Meta["needs"], ",") {
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}

func (l *locks) Admit(t orchestrator.Snapshot, ahead []orchestrator.Snapshot) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, q := range ahead {
		for _, r := range needs(t) {
			if slices.Contains(needs(q), r) {
				return &orchestrator.Blocked{By: []string{q.ID}, Reason: "behind " + q.ID}
			}
		}
	}
	var by []string
	for _, r := range needs(t) {
		if h, ok := l.held[r]; ok {
			by = append(by, h)
		}
	}
	if len(by) > 0 {
		return &orchestrator.Blocked{By: by, Reason: "held by " + strings.Join(by, ",")}
	}
	for _, r := range needs(t) {
		l.held[r] = t.ID
	}
	l.admitted++
	return nil
}

func (l *locks) Release(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for r, h := range l.held {
		if h == id {
			delete(l.held, r)
		}
	}
	l.released++
}

func (l *locks) balanced() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.admitted == l.released && len(l.held) == 0
}

func task(id string, resources ...string) orchestrator.Task {
	return orchestrator.Task{ID: id, Meta: map[string]string{"needs": strings.Join(resources, ",")}}
}

// gated runs tasks named in gates until their gate is closed, and records the
// order in which attempts start.
type gated struct {
	mu      sync.Mutex
	order   []string
	gates   map[string]chan struct{}
	started chan string
}

func newGated(ids ...string) *gated {
	g := &gated{gates: map[string]chan struct{}{}, started: make(chan string, 64)}
	for _, id := range ids {
		g.gates[id] = make(chan struct{})
	}
	return g
}

func (g *gated) Run(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	g.mu.Lock()
	g.order = append(g.order, run.TaskID)
	gate := g.gates[run.TaskID]
	g.mu.Unlock()
	g.started <- run.TaskID
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return orchestrator.Outcome{}, ctx.Err()
		}
	}
	return orchestrator.Succeeded(nil), nil
}

func (g *gated) open(id string) { close(g.gates[id]) }

func (g *gated) startOrder() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.order)
}

func TestBlockedTaskWaitsForRelease(t *testing.T) {
	l, g := newLocks(), newGated("a")
	var events []string
	var mu sync.Mutex
	e := start(t, g, orchestrator.WithAdmission(l), orchestrator.WithEventSink(func(ev orchestrator.Event) {
		if ev.TaskID == "b" {
			mu.Lock()
			events = append(events, ev.Kind)
			mu.Unlock()
		}
	}))
	submit(t, e, task("a", "x"))
	<-g.started
	submit(t, e, task("b", "x"))
	snap := waitState(t, e, "b", orchestrator.StateQueued)
	if !strings.Contains(snap.Blocked, "held by a") {
		t.Fatalf("Blocked %q does not say why", snap.Blocked)
	}
	g.open("a")
	snap = wait(t, e, "b")
	expectState(t, snap, orchestrator.StateSucceeded)
	if snap.Blocked != "" {
		t.Fatalf("Blocked %q left after the task ran", snap.Blocked)
	}
	shutdown(t, e)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(events, []string{"state.queued", "blocked", "state.running", "state.succeeded"}) {
		t.Fatalf("events of b: %v", events)
	}
	if !l.balanced() {
		t.Fatal("every admitted run must be released exactly once")
	}
}

func TestBlockedTaskDoesNotHoldUpOthers(t *testing.T) {
	l, g := newLocks(), newGated("a")
	e := start(t, g, orchestrator.WithAdmission(l))
	submit(t, e, task("a", "x"))
	<-g.started
	submit(t, e, task("b", "x"))
	submit(t, e, task("c", "y"))
	expectState(t, wait(t, e, "c"), orchestrator.StateSucceeded)
	expectState(t, mustGet(t, e, "b"), orchestrator.StateQueued)
	g.open("a")
	expectState(t, wait(t, e, "b"), orchestrator.StateSucceeded)
}

func TestWaitingTaskIsNotOvertaken(t *testing.T) {
	l, g := newLocks(), newGated("a")
	e := start(t, g, orchestrator.WithAdmission(l))
	submit(t, e, task("a", "x"))
	<-g.started
	submit(t, e, task("b", "x", "y")) // waits for x
	submit(t, e, task("c", "y"))      // y is free, but b is ahead and needs it
	waitState(t, e, "c", orchestrator.StateQueued)
	g.open("a")
	wait(t, e, "c")
	if got := g.startOrder(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("start order %v: c overtook b", got)
	}
}

func TestAdmissionErrorFailsTask(t *testing.T) {
	refuse := admitFunc(func(orchestrator.Snapshot, []orchestrator.Snapshot) error { return errors.New("never") })
	var ran bool
	h := orchestrator.HarnessFunc(func(context.Context, orchestrator.Run) (orchestrator.Outcome, error) {
		ran = true
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithAdmission(refuse))
	snap := wait(t, e, submit(t, e, orchestrator.Task{}))
	expectState(t, snap, orchestrator.StateFailed)
	if ran || snap.Err != "never" {
		t.Fatalf("ran %v err %q", ran, snap.Err)
	}
}

type admitFunc func(orchestrator.Snapshot, []orchestrator.Snapshot) error

func (f admitFunc) Admit(t orchestrator.Snapshot, ahead []orchestrator.Snapshot) error {
	return f(t, ahead)
}
func (admitFunc) Release(string) {}

func TestPauseReleasesForWaitingTask(t *testing.T) {
	l, g := newLocks(), newGated("a")
	e := start(t, g, orchestrator.WithAdmission(l))
	submit(t, e, task("a", "x"))
	<-g.started
	submit(t, e, task("b", "x"))
	if err := e.Pause("a"); err != nil {
		t.Fatal(err)
	}
	expectState(t, wait(t, e, "b"), orchestrator.StateSucceeded)
	expectState(t, mustGet(t, e, "a"), orchestrator.StatePaused)
}

// TestDeadlockIsBroken builds a cycle through blocked tasks: a holds x and
// waits on its child a1, which needs y; c holds y and waits on its child c1,
// which needs x. One child must fail with ErrDeadlock, and then everything
// must finish.
func TestDeadlockIsBroken(t *testing.T) {
	both := make(chan struct{})
	var holding sync.WaitGroup
	holding.Add(2)
	go func() { holding.Wait(); close(both) }()
	h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		child := run.Meta["child"]
		if child == "" {
			return orchestrator.Succeeded(nil), nil
		}
		holding.Done()
		<-both // each parent holds its resource before either child is submitted
		id, err := run.Orchestrator.Submit(task(run.TaskID+"1", child))
		if err != nil {
			return orchestrator.Outcome{}, err
		}
		snap, err := run.Orchestrator.Wait(ctx, id)
		if err != nil {
			return orchestrator.Outcome{}, err
		}
		return orchestrator.Succeeded([]byte(snap.State.String() + ": " + snap.Err)), nil
	})
	l := newLocks()
	e := start(t, h, orchestrator.WithAdmission(l), orchestrator.WithConcurrency(4))
	a, c := task("a", "x"), task("c", "y")
	a.Meta["child"], c.Meta["child"] = "y", "x"
	submit(t, e, a)
	submit(t, e, c)

	deadlocked := 0
	for _, id := range []string{"a", "c", "a1", "c1"} {
		snap := wait(t, e, id)
		if strings.Contains(snap.Err, orchestrator.ErrDeadlock.Error()) {
			deadlocked++
		}
	}
	if deadlocked != 1 {
		t.Fatalf("%d tasks failed with a deadlock, want exactly 1", deadlocked)
	}
	shutdown(t, e)
	if !l.balanced() {
		t.Fatal("resources leaked after breaking the deadlock")
	}
}

func TestWaitCycleFailsTheClosingWait(t *testing.T) {
	both := make(chan struct{})
	var started sync.WaitGroup
	started.Add(2)
	go func() { started.Wait(); close(both) }()
	errs := make(chan error, 2)
	h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		started.Done()
		<-both
		_, err := run.Orchestrator.Wait(ctx, run.Meta["peer"])
		errs <- err
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(2))
	submit(t, e, orchestrator.Task{ID: "a", Meta: map[string]string{"peer": "b"}})
	submit(t, e, orchestrator.Task{ID: "b", Meta: map[string]string{"peer": "a"}})
	wait(t, e, "a")
	wait(t, e, "b")
	first, second := <-errs, <-errs
	if !errors.Is(first, orchestrator.ErrDeadlock) || second != nil {
		t.Fatalf("Wait errors %v, %v: want the closing Wait to fail with ErrDeadlock and the other to succeed", first, second)
	}
}

func TestBlockedWaitingTaskHasNoDeadline(t *testing.T) {
	l, g := newLocks(), newGated("a")
	e := start(t, g, orchestrator.WithAdmission(l))
	submit(t, e, task("a", "x"))
	<-g.started
	b := task("b", "x")
	b.Timeout = 30 * time.Millisecond
	submit(t, e, b)
	time.Sleep(80 * time.Millisecond) // longer than b's budget, all spent waiting
	g.open("a")
	expectState(t, wait(t, e, "b"), orchestrator.StateSucceeded)
}
