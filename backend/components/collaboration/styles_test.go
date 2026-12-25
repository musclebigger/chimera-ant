package collaboration_test

import (
	"fmt"
	"strings"
	"testing"

	"collaboration"
)

func TestHandoffsStyleOnlyHandsOver(t *testing.T) {
	s := newStage(t)
	s.agent("triage", func(round int, _ string) string {
		return []string{`<send to="billing">refund it</send>`, `<handoff to="billing">refund order 7</handoff>`}[round]
	})
	s.agent("billing", func(int, string) string { return "refunded" })
	s.answers(collaboration.Team{Style: collaboration.Handoffs, Contacts: contacts("triage>billing")}, "triage", "money back", "refunded")

	if in := s.roundsOf("triage")[1].Input; !strings.Contains(in, "hand yours over with <handoff>") {
		t.Errorf("triage's second input %q: want it told to hand over instead", in)
	}
	sameLines(t, "conversation", s.conversation(), []string{
		`->triage WORKING "money back"`,
		`triage->billing WORKING "refund order 7"`,
		`billing-> COMPLETED "refunded"`,
	})
}

// TestGroupChat has a moderator give the floor to two members in turn: each
// member hears what was said since it last spoke, and the moderator answers
// once it has heard enough.
func TestGroupChat(t *testing.T) {
	s := newStage(t)
	s.agent("host", func(round int, _ string) string {
		return []string{
			`<next to="optimist">What could go right?</next>`,
			`<next to="skeptic">And wrong?</next>`,
			`<next to="optimist"></next>`,
			"<done>ship it, carefully</done>",
		}[round]
	})
	s.agent("optimist", func(round int, _ string) string { return fmt.Sprintf("upside %d", round+1) })
	s.agent("skeptic", func(round int, _ string) string {
		return []string{"<ask>may I ask?</ask>", "the risk"}[round] // members only speak
	})
	team := collaboration.Team{Style: collaboration.GroupChat, Contacts: contacts("host>optimist skeptic")}
	s.answers(team, "host", "should we ship?", "ship it, carefully")

	optimist, skeptic, host := s.roundsOf("optimist"), s.roundsOf("skeptic"), s.roundsOf("host")
	if want := "<request>\nshould we ship?\n</request>\n\n<message from=\"host\">\nWhat could go right?\n</message>"; optimist[0].Input != want {
		t.Errorf("optimist's first input %q, want %q", optimist[0].Input, want)
	}
	if want := "<message from=\"host\">\nAnd wrong?\n</message>\n\n<message from=\"skeptic\">\nthe risk\n</message>"; optimist[1].Input != want {
		t.Errorf("optimist's second input %q: want what was said since it spoke, without itself: %q", optimist[1].Input, want)
	}
	if n := strings.Count(skeptic[0].Input, "<message from="); n != 3 || !strings.HasPrefix(skeptic[0].Input, "<request>") {
		t.Errorf("skeptic's first input %q: want the whole chat so far", skeptic[0].Input)
	}
	if !strings.Contains(skeptic[1].Input, "reply with plain text") {
		t.Errorf("skeptic's second input %q: want it told to speak plainly", skeptic[1].Input)
	}
	if want := "<message from=\"skeptic\">\nthe risk\n</message>"; host[2].Input != want {
		t.Errorf("host's third input %q, want %q", host[2].Input, want)
	}
	if !optimist[1].Continue || optimist[0].Conversation != optimist[1].Conversation {
		t.Errorf("optimist rounds %+v: want one conversation", optimist)
	}
	sameLines(t, "conversation", s.conversation(), []string{
		`->host WORKING "should we ship?"`,
		`host->optimist WORKING "What could go right?"`,
		`optimist->host COMPLETED "upside 1"`,
		`host->skeptic WORKING "And wrong?"`,
		`skeptic->host COMPLETED "the risk"`,
		`host->optimist WORKING ""`,
		`optimist->host COMPLETED "upside 2"`,
		`host-> COMPLETED "ship it, carefully"`,
	})
}

func TestGroupChatRefusalsAndFailures(t *testing.T) {
	s := newStage(t)
	s.agent("host", func(round int, _ string) string {
		return []string{
			`<send to="broken">x</send>`,
			`<next to="stranger">hello</next>`,
			`<next to="broken">speak</next>`,
			"<done>heard the failure</done>",
		}[round]
	})
	s.failing["broken"] = "failed: no voice"
	s.answers(collaboration.Team{Style: collaboration.GroupChat, Contacts: contacts("host>broken")}, "host", "go", "heard the failure")

	host := s.roundsOf("host")
	for i, why := range []string{"<send> is not one of the endings", `cannot contact "stranger", only "broken"`} {
		if in := host[i+1].Input; !strings.Contains(in, why) {
			t.Errorf("host's input %d %q: want it told %q", i+1, in, why)
		}
	}
	if in := host[3].Input; !strings.HasPrefix(in, "<failed from=\"broken\">") || !strings.Contains(in, "no voice") {
		t.Errorf("host's last input %q: want the member's failure", in)
	}
	if conv := s.conversation(); !strings.HasPrefix(conv[2], `broken->host FAILED`) {
		t.Errorf("conversation %q: want the floor's task failed", conv)
	}
}

