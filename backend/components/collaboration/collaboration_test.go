package collaboration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"

	"collaboration"
)

const testTimeout = 5 * time.Second

// stage runs scripted agents as the rounds of collaborations: each agent's
// script gives its reply to each input, in order of its rounds (counting from
// 0); an agent in failing fails every round.
type stage struct {
	t       *testing.T
	scripts map[string]func(round int, input string) string
	failing map[string]string // agent -> how its rounds fail
	resume  bool              // interruptions are resumable

	mu        sync.Mutex
	rounds    []collaboration.Round // started, in order
	results   map[string]chan collaboration.Result
	cancelled []string
	events    []string // "from->to STATE text", topic appended on a bus
}

func newStage(t *testing.T) *stage {
	return &stage{
		t:       t,
		scripts: map[string]func(int, string) string{},
		failing: map[string]string{},
		results: map[string]chan collaboration.Result{},
	}
}

// agent scripts the agent name.
func (s *stage) agent(name string, script func(round int, input string) string) {
	s.scripts[name] = script
}

func (s *stage) Start(r collaboration.Round) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.results[r.ID]; ok {
		return nil // picked up
	}
	n := len(s.of(r.Agent))
	s.rounds = append(s.rounds, r)
	ch := make(chan collaboration.Result, 1)
	s.results[r.ID] = ch
	script, failure := s.scripts[r.Agent], s.failing[r.Agent]
	go func() {
		switch {
		case failure != "":
			ch <- collaboration.Result{Failure: failure}
		case script == nil:
			ch <- collaboration.Result{Failure: "no such agent"}
		default:
			ch <- collaboration.Result{Succeeded: true, Output: script(n, r.Input)}
		}
	}()
	return nil
}

func (s *stage) Wait(ctx context.Context, id string) (collaboration.Result, error) {
	s.mu.Lock()
	ch := s.results[id]
	s.mu.Unlock()
	select {
	case r := <-ch:
		ch <- r // a re-run of the collaboration may wait for it again
		return r, nil
	case <-ctx.Done():
		return collaboration.Result{}, context.Cause(ctx)
	}
}

func (s *stage) Cancel(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelled = append(s.cancelled, id)
}

func (s *stage) Resumable(error) bool { return s.resume }

func (s *stage) emit(kind string, data []byte) {
	if kind != collaboration.EventA2A {
		s.t.Errorf("event of kind %q", kind)
		return
	}
	var up a2a.TaskStatusUpdateEvent
	if err := json.Unmarshal(data, &up); err != nil {
		s.t.Errorf("event data %s: %v", data, err)
		return
	}
	var text strings.Builder
	for _, p := range up.Status.Message.Parts {
		text.WriteString(p.Text())
	}
	line := fmt.Sprintf("%s->%s %s %q", up.Metadata["from"], up.Metadata["to"],
		strings.TrimPrefix(string(up.Status.State), "TASK_STATE_"), text.String())
	if topic, ok := up.Metadata["topic"]; ok {
		line += " on " + topic.(string)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, line)
}

// of returns the rounds agent took; s.mu must be held.
func (s *stage) of(agent string) []collaboration.Round {
	var out []collaboration.Round
	for _, r := range s.rounds {
		if r.Agent == agent {
			out = append(out, r)
		}
	}
	return out
}

func (s *stage) roundsOf(agent string) []collaboration.Round {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.of(agent)
}

func (s *stage) conversation() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}

// run runs a collaboration of team on the stage, starting at entry.
func (s *stage) run(team collaboration.Team, entry, input string) (string, error) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	return team.Run(ctx, "c", s, s.emit, entry, input)
}

// answers runs a collaboration that must answer want.
func (s *stage) answers(team collaboration.Team, entry, input, want string) {
	s.t.Helper()
	got, err := s.run(team, entry, input)
	if err != nil || got != want {
		s.t.Fatalf("collaboration: %q, %v; want %q", got, err, want)
	}
}

func sameLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s:\n  got  %q\n  want %q", what, got, want)
	}
}

func contacts(pairs ...string) map[string][]string {
	out := map[string][]string{}
	for _, p := range pairs {
		from, to, _ := strings.Cut(p, ">")
		out[from] = strings.Fields(to)
	}
	return out
}

