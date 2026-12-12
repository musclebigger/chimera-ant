package collaboration_test

import (
	"strings"
	"testing"

	"collaboration"
)

// has fails unless guide contains each of want and none of not.
func has(t *testing.T, what, guide string, want, not []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(guide, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, guide)
		}
	}
	for _, n := range not {
		if strings.Contains(guide, n) {
			t.Errorf("%s has %q:\n%s", what, n, guide)
		}
	}
}

func TestMessagesGuide(t *testing.T) {
	team := collaboration.Team{Contacts: contacts("lead>writer reviewer"), Descriptions: map[string]string{"writer": "writes drafts"}}
	has(t, "lead's guide", team.Guide("lead", "lead"),
		[]string{"# Collaboration", `<send to="NAME">`, "<handoff", "- writer: writes drafts\n- reviewer\n",
			"Write the tags exactly as shown", "end your reply with <send>"}, nil)
	has(t, "writer's guide", team.Guide("writer", "lead"),
		[]string{"<done>", "<ask>", "text outside them is not delivered", "delivered whole"}, []string{"<send", "<handoff to"})
	handoffs := collaboration.Team{Style: collaboration.Handoffs, Contacts: contacts("a>b")}
	has(t, "a handoff guide", handoffs.Guide("a", "a"),
		[]string{"<handoff to=", "One agent of the team works at a time"}, []string{`<send to="NAME">`})
}

func TestGroupChatGuide(t *testing.T) {
	team := collaboration.Team{
		Style: collaboration.GroupChat, Contacts: contacts("host>optimist skeptic"),
		Descriptions: map[string]string{"skeptic": "finds the risks"},
	}
	has(t, "the moderator's guide", team.Guide("host", "host"),
		[]string{"you moderate a group chat", `<next to="NAME">`, "- skeptic: finds the risks", "end your reply with <next>"}, nil)
	has(t, "a member's guide", team.Guide("optimist", "host"),
		[]string{`moderated by "host"`, "Reply with plain text"}, []string{"<next", "text outside them"})
}

func TestBusGuide(t *testing.T) {
	team := bus("tasks: lead > a b", "results: a b > lead")
	has(t, "the entry's guide", team.Guide("lead", "lead"),
		[]string{"# Bus", "you are the one to answer the user", "<idle>", "<ask>", "end your reply with <publish>",
			"Topics you may publish to:\n- tasks, read by \"a\", \"b\"", "Topics you are subscribed to:\n- results"}, nil)
	has(t, "a worker's guide", team.Guide("a", "lead"),
		[]string{"- results, read by \"lead\"", "Topics you are subscribed to:\n- tasks", "your note on what you did"},
		[]string{"<idle>", "<ask>", "end your reply with <publish>"})
}