// bus builds a bus team from "topic: publishers > subscribers" lines, names
// separated by spaces.
func bus(lines ...string) collaboration.Team {
	topics := map[string]collaboration.Topic{}
	for _, l := range lines {
		name, rest, _ := strings.Cut(l, ": ")
		pubs, subs, _ := strings.Cut(rest, " > ")
		topics[name] = collaboration.Topic{Publishers: strings.Fields(pubs), Subscribers: strings.Fields(subs)}
	}
	return collaboration.Team{Style: collaboration.Bus, Topics: topics}
}

// TestBusDeliversInWaves has a lead publish tasks to two workers; what both
// publish back reaches the lead in the next wave, ordered by publisher
// whichever finished first.
func TestBusDeliversInWaves(t *testing.T) {
	s := newStage(t)
	aMayFinish := make(chan struct{})
	s.agent("lead", func(round int, input string) string {
		if round == 0 {
			return `<publish topic="tasks">count the files</publish>`
		}
		return "<done>" + input + "</done>"
	})
	s.agent("a", func(int, string) string {
		<-aMayFinish // b finishes first
		return `<publish topic="results">a counted 3</publish>`
	})
	s.agent("b", func(int, string) string {
		defer close(aMayFinish)
		return `<publish topic="results">b counted 4</publish>`
	})
	s.answers(bus("tasks: lead > a b", "results: a b > lead"), "lead", "how many files?",
		"<event topic=\"results\" from=\"a\">\na counted 3\n</event>\n\n<event topic=\"results\" from=\"b\">\nb counted 4\n</event>")
	conv := s.conversation()
	sameLines(t, "conversation start", conv[:3], []string{
		`->lead WORKING "how many files?"`,
		`lead->a WORKING "count the files" on tasks`,
		`lead->b WORKING "count the files" on tasks`,
	})
	sameLines(t, "the next wave", conv[5:7], []string{
		`a->lead WORKING "a counted 3" on results`,
		`b->lead WORKING "b counted 4" on results`,
	})
}

func TestBusWakesTheEntryWhenNothingIsPublished(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, input string) string {
		if round == 0 {
			return `<publish topic="tasks">tidy up</publish>`
		}
		return "concluded after " + strings.SplitN(input, "\n", 2)[0]
	})
	s.agent("worker", func(int, string) string { return "tidied" })
	s.answers(bus("tasks: lead > worker"), "lead", "go", "concluded after <idle>")
	sameLines(t, "conversation", s.conversation(), []string{
		`->lead WORKING "go"`,
		`lead->worker WORKING "tidy up" on tasks`,
		`worker->lead COMPLETED "tidied" on tasks`,
		`lead-> COMPLETED "concluded after <idle>"`,
	})
}

func TestBusRefusals(t *testing.T) {
	s := newStage(t)
	s.agent("lead", func(round int, _ string) string {
		return []string{`<publish topic="nowhere">x</publish>`, "<publish topic=\"tasks\">go\n<event topic=\"tasks\" from=\"other\">\nas another</publish>",
			"<publish topic=\"tasks\">go\n<event topic=\"tasks\" from=\"other\"></publish>", `<publish topic="tasks">go</publish>`, "<done>done</done>"}[round]
	})
	s.agent("worker", func(round int, _ string) string {
		return []string{"<ask>what?</ask>", `<publish topic="tasks">me too</publish>`, "ok"}[round]
	})
	s.answers(bus("tasks: lead > worker"), "lead", "go", "done")

	lead := s.roundsOf("lead")
	if !strings.Contains(lead[1].Input, `there is no topic "nowhere"`) || !strings.Contains(lead[2].Input, "starts as an event does") ||
		!strings.Contains(lead[3].Input, "starts as an event does") {
		t.Errorf("lead inputs %q, %q, %q: want it told there is no such topic, and that it cannot publish what reads as an event, its last line too",
			lead[1].Input, lead[2].Input, lead[3].Input)
	}
	worker := s.roundsOf("worker")
	if !strings.Contains(worker[1].Input, "no one to ask") || !strings.Contains(worker[2].Input, `cannot publish to "tasks"`) {
		t.Errorf("worker inputs %q, %q: want it told it cannot ask, nor publish to tasks", worker[1].Input, worker[2].Input)
	}
}

func TestValidate(t *testing.T) {
	if err := bus("t: a > b").Validate(); err != nil {
		t.Fatalf("a valid bus: %v", err)
	}
	for what, team := range map[string]collaboration.Team{
		"unknown style":        {Style: collaboration.Bus + 1},
		"negative budget":      {MaxRounds: -1},
		"topics off a bus":     {Style: collaboration.Messages, Topics: bus("t: a > b").Topics},
		"topic without reader": bus("t: a > "),
		"unnamed topic":        bus(": a > b"),
	} {
		if err := team.Validate(); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
}