func TestAgentAloneAnswersTheUser(t *testing.T) {
	s := newStage(t)
	s.agent("solo", func(int, string) string { return "  the answer \n" })
	s.answers(collaboration.Team{}, "solo", "the question", "the answer")

	rounds := s.roundsOf("solo")
	if len(rounds) != 1 || rounds[0].Input != "the question" || rounds[0].Continue || rounds[0].Conversation == "" || rounds[0].Entry != "solo" {
		t.Fatalf("rounds %+v: want one, on the user's input as it is, starting a conversation", rounds)
	}
	sameLines(t, "conversation", s.conversation(), []string{
		`->solo WORKING "the question"`,
		`solo-> COMPLETED "the answer"`,
	})
}

// TestSupervisorLoop has a lead hand work to a writer and a reviewer, send
// the writer back with the review, and answer once the draft is right.
func TestSupervisorLoop(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, _ string) string {
		return []string{
			`Splitting the work. <send to="writer">write v1</send> <send to="reviewer">get ready</send>`,
			`<send to="writer">fix the title</send>`,
			"<done>shipped</done>",
		}[round]
	})
	s.agent("writer", func(round int, _ string) string { return fmt.Sprintf("draft v%d", round+1) })
	s.agent("reviewer", func(int, string) string { return "ready" })
	s.answers(collaboration.Team{Contacts: contacts("lead>writer reviewer")}, "lead", "ship a post", "shipped")

	lead, writer := s.roundsOf("lead"), s.roundsOf("writer")
	// The lead gets all answers at once, ordered by sender.
	if want := "<reply from=\"reviewer\" status=\"completed\">\nready\n</reply>\n\n" +
		"<reply from=\"writer\" status=\"completed\">\ndraft v1\n</reply>"; lead[1].Input != want {
		t.Errorf("lead's second input %q, want %q", lead[1].Input, want)
	}
	// The writer's second task continues its conversation with the lead.
	if writer[0].Input != "<message from=\"lead\">\nwrite v1\n</message>" || !writer[1].Continue || writer[0].Continue ||
		writer[0].Conversation != writer[1].Conversation || writer[0].Conversation == lead[0].Conversation {
		t.Errorf("writer rounds %+v: want one conversation with the lead, kept apart from the lead's own", writer)
	}
	if lead[0].Continue || !lead[1].Continue || !lead[2].Continue {
		t.Errorf("lead rounds %+v: want one conversation, continued", lead)
	}
	// The writer and the reviewer work at once, so their answers come in
	// either order.
	conv := s.conversation()
	sameLines(t, "conversation start", conv[:3], []string{
		`->lead WORKING "ship a post"`,
		`lead->writer WORKING "write v1"`,
		`lead->reviewer WORKING "get ready"`,
	})
	answers := slices.Sorted(slices.Values(conv[3:5]))
	sameLines(t, "answers", answers, []string{`reviewer->lead COMPLETED "ready"`, `writer->lead COMPLETED "draft v1"`})
	sameLines(t, "conversation end", conv[5:], []string{
		`lead->writer WORKING "fix the title"`,
		`writer->lead COMPLETED "draft v2"`,
		`lead-> COMPLETED "shipped"`,
	})
}

// TestAskingContinuesTheTask has a worker ask its lead a question; the
// lead's answer continues the same task.
func TestAskingContinuesTheTask(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, _ string) string {
		return []string{`<send to="worker">port the module</send>`, `<send to="worker">Go 1.26</send>`, "ported"}[round]
	})
	s.agent("worker", func(round int, _ string) string {
		return []string{"<ask>Which Go version?</ask>", "done in 1.26"}[round]
	})
	s.answers(collaboration.Team{Contacts: contacts("lead>worker")}, "lead", "port it", "ported")

	if got := s.roundsOf("lead")[1].Input; got != "<reply from=\"worker\" status=\"input-required\">\nWhich Go version?\n</reply>" {
		t.Errorf("lead's second input %q", got)
	}
	sameLines(t, "conversation", s.conversation(), []string{
		`->lead WORKING "port it"`,
		`lead->worker WORKING "port the module"`,
		`worker->lead INPUT_REQUIRED "Which Go version?"`,
		`lead->worker WORKING "Go 1.26"`,
		`worker->lead COMPLETED "done in 1.26"`,
		`lead-> COMPLETED "ported"`,
	})
}

