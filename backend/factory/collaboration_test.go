package factory_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"

	"collaboration"
	"factory"
	"harness"
	"orchestrator"
	"permission"
)

// turn is one round an agent took, as its harness saw it.
type turn struct {
	agent  string
	input  string
	conv   harness.Conversation
	home   string
	prompt string
}

// team runs scripted agents and records every round they take.
type team struct {
	mu    sync.Mutex
	turns []turn
}

// agent registers a scripted agent as name: reply gives its reply to each
// input, in order of its rounds (counting from 0).
func (tm *team) agent(t *testing.T, reg *harness.Registry, name string, reply func(round int, input string) string) {
	t.Helper()
	register(t, reg, name, fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		tm.mu.Lock()
		round := 0
		for _, tn := range tm.turns {
			if tn.agent == name {
				round++
			}
		}
		tm.turns = append(tm.turns, turn{
			agent: name, input: string(req.Input), conv: req.Conversation,
			home: req.Env.(*fakeEnv).setup.Home, prompt: req.SystemPrompt,
		})
		tm.mu.Unlock()
		return harness.Response{Output: []byte(reply(round, string(req.Input)))}, nil
	}))
}

// of returns the rounds name took.
func (tm *team) of(name string) []turn {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	var out []turn
	for _, tn := range tm.turns {
		if tn.agent == name {
			out = append(out, tn)
		}
	}
	return out
}

// a2aEvent is an EventA2A, the parts the tests look at.
type a2aEvent struct {
	task, state, from, to, text string
}

func (e a2aEvent) String() string {
	return fmt.Sprintf("%s->%s %s %q", e.from, e.to, e.state, e.text)
}

// recorder collects a collaboration's EventA2A events, and signals paused
// whenever a task pauses.
type recorder struct {
	t      *testing.T
	paused chan struct{}
	mu     sync.Mutex
	events []a2aEvent
}

func (r *recorder) sink(ev orchestrator.Event) {
	if ev.Kind == "state."+orchestrator.StatePaused.String() {
		r.paused <- struct{}{}
	}
	if ev.Kind != collaboration.EventA2A {
		return
	}
	var up a2a.TaskStatusUpdateEvent
	if err := json.Unmarshal(ev.Data, &up); err != nil {
		r.t.Errorf("event data %s: %v", ev.Data, err)
		return
	}
	var text strings.Builder
	for _, p := range up.Status.Message.Parts {
		text.WriteString(p.Text())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, a2aEvent{
		task:  string(up.TaskID),
		state: strings.TrimPrefix(string(up.Status.State), "TASK_STATE_"),
		from:  up.Metadata["from"].(string),
		to:    up.Metadata["to"].(string),
		text:  text.String(),
	})
}

// conversation returns the events as "from->to STATE text" lines.
func (r *recorder) conversation() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.events))
	for i, e := range r.events {
		out[i] = e.String()
	}
	return out
}

// start assembles a on the fake workspace, recording the A2A events.
func start(t *testing.T, a factory.Assembly, opts ...orchestrator.Option) (*orchestrator.Engine, *recorder) {
	t.Helper()
	rec := &recorder{t: t, paused: make(chan struct{}, 1)}
	a.Workspace = fakeWorkspace{}
	return assemble(t, a, append(opts, orchestrator.WithEventSink(rec.sink))...), rec
}

// collaborate runs a collaboration starting at entry to its end, then stops
// the engine so that every event has been recorded.
func collaborate(t *testing.T, e *orchestrator.Engine, entry, input string) orchestrator.Snapshot {
	t.Helper()
	id, err := e.Submit(factory.Collaborate(orchestrator.Task{ID: "c", Input: []byte(input)}, entry))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	snap, err := e.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	return snap
}

func succeeded(t *testing.T, snap orchestrator.Snapshot, want string) {
	t.Helper()
	if snap.State != orchestrator.StateSucceeded || string(snap.Output) != want {
		t.Fatalf("collaboration: state %s, output %q, error %q; want it to succeed with %q", snap.State, snap.Output, snap.Err, want)
	}
}

func sameLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s:\n  got  %q\n  want %q", what, got, want)
	}
}

