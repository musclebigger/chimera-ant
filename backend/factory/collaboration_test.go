package factory_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"collaboration"
	"factory"
	"harness"
	"permission"
)

// seen is what a harness saw of one run.
type seen struct {
	input  string
	conv   harness.Conversation
	home   string
	prompt string
	tools  []harness.Tool
}

// recording registers name as a harness that replies with reply and records
// what it saw of each run.
type recording struct {
	mu   sync.Mutex
	runs map[string][]seen
}

func (rec *recording) agent(t *testing.T, reg *harness.Registry, name string, reply func(round int) string) {
	t.Helper()
	register(t, reg, name, fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if rec.runs == nil {
			rec.runs = map[string][]seen{}
		}
		round := len(rec.runs[name])
		rec.runs[name] = append(rec.runs[name], seen{
			input: string(req.Input), conv: req.Conversation,
			home: req.Env.(*fakeEnv).setup.Home, prompt: req.SystemPrompt, tools: req.Tools,
		})
		return harness.Response{Output: []byte(reply(round))}, nil
	}))
}

func (rec *recording) of(name string) []seen {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.runs[name]
}

func TestRoundKeepsThenContinuesItsConversation(t *testing.T) {
	var rec recording
	reg := harness.NewRegistry()
	rec.agent(t, reg, "solo", func(int) string { return "ok" })
	u := build(t, factory.Assembly{Harnesses: reg})
	round := collaboration.Round{ID: "c.1", Agent: "solo", Input: "hi", Conversation: "c-solo", Entry: "solo"}
	for _, cont := range []bool{false, true} {
		round.Continue = cont
		if out, err := u.RunRound(context.Background(), round, nil); err != nil || string(out) != "ok" {
			t.Fatalf("round: %v, output %q", err, out)
		}
	}
	runs := rec.of("solo")
	for i, want := range []harness.Conversation{harness.Keep, harness.Continue} {
		if s := runs[i]; s.conv != want || s.home != "c-solo" || s.input != "hi" || !strings.Contains(s.prompt, "# Collaboration") {
			t.Fatalf("round %d: %+v: want conversation %v in home c-solo, with the collaboration guide", i, s, want)
		}
	}
}

func TestRoundsGetTheirInstancePromptThenTheGuide(t *testing.T) {
	var rec recording
	reg := harness.NewRegistry()
	rec.agent(t, reg, "solo", func(int) string { return "ok" })
	u := build(t, factory.Assembly{
		Harnesses: reg,
		Prompts:   library(t, map[string]string{"role.md": "You review code."}),
		Bind:      map[string][]string{"solo": {"role"}},
	})
	round := collaboration.Round{ID: "c.1", Agent: "solo", Input: "go", Conversation: "c-solo", Entry: "solo"}
	if _, err := u.RunRound(context.Background(), round, nil); err != nil {
		t.Fatal(err)
	}
	if p := rec.of("solo")[0].prompt; !strings.HasPrefix(p, "You review code.\n\n# Collaboration\n") {
		t.Fatalf("system prompt %q: want the bound prompt, then the collaboration guide", p)
	}
}

// direct runs every round of a collaboration right away on a unit, each in a
// goroutine of its own.
type direct struct {
	u       *factory.Unit
	mu      sync.Mutex
	results map[string]chan collaboration.Result
}

func (d *direct) Start(r collaboration.Round) error {
	ch := make(chan collaboration.Result, 1)
	d.mu.Lock()
	if d.results == nil {
		d.results = map[string]chan collaboration.Result{}
	}
	d.results[r.ID] = ch
	d.mu.Unlock()
	go func() {
		out, err := d.u.RunRound(context.Background(), r, nil)
		if err != nil {
			ch <- collaboration.Result{Failure: err.Error()}
			return
		}
		ch <- collaboration.Result{Succeeded: true, Output: string(out)}
	}()
	return nil
}

func (d *direct) Wait(ctx context.Context, id string) (collaboration.Result, error) {
	d.mu.Lock()
	ch := d.results[id]
	d.mu.Unlock()
	select {
	case r := <-ch:
		return r, nil
	case <-ctx.Done():
		return collaboration.Result{}, context.Cause(ctx)
	}
}

func (*direct) Cancel(string)        {}
func (*direct) Resumable(error) bool { return false }