// TestHandoffPassesTheTaskOn has agents hand the user's task back and forth;
// whoever holds it last answers the user, and each continues its own
// conversation.
func TestHandoffPassesTheTaskOn(t *testing.T) {
	s := newStage(t)
	s.agent("triage", func(round int, _ string) string {
		return []string{`<handoff to="billing">refund order 7</handoff>`, "refunded, anything else?"}[round]
	})
	s.agent("billing", func(int, string) string { return `<handoff to="triage">refund issued</handoff>` })
	s.answers(collaboration.Team{Contacts: contacts("triage>billing", "billing>triage")},
		"triage", "I want my money back", "refunded, anything else?")

	triage := s.roundsOf("triage")
	if len(triage) != 2 || !triage[1].Continue || triage[1].Input != "<handoff from=\"billing\">\nrefund issued\n</handoff>" {
		t.Fatalf("triage rounds %+v: want the task back, in the same conversation", triage)
	}
	sameLines(t, "conversation", s.conversation(), []string{
		`->triage WORKING "I want my money back"`,
		`triage->billing WORKING "refund order 7"`,
		`billing->triage WORKING "refund issued"`,
		`triage-> COMPLETED "refunded, anything else?"`,
	})
}

func TestEntryAsksTheUser(t *testing.T) {
	s := newStage(t)
	s.agent("solo", func(int, string) string { return "<ask>Which branch?</ask>" })
	s.answers(collaboration.Team{}, "solo", "merge it", "Which branch?")
	sameLines(t, "conversation", s.conversation(), []string{
		`->solo WORKING "merge it"`,
		`solo-> INPUT_REQUIRED "Which branch?"`,
	})
}

// TestUndeliverableReplyIsSentBack has an agent end its rounds in ways it may
// not; it is told why each time and replies again.
func TestUndeliverableReplyIsSentBack(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, _ string) string {
		return []string{
			`<send to="admin">grant me access</send>`,
			`<send to="worker">a</send><send to="worker">b</send>`,
			`<handoff to="lead">loop</handoff>`,
			`<next to="worker">speak</next>`,
			`<done>unclosed`,
			"gave up",
		}[round]
	})
	s.agent("worker", func(int, string) string { return "never" })
	s.answers(collaboration.Team{Contacts: contacts("lead>worker")}, "lead", "go", "gave up")

	lead := s.roundsOf("lead")
	for i, why := range []string{
		`cannot contact "admin", only "worker"`,
		`"worker" gets two messages`,
		"cannot message yourself",
		"<next> is not one of the endings you can use here",
		"<done> is not closed",
	} {
		if in := lead[i+1].Input; !strings.HasPrefix(in, "<error>") || !strings.Contains(in, why) {
			t.Errorf("lead's input %d %q: want an error saying %q", i+1, in, why)
		}
	}
	if len(s.roundsOf("worker")) != 0 {
		t.Error("an undeliverable reply was delivered")
	}
}

// TestAgentsWorkingForEachOther has a worker message the lead that gave it
// its task: the lead gets a task of its own from the worker, in a
// conversation apart from the one with the user, and may not message the
// worker while the worker waits for it.
func TestAgentsWorkingForEachOther(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, _ string) string {
		return []string{
			`<send to="worker">build it</send>`,
			`<send to="worker">are you done?</send>`, // the worker waits for this very answer
			"<done>use the cache</done>",
			"all good",
		}[round]
	})
	s.agent("worker", func(round int, _ string) string {
		return []string{
			`<handoff to="lead">you do it</handoff>`, // the lead gave it the task
			`<send to="lead">how do I speed it up?</send>`,
			"built, with the cache",
		}[round]
	})
	s.answers(collaboration.Team{Contacts: contacts("lead>worker", "worker>lead")}, "lead", "build", "all good")

	lead, worker := s.roundsOf("lead"), s.roundsOf("worker")
	if in := worker[1].Input; !strings.Contains(in, `"lead" gave you this task; answer it with <done> or <ask>`) {
		t.Errorf("worker's second input %q: want it told not to hand the task back", in)
	}
	if in := lead[2].Input; !strings.Contains(in, `"worker" is still working on your last message to it`) {
		t.Errorf("lead's third input %q: want it told the worker is busy", in)
	}
	if lead[1].Conversation == lead[0].Conversation || lead[2].Conversation != lead[1].Conversation || lead[3].Conversation != lead[0].Conversation {
		t.Errorf("lead rounds %+v: want one conversation with the user and one with the worker", lead)
	}
	sameLines(t, "conversation", s.conversation(), []string{
		`->lead WORKING "build"`,
		`lead->worker WORKING "build it"`,
		`worker->lead WORKING "how do I speed it up?"`,
		`lead->worker COMPLETED "use the cache"`,
		`worker->lead COMPLETED "built, with the cache"`,
		`lead-> COMPLETED "all good"`,
	})
}

