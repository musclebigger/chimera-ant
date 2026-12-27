package runner_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"

	"collaboration"
	"factory"
	"harness"
	"permission"
	"runner"
	"workspace"
)

const testTimeout = 5 * time.Second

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

// reply is a harness that replies with text, announcing itself first with a
// "hello" event saying its name, so that tests can tell its rounds.
func reply(name, text string) harness.Harness {
	return fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		req.Emit("hello", []byte(name))
		return harness.Response{Output: []byte(text)}, nil
	})
}

// lead is a harness that gives work in its first round, and answers "done"
// in every round after.
func lead(work string) harness.Harness {
	var rounds atomic.Int32
	return fn(func(context.Context, harness.Request) (harness.Response, error) {
		if rounds.Add(1) == 1 {
			return harness.Response{Output: []byte(work)}, nil
		}
		return harness.Response{Output: []byte("done")}, nil
	})
}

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

// leading lets lead contact every one of workers.
func leading(workers ...string) map[string]permission.Policy {
	return map[string]permission.Policy{"lead": {Contacts: workers}}
}

// events records the events of a collaboration.
type events struct {
	mu  sync.Mutex
	all []runner.Event
}

func (e *events) add(ev runner.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, ev)
}

func (e *events) list() []runner.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.all)
}

// rounds returns, by agent, the ID of the round it announced itself in.
func (e *events) rounds() map[string]string {
	out := map[string]string{}
	for _, ev := range e.list() {
		if ev.Kind == "hello" {
			out[string(ev.Data)] = ev.Round
		}
	}
	return out
}

// of returns the kinds of round's events, "" being the collaboration's own.
func (e *events) of(round string) []string {
	var out []string
	for _, ev := range e.list() {
		if ev.Round == round {
			out = append(out, ev.Kind)
		}
	}
	return out
}

// index returns where round's first event of the given kind is, or -1.
func (e *events) index(round, kind string) int {
	return slices.IndexFunc(e.list(), func(ev runner.Event) bool { return ev.Round == round && ev.Kind == kind })
}

// conversation returns the collaboration's A2A events as "from->to STATE
// text" lines.
func (e *events) conversation(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, ev := range e.list() {
		if ev.Kind != collaboration.EventA2A {
			continue
		}
		var up a2a.TaskStatusUpdateEvent
		if err := json.Unmarshal(ev.Data, &up); err != nil {
			t.Fatalf("event data %s: %v", ev.Data, err)
		}
		var text strings.Builder
		for _, p := range up.Status.Message.Parts {
			text.WriteString(p.Text())
		}
		out = append(out, fmt.Sprintf("%s->%s %s %q", up.Metadata["from"], up.Metadata["to"],
			strings.TrimPrefix(string(up.Status.State), "TASK_STATE_"), text.String()))
	}
	return out
}

// collaborationID is the ID collaborate runs its collaboration with.
const collaborationID = "c"

// collaborate runs a collaboration of u starting at entry to its end.
func collaborate(t *testing.T, u *factory.Unit, opts runner.Options, entry, input string) (string, *events, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	var evs events
	answer, err := runner.Collaborate(ctx, u, collaborationID, entry, input, opts, evs.add)
	return answer, &evs, err
}

func waitFor(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(testTimeout):
		t.Fatal("timed out")
	}
}

func TestAgentAloneAnswersTheUser(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "solo", reply("solo", "  the answer \n"))
	answer, evs, err := collaborate(t, build(t, factory.Assembly{Harnesses: reg}), runner.Options{}, "solo", "the question")
	if err != nil || answer != "the answer" {
		t.Fatalf("collaboration: %v, answer %q", err, answer)
	}
	if got, want := evs.conversation(t), []string{`->solo WORKING "the question"`, `solo-> COMPLETED "the answer"`}; !slices.Equal(got, want) {
		t.Errorf("conversation %q, want %q", got, want)
	}
	round := evs.rounds()["solo"]
	if got, want := evs.of(round), []string{"state.running", "hello", "state.succeeded"}; round == "" || !slices.Equal(got, want) {
		t.Errorf("round %q events %v, want %v", round, got, want)
	}
	for _, ev := range evs.list() {
		if ev.Time.IsZero() {
			t.Errorf("event %s has no time", ev.Kind)
		}
		if ev.Collaboration != collaborationID {
			t.Errorf("event %s of round %q names collaboration %q, want %q", ev.Kind, ev.Round, ev.Collaboration, collaborationID)
		}
		if (ev.Round == "") != (ev.Agent == "") || ev.Round == round && ev.Agent != "solo" {
			t.Errorf("event %s of round %q names agent %q: want the round's agent", ev.Kind, ev.Round, ev.Agent)
		}
	}
}

