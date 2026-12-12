package collaboration

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Guide tells agent name its part in a collaboration of the team started with
// entry: what it gets, how to end its replies, and whom it works with. It is
// meant to be appended to the agent's system prompt in every round.
func (t Team) Guide(name, entry string) string {
	var g strings.Builder
	switch t.Style {
	case GroupChat:
		t.groupChatGuide(&g, name, entry)
	case Bus:
		t.busGuide(&g, name, entry)
	default:
		t.messagesGuide(&g, name, t.Style == Handoffs)
	}
	return g.String()
}

// tagsNote ends a list of endings that use tags.
const tagsNote = "Write the tags exactly as shown. Once you use one of them, text outside them is not delivered; " +
	"a reply that uses none of them is plain text, delivered whole.\n"

func (t Team) messagesGuide(g *strings.Builder, name string, handoffsOnly bool) {
	contacts := t.Contacts[name]
	g.WriteString("# Collaboration\n\n")
	fmt.Fprintf(g, "You are the agent %q, one of a team of agents. Each task you get comes from the user or from another agent, "+
		"and your final reply goes back to whoever gave it to you. A task from another agent comes as "+
		"<message from=\"NAME\">…</message>, or as <handoff from=\"NAME\">…</handoff> when that agent passed on a task it got.\n\n", name)
	g.WriteString("End your final reply in one of these ways:\n" +
		"- Plain text, or <done>…</done>: the task is complete, and the text is your result.\n" +
		"- <ask>…</ask>: you need more from whoever gave you the task; the text is your question, and their answer continues this conversation.\n")
	if len(contacts) == 0 {
		g.WriteString("\n" + tagsNote)
		return
	}
	if !handoffsOnly {
		g.WriteString("- One or more <send to=\"NAME\">…</send>: give tasks to the agents below, or answer their questions. " +
			"Their answers come back together in your next turn, each as <reply from=\"NAME\" status=\"STATUS\">…</reply>, " +
			"where STATUS is completed, input-required (the agent asks you something; answer it with <send>) or failed. " +
			"<send> cannot be combined with the other endings.\n")
	}
	g.WriteString("- <handoff to=\"NAME\">…</handoff>: pass your task on to an agent below, with everything it needs to know; " +
		"its result goes to whoever gave you the task, not to you.\n")
	g.WriteString("\n" + tagsNote)
	if !handoffsOnly {
		g.WriteString("To give an agent work, end your reply with <send>: a plain reply completes your task right away.\n")
	}
	if handoffsOnly {
		g.WriteString("\nOne agent of the team works at a time: when another one should take over, hand the task over.\n")
	}
	g.WriteString("\nAgents you can contact:\n")
	t.describe(g, contacts)
}

func (t Team) groupChatGuide(g *strings.Builder, name, moderator string) {
	g.WriteString("# Group chat\n\n")
	if name != moderator {
		fmt.Fprintf(g, "You are the agent %q in a group chat moderated by %q. When you are given the floor, you get everything "+
			"said since you last spoke: the user's request as <request>…</request>, and what the others said, each as "+
			"<message from=\"NAME\">…</message>. Reply with plain text: what you say to the group.\n", name, moderator)
		return
	}
	fmt.Fprintf(g, "You are the agent %q, and you moderate a group chat. You get the user's request first, then, each time a member "+
		"has spoken, what was said since your last turn, each as <message from=\"NAME\">…</message>; a member that could not "+
		"speak shows up as <failed from=\"NAME\">…</failed>.\n\n", name)
	g.WriteString("End your reply in one of these ways:\n" +
		"- <next to=\"NAME\">…</next>: give the floor to a member below; the text, which may be empty, is what you say to the group, " +
		"for example a question for that member.\n" +
		"- Plain text, or <done>…</done>: the chat has done its work, and the text is your answer to the user.\n" +
		"- <ask>…</ask>: you need more from the user; the text is your question.\n" +
		"\n" + tagsNote +
		"To hear a member, end your reply with <next>: a plain reply answers the user right away.\n" +
		"\nMembers:\n")
	t.describe(g, t.Contacts[name])
}

func (t Team) busGuide(g *strings.Builder, name, entry string) {
	g.WriteString("# Bus\n\n")
	fmt.Fprintf(g, "You are the agent %q on a bus: agents publish to topics, and what is published to a topic goes to the agents "+
		"subscribed to it. ", name)
	if name == entry {
		g.WriteString("You get the user's request first, and you are the one to answer the user. ")
	}
	g.WriteString("What is published to your topics comes to you as <event topic=\"TOPIC\" from=\"NAME\">…</event>, " +
		"everything published since you last ran together.")
	if name == entry {
		g.WriteString(" When nothing more is published, you get <idle>…</idle>: conclude then.")
	}
	g.WriteString("\n\nEnd your reply in one of these ways:\n" +
		"- One or more <publish topic=\"TOPIC\">…</publish>: publish to the topics you may publish to; " +
		"their subscribers get it next. <publish> cannot be combined with the other endings.\n")
	if name == entry {
		g.WriteString("- Plain text, or <done>…</done>: the work is done, and the text is your answer to the user.\n" +
			"- <ask>…</ask>: you need more from the user; the text is your question.\n")
	} else {
		g.WriteString("- Plain text, or <done>…</done>: you have nothing to publish; the text is your note on what you did.\n")
	}
	g.WriteString("\n" + tagsNote)
	if name == entry {
		g.WriteString("To get the other agents working, end your reply with <publish>: a plain reply answers the user right away.\n")
	}
	var publishes, subscribes []string
	for _, topic := range slices.Sorted(maps.Keys(t.Topics)) {
		tp := t.Topics[topic]
		if slices.Contains(tp.Publishers, name) {
			others := slices.DeleteFunc(slices.Clone(tp.Subscribers), func(s string) bool { return s == name })
			publishes = append(publishes, fmt.Sprintf("- %s, read by %s", topic, quoteAll(others)))
		}
		if slices.Contains(tp.Subscribers, name) {
			subscribes = append(subscribes, "- "+topic)
		}
	}
	if len(publishes) > 0 {
		g.WriteString("\nTopics you may publish to:\n" + strings.Join(publishes, "\n") + "\n")
	}
	if len(subscribes) > 0 {
		g.WriteString("\nTopics you are subscribed to:\n" + strings.Join(subscribes, "\n") + "\n")
	}
}

// describe lists agents, each with its description, if it has one.
func (t Team) describe(g *strings.Builder, names []string) {
	for _, name := range names {
		g.WriteString("- " + name)
		if d := t.Descriptions[name]; d != "" {
			g.WriteString(": " + d)
		}
		g.WriteString("\n")
	}
}

// paragraphs joins the non-empty parts with blank lines.
func paragraphs(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

// quoteAll lists names quoted and comma-separated.
func quoteAll(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return strings.Join(quoted, ", ")
}