func TestAgentAloneAnswersTheUser(t *testing.T) {
	var tm team
	reg := harness.NewRegistry()
	tm.agent(t, reg, "solo", func(int, string) string { return "  the answer \n" })
	e, rec := start(t, factory.Assembly{Harnesses: reg})
	succeeded(t, collaborate(t, e, "solo", "the question"), "the answer")

	turns := tm.of("solo")
	if len(turns) != 1 || turns[0].input != "the question" || turns[0].conv != harness.Keep || turns[0].home == "" {
		t.Fatalf("rounds %+v: want one, on the user's input as it is, keeping its conversation", turns)
	}
	if !strings.Contains(turns[0].prompt, "# Collaboration") || strings.Contains(turns[0].prompt, "<send") {
		t.Errorf("system prompt %q: want the guide, without the endings that need contacts", turns[0].prompt)
	}
	sameLines(t, "conversation", rec.conversation(), []string{
		`->solo WORKING "the question"`,
		`solo-> COMPLETED "the answer"`,
	})
}

func TestRoundsGetTheirInstancePromptThenTheGuides(t *testing.T) {
	var tm team
	reg := harness.NewRegistry()
	tm.agent(t, reg, "solo", func(int, string) string { return "ok" })
	e, _ := start(t, factory.Assembly{
		Harnesses:  reg,
		Prompts:    library(t, map[string]string{"role.md": "You review code."}),
		Bind:       map[string][]string{"solo": {"role"}},
		Warehouses: map[string]string{"solo": "notes"},
	})
	succeeded(t, collaborate(t, e, "solo", "go"), "ok")
	p := tm.of("solo")[0].prompt
	role, wh, collab := strings.Index(p, "You review code."), strings.Index(p, "# Warehouses"), strings.Index(p, "# Collaboration")
	if role != 0 || wh < role || collab < wh {
		t.Fatalf("system prompt %q: want the bound prompt, the warehouse guide, then the collaboration guide", p)
	}
}

// TestRoundsAreTasksOfTheirAgents has a lead message a worker twice: every
// round is a child task of the collaboration on its agent's harness, each
// agent's conversation kept in a home of its own and continued after its
// first round.
func TestRoundsAreTasksOfTheirAgents(t *testing.T) {
	var tm team
	reg := harness.NewRegistry()
	tm.agent(t, reg, "lead", func(round int, _ string) string {
		return []string{`<send to="worker">draft</send>`, `<send to="worker">again</send>`, "done"}[round]
	})
	tm.agent(t, reg, "worker", func(round int, _ string) string { return fmt.Sprintf("draft %d", round+1) })
	e, rec := start(t, factory.Assembly{
		Harnesses: reg,
		Policies:  map[string]permission.Policy{"lead": {Contacts: []string{"worker"}}},
	})
	succeeded(t, collaborate(t, e, "lead", "write"), "done")

	for _, s := range e.List() {
		if s.ID != "c" && (s.Parent != "c" || s.State != orchestrator.StateSucceeded) {
			t.Errorf("round %s: parent %q, state %s; want a finished child of the collaboration", s.ID, s.Parent, s.State)
		}
	}
	lead, worker := tm.of("lead"), tm.of("worker")
	if worker[0].conv != harness.Keep || worker[1].conv != harness.Continue || worker[0].home != worker[1].home ||
		worker[0].home == lead[0].home || lead[0].home == "" {
		t.Errorf("worker rounds %+v: want its own home, kept, then continued", worker)
	}
	if len(rec.conversation()) != 6 {
		t.Errorf("conversation %q: want every message reported to the engine", rec.conversation())
	}
}

func TestFailedCollaborationIsNotRetried(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "solo", fn(func(context.Context, harness.Request) (harness.Response, error) {
		return harness.Response{}, fmt.Errorf("no model: %w", harness.ErrPermanent)
	}))
	e, _ := start(t, factory.Assembly{Harnesses: reg}, orchestrator.WithMaxAttempts(3))
	snap := collaborate(t, e, "solo", "go")
	if snap.State != orchestrator.StateFailed || !strings.Contains(snap.Err, "no model") || snap.Attempt != 1 {
		t.Fatalf("state %s after %d attempts: %q; want it to fail once, saying why", snap.State, snap.Attempt, snap.Err)
	}
}

func TestMalformedTeamFailsNew(t *testing.T) {
	_, err := factory.New(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Topics:    map[string]collaboration.Topic{"t": {Publishers: []string{"a"}, Subscribers: []string{"b"}}},
	})
	if err == nil {
		t.Fatal("topics outside a bus were accepted")
	}
}