func (d *direct) started() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.results)
}

func discard(string, []byte) {}

// TestCollaborationRunsThroughTheGivenRounds has a lead message a worker: the
// unit's team decides the rounds, and each runs on its agent, in a home of its
// own, through whatever runs the rounds.
func TestCollaborationRunsThroughTheGivenRounds(t *testing.T) {
	var rec recording
	reg := harness.NewRegistry()
	rec.agent(t, reg, "lead", func(round int) string {
		return []string{`<send to="worker">draft</send>`, "done"}[round]
	})
	rec.agent(t, reg, "worker", func(int) string { return "a draft" })
	u := build(t, factory.Assembly{
		Harnesses: reg,
		Policies:  map[string]permission.Policy{"lead": {Contacts: []string{"worker"}}},
	})
	rounds := &direct{u: u}
	answer, err := u.Collaborate(context.Background(), "c", rounds, discard, "lead", "write")
	if err != nil || answer != "done" {
		t.Fatalf("collaboration: %v, answer %q", err, answer)
	}
	lead, worker := rec.of("lead"), rec.of("worker")
	if rounds.started() != 3 || len(lead) != 2 || len(worker) != 1 {
		t.Fatalf("%d rounds started, lead took %d, worker %d: want 3, 2 and 1", rounds.started(), len(lead), len(worker))
	}
	if lead[0].input != "write" || worker[0].input != "<message from=\"lead\">\ndraft\n</message>" || worker[0].home == lead[0].home {
		t.Fatalf("lead %+v, worker %+v: want each on its input, in a home of its own", lead, worker)
	}
}

func TestUnknownEntryFails(t *testing.T) {
	u := build(t, factory.Assembly{Harnesses: harness.NewRegistry()})
	rounds := &direct{u: u}
	_, err := u.Collaborate(context.Background(), "c", rounds, discard, "ghost", "go")
	if !errors.Is(err, harness.ErrNotFound) || !strings.Contains(err.Error(), `"ghost"`) || rounds.started() != 0 {
		t.Fatalf("err %v after %d rounds: want harness.ErrNotFound naming the entry, before any round", err, rounds.started())
	}
}

func TestMalformedTeamFailsBuild(t *testing.T) {
	_, err := factory.Build(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Topics:    map[string]collaboration.Topic{"t": {Publishers: []string{"a"}, Subscribers: []string{"b"}}},
	})
	if err == nil {
		t.Fatal("topics outside a bus were accepted")
	}
}

// TestRoundsGetTheirInstancesTools: an instance's rounds get the tool servers
// bound to it, and no other instance's.
func TestRoundsGetTheirInstancesTools(t *testing.T) {
	var rec recording
	reg := harness.NewRegistry()
	rec.agent(t, reg, "worker", func(int) string { return "ok" })
	rec.agent(t, reg, "lead", func(int) string { return "ok" })
	query := harness.Tool{Name: "taskenv", Command: "/bin/taskenv", Args: []string{"/data/dabstep"}}
	u := build(t, factory.Assembly{Harnesses: reg, Tools: map[string][]harness.Tool{"worker": {query}}})
	for _, name := range []string{"worker", "lead"} {
		round := collaboration.Round{ID: "c." + name, Agent: name, Input: "go", Conversation: "c-" + name, Entry: name}
		if _, err := u.RunRound(context.Background(), round, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.of("worker")[0].tools; len(got) != 1 || got[0].Name != "taskenv" || got[0].Args[0] != "/data/dabstep" {
		t.Errorf("the worker's round got tools %+v", got)
	}
	if got := rec.of("lead")[0].tools; len(got) != 0 {
		t.Errorf("the lead's round got tools %+v: none are bound to it", got)
	}
}

func TestMalformedToolsFailBuild(t *testing.T) {
	for what, tools := range map[string][]harness.Tool{
		"bad name":   {{Name: "task env", Command: "x"}},
		"same name":  {{Name: "a", Command: "x"}, {Name: "a", Command: "y"}},
		"no command": {{Name: "a"}},
	} {
		_, err := factory.Build(factory.Assembly{Workspace: fakeWorkspace{}, Harnesses: harness.NewRegistry(), Tools: map[string][]harness.Tool{"w": tools}})
		if err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
}