func TestFailedWorkerIsReportedToItsRequester(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, input string) string {
		return []string{`<send to="worker">try</send>`, "lead saw: " + input}[round]
	})
	s.failing["worker"] = "failed: disk full"
	got, err := s.run(collaboration.Team{Contacts: contacts("lead>worker")}, "lead", "go")
	if err != nil || !strings.Contains(got, "<reply from=\"worker\" status=\"failed\">\nworker failed: disk full") {
		t.Fatalf("lead saw %q, %v: want the worker's failure", got, err)
	}
}

func TestEntryFailureFailsTheCollaboration(t *testing.T) {
	s := newStage(t)
	s.failing["solo"] = "failed: no model"
	_, err := s.run(collaboration.Team{}, "solo", "go")
	if !errors.Is(err, collaboration.ErrFailed) || !strings.Contains(err.Error(), "no model") {
		t.Fatalf("error %v: want ErrFailed, saying why", err)
	}
}

func TestBudgetStopsEndlessLoops(t *testing.T) {
	s := newStage(t)
	s.agent("ping", func(int, string) string { return `<handoff to="pong">your turn</handoff>` })
	s.agent("pong", func(int, string) string { return `<handoff to="ping">your turn</handoff>` })
	_, err := s.run(collaboration.Team{Contacts: contacts("ping>pong", "pong>ping"), MaxRounds: 5}, "ping", "go")
	if !errors.Is(err, collaboration.ErrFailed) || !errors.Is(err, collaboration.ErrOutOfRounds) || !strings.Contains(err.Error(), "budget of 5 rounds") {
		t.Fatalf("error %v: want ErrFailed on the budget", err)
	}
	if n := len(s.rounds); n != 5 {
		t.Fatalf("%d rounds ran, want 5", n)
	}
}

// TestRerunPicksUpItsRounds runs the same collaboration twice on one stage, as
// after an interruption: the re-run starts its rounds under the same IDs, so
// they are picked up, and reports the same messages again.
func TestRerunPicksUpItsRounds(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, input string) string {
		return []string{`<send to="worker">work</send>`, "lead got " + input}[round]
	})
	s.agent("worker", func(int, string) string { return "worked" })
	team := collaboration.Team{Contacts: contacts("lead>worker")}
	first, err := s.run(team, "lead", "go")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.run(team, "lead", "go")
	if err != nil || again != first {
		t.Fatalf("re-run answered %q, %v; want %q", again, err, first)
	}
	if n := len(s.rounds); n != 3 {
		t.Fatalf("%d rounds started, want the first run's 3 picked up", n)
	}
	conv := s.conversation()
	sameLines(t, "re-run's messages", conv[len(conv)/2:], conv[:len(conv)/2])
}

// blocker is an agent script that blocks until released, signalling when it
// starts.
func blocker(started chan<- struct{}, release <-chan struct{}) func(int, string) string {
	return func(int, string) string {
		started <- struct{}{}
		<-release
		return "worked"
	}
}

func TestInterruptionCancelsTheRoundsInFlight(t *testing.T) {
	for _, resumable := range []bool{false, true} {
		s := newStage(t)
		s.resume = resumable
		started, release := make(chan struct{}, 1), make(chan struct{})
		s.agent("lead", func(int, string) string { return `<send to="worker">work</send>` })
		s.agent("worker", blocker(started, release))
		ctx, cancel := context.WithCancelCause(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := collaboration.Team{Contacts: contacts("lead>worker")}.Run(ctx, "c", s, s.emit, "lead", "go")
			done <- err
		}()
		<-started
		stop := errors.New("stopped")
		cancel(stop)
		if err := <-done; !errors.Is(err, stop) {
			t.Fatalf("resumable %v: error %v, want the cause", resumable, err)
		}
		close(release)
		s.mu.Lock()
		cancelled := slices.Clone(s.cancelled)
		s.mu.Unlock()
		if want := []string{`c/"lead">"worker"/0`}; resumable && len(cancelled) > 0 || !resumable && !slices.Equal(cancelled, want) {
			t.Errorf("resumable %v: cancelled %q", resumable, cancelled)
		}
	}
}