// TestRoundsRunOnTheirAgents has a lead message a worker twice: each round
// runs on its agent, each agent's conversation kept in a home of its own and
// continued after its first round.
func TestRoundsRunOnTheirAgents(t *testing.T) {
	type turn struct {
		conv harness.Conversation
		home string
	}
	var mu sync.Mutex
	turns := map[string][]turn{}
	scripted := func(name string, replies ...string) harness.Harness {
		return fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			n := len(turns[name])
			turns[name] = append(turns[name], turn{req.Conversation, req.Env.(*fakeEnv).setup.Home})
			return harness.Response{Output: []byte(replies[n])}, nil
		})
	}
	reg := harness.NewRegistry()
	register(t, reg, "lead", scripted("lead", `<send to="worker">draft</send>`, `<send to="worker">again</send>`, "done"))
	register(t, reg, "worker", scripted("worker", "draft 1", "draft 2"))
	answer, evs, err := collaborate(t, build(t, factory.Assembly{Harnesses: reg, Policies: leading("worker")}), runner.Options{}, "lead", "write")
	if err != nil || answer != "done" {
		t.Fatalf("collaboration: %v, answer %q", err, answer)
	}
	lead, worker := turns["lead"], turns["worker"]
	if len(lead) != 3 || len(worker) != 2 || worker[0].conv != harness.Keep || worker[1].conv != harness.Continue ||
		worker[0].home != worker[1].home || worker[0].home == lead[0].home || lead[0].home == "" {
		t.Errorf("lead %+v, worker %+v: want each in its own home, kept, then continued", lead, worker)
	}
	if got := len(evs.conversation(t)); got != 6 {
		t.Errorf("%d messages reported, want 6", got)
	}
}

func TestFailedRoundIsNotRetried(t *testing.T) {
	calls := 0
	reg := harness.NewRegistry()
	register(t, reg, "solo", fn(func(context.Context, harness.Request) (harness.Response, error) {
		calls++
		return harness.Response{}, errors.New("flaky")
	}))
	_, evs, err := collaborate(t, build(t, factory.Assembly{Harnesses: reg}), runner.Options{}, "solo", "go")
	if !errors.Is(err, collaboration.ErrFailed) || !strings.Contains(err.Error(), "flaky") || calls != 1 {
		t.Fatalf("err %v after %d calls: want the collaboration to fail once, saying why", err, calls)
	}
	first := slices.IndexFunc(evs.list(), func(ev runner.Event) bool { return ev.Round != "" })
	if first < 0 || !slices.Contains(evs.of(evs.list()[first].Round), "state.failed") {
		t.Errorf("events %v: want the round to end failed", evs.list())
	}
}

func TestUnknownEntryFails(t *testing.T) {
	_, _, err := collaborate(t, build(t, factory.Assembly{Harnesses: harness.NewRegistry()}), runner.Options{}, "ghost", "go")
	if !errors.Is(err, harness.ErrNotFound) {
		t.Fatalf("err %v, want harness.ErrNotFound", err)
	}
}

// blocking is a harness that signals when its round starts, then finishes
// only when released, or stops when its round is cancelled, recording why.
type blocking struct {
	started chan struct{}
	release chan struct{}
	stopped chan error
}

func newBlocking() *blocking {
	return &blocking{started: make(chan struct{}, 10), release: make(chan struct{}), stopped: make(chan error, 10)}
}

func (b *blocking) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	b.started <- struct{}{}
	select {
	case <-b.release:
		return harness.Response{Output: []byte("worked")}, nil
	case <-ctx.Done():
		b.stopped <- context.Cause(ctx)
		return harness.Response{}, ctx.Err()
	}
}

// TestCancellingStopsTheRoundsInFlight cancels a collaboration while one of
// its rounds runs and another waits for write access: both end cancelled, and
// Collaborate returns only once they have.
func TestCancellingStopsTheRoundsInFlight(t *testing.T) {
	worker := newBlocking()
	reg := harness.NewRegistry()
	register(t, reg, "lead", lead(`<send to="worker">work</send><send to="queued">work too</send>`))
	register(t, reg, "worker", worker)
	register(t, reg, "queued", reply("queued", "never"))
	writes := permission.Policy{Files: permission.Grants{{Path: "src", Access: permission.Write}}}
	policies := leading("worker", "queued")
	policies["worker"], policies["queued"] = writes, writes
	u := build(t, factory.Assembly{Harnesses: reg, Policies: policies})

	ctx, cancel := context.WithCancel(context.Background())
	var evs events
	queued := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := runner.Collaborate(ctx, u, "c", "lead", "go", runner.Options{}, func(ev runner.Event) {
			evs.add(ev)
			if ev.Kind == "blocked" {
				close(queued)
			}
		})
		done <- err
	}()
	waitFor(t, worker.started)
	waitFor(t, queued)
	cancel()
	var err error
	select {
	case err = <-done:
	case <-time.After(testTimeout):
		t.Fatal("Collaborate did not return")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	if why := <-worker.stopped; !errors.Is(why, context.Canceled) {
		t.Errorf("the worker stopped because of %v, want it cancelled", why)
	}
	var ended []string
	for _, ev := range evs.list() {
		if strings.HasPrefix(ev.Kind, "state.") && ev.Kind != "state.running" {
			ended = append(ended, ev.Kind)
		}
	}
	// The lead's round succeeded; the worker's and the queued one were cancelled.
	if want := []string{"state.succeeded", "state.cancelled", "state.cancelled"}; !slices.Equal(ended, want) {
		t.Errorf("rounds ended %v, want %v", ended, want)
	}
}

func TestNilUnit(t *testing.T) {
	if _, err := runner.Collaborate(context.Background(), nil, "c", "a", "", runner.Options{}, func(runner.Event) {}); err == nil {
		t.Fatal("nil unit accepted")
	}
}

func TestNegativeConcurrency(t *testing.T) {
	u := build(t, factory.Assembly{Harnesses: harness.NewRegistry()})
	if _, err := runner.Collaborate(context.Background(), u, "c", "a", "", runner.Options{Concurrency: -1}, func(runner.Event) {}); err == nil {
		t.Fatal("negative concurrency accepted")
	}
}