func TestUnknownEntryFails(t *testing.T) {
	e, _ := start(t, factory.Assembly{Harnesses: harness.NewRegistry()})
	snap := collaborate(t, e, "ghost", "go")
	if snap.State != orchestrator.StateFailed || !strings.Contains(snap.Err, harness.ErrNotFound.Error()) {
		t.Fatalf("state %s: %q", snap.State, snap.Err)
	}
}

// blocking is a worker that signals when its round starts and finishes only
// when released or cancelled; runs counts its rounds.
type blocking struct {
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	runs    int
	stopped error // why its last round stopped early
}

func newBlocking() *blocking {
	return &blocking{started: make(chan struct{}, 10), release: make(chan struct{})}
}

func (b *blocking) Run(ctx context.Context, _ harness.Request) (harness.Response, error) {
	b.mu.Lock()
	b.runs++
	b.mu.Unlock()
	b.started <- struct{}{}
	select {
	case <-b.release:
		return harness.Response{Output: []byte("worked")}, nil
	case <-ctx.Done():
		b.mu.Lock()
		b.stopped = context.Cause(ctx)
		b.mu.Unlock()
		return harness.Response{}, ctx.Err()
	}
}

func (b *blocking) count() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.runs, b.stopped
}

func waitFor(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	select {
	case <-ch:
	case <-ctx.Done():
		t.Fatal("timed out")
	}
}

func leadAndWorker(t *testing.T, worker harness.Harness) *harness.Registry {
	t.Helper()
	var tm team
	reg := harness.NewRegistry()
	tm.agent(t, reg, "lead", func(round int, input string) string {
		if round == 0 {
			return `<send to="worker">work</send>`
		}
		return "lead got " + input
	})
	register(t, reg, "worker", worker)
	return reg
}

func TestCancellingStopsTheRoundsInFlight(t *testing.T) {
	worker := newBlocking()
	e, _ := start(t, factory.Assembly{
		Harnesses: leadAndWorker(t, worker),
		Policies:  map[string]permission.Policy{"lead": {Contacts: []string{"worker"}}},
	})
	id, err := e.Submit(factory.Collaborate(orchestrator.Task{ID: "c"}, "lead"))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, worker.started)
	if err := e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if snap, err := e.Wait(ctx, id); err != nil || snap.State != orchestrator.StateCancelled {
		t.Fatalf("collaboration: %v, state %s", err, snap.State)
	}
	for _, s := range e.List() {
		if s.ID == id {
			continue
		}
		if s, err := e.Wait(ctx, s.ID); err != nil || s.State != orchestrator.StateCancelled && s.State != orchestrator.StateSucceeded {
			t.Errorf("round %s: %v, state %s; want it to end, cancelled unless it was done", s.ID, err, s.State)
		}
	}
	if _, why := worker.count(); !errors.Is(why, orchestrator.CauseCancelled) {
		t.Errorf("the worker's round stopped because of %v, want it cancelled", why)
	}
}

// TestPausedCollaborationPicksUpItsRounds pauses a collaboration while a
// round runs: the round goes on, and on resuming the collaboration picks it up
// instead of running it again.
func TestPausedCollaborationPicksUpItsRounds(t *testing.T) {
	worker := newBlocking()
	e, rec := start(t, factory.Assembly{
		Harnesses: leadAndWorker(t, worker),
		Policies:  map[string]permission.Policy{"lead": {Contacts: []string{"worker"}}},
	}, orchestrator.WithConcurrency(2))
	id, err := e.Submit(factory.Collaborate(orchestrator.Task{ID: "c"}, "lead"))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, worker.started)
	if err := e.Pause(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, rec.paused)
	close(worker.release)
	if err := e.Resume(id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	snap, err := e.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	succeeded(t, snap, "lead got <reply from=\"worker\" status=\"completed\">\nworked\n</reply>")
	if runs, _ := worker.count(); runs != 1 {
		t.Fatalf("the worker ran %d times, want once", runs)
	}
	if err := e.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	// The re-run reports the messages again, with the same IDs.
	if conv := rec.conversation(); conv[len(conv)-1] != `lead-> COMPLETED "lead got <reply from=\"worker\" status=\"completed\">\nworked\n</reply>"` {
		t.Fatalf("conversation %q", conv)
	}
}
