package collaboration

import (
	"errors"
	"fmt"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// chair directs a group chat: the agents share one conversation, moderated by
// the entry agent. The moderator gives the floor to one of its contacts at a
// time, saying to the group whatever it wants with it, and answers the user
// once the chat has done its work. A member given the floor hears everything
// said since it last spoke and replies with what it says to the group; the
// moderator then hears it and decides who speaks next.
//
// Giving the floor is an A2A task from the moderator to the member, completed
// by what the member says.
type chair struct {
	c     *conductor
	said  []utterance    // the chat so far, the user's input first
	heard map[string]int // how much of said each agent has heard
	floor *task          // the member that has the floor, if any
}

// utterance is something said in the chat; by is "" for the user.
type utterance struct {
	by, text string
}

// newChair returns the chair of a chat on input, which the moderator gets as
// it is.
func newChair(c *conductor, input string) *chair {
	return &chair{
		c:     c,
		said:  []utterance{{text: input}},
		heard: map[string]int{c.entry: 1},
	}
}

func (ch *chair) settle(r roundResult) error {
	if r.seat.to == ch.c.entry {
		return ch.moderated(r)
	}
	return ch.spoke(r)
}

func (ch *chair) idle() error { return nil }

// moderated acts on a round of the moderator.
func (ch *chair) moderated(r roundResult) error {
	c := ch.c
	if !r.result.Succeeded {
		return c.finish(c.user, a2a.TaskStateFailed, failure(r), r.id+"/reply")
	}
	end, err := parseReply(r.result.Output)
	if err == nil {
		err = endingsAllowed(end, endDone, endAsk, endNext)
	}
	if err == nil && end.kind == endNext {
		err = c.reachable(c.entry, end.to)
	}
	if err != nil {
		return c.retry(r.seat, err)
	}
	switch end.kind {
	case endDone:
		return c.finish(c.user, a2a.TaskStateCompleted, end.text, r.id+"/reply")
	case endAsk:
		return c.finish(c.user, a2a.TaskStateInputRequired, end.text, r.id+"/reply")
	}
	if end.text != "" {
		ch.said = append(ch.said, utterance{by: c.entry, text: end.text})
	}
	s := seat{c.entry, end.to}
	ch.floor = c.newTask(c.entry, end.to, s)
	input := ch.hear(end.to)
	if input == "" {
		input = "Nothing has been said since you last spoke, and you have the floor again."
	}
	round, err := c.start(s, input)
	if err != nil {
		return err
	}
	return c.emit(ch.floor, c.entry, end.to, end.text, round)
}

// spoke acts on a round of the member that has the floor, and gives the turn
// back to the moderator.
func (ch *chair) spoke(r roundResult) error {
	c := ch.c
	member := r.seat.to
	var notice string
	if !r.result.Succeeded {
		notice = fmt.Sprintf("<failed from=%q>\n%s\n</failed>", member, failure(r))
		if err := c.finish(ch.floor, a2a.TaskStateFailed, failure(r), r.id+"/reply"); err != nil {
			return err
		}
	} else {
		end, err := parseReply(r.result.Output)
		if err == nil && end.kind != endDone {
			err = errors.New("in a group chat you speak to the group: reply with plain text")
		}
		if err != nil {
			return c.retry(r.seat, err)
		}
		ch.said = append(ch.said, utterance{by: member, text: end.text})
		if err := c.finish(ch.floor, a2a.TaskStateCompleted, end.text, r.id+"/reply"); err != nil {
			return err
		}
	}
	ch.floor = nil
	_, err := c.start(seat{to: c.entry}, paragraphs(ch.hear(c.entry), notice))
	return err
}

// hear returns what was said since agent last heard the chat, except what it
// said itself, and marks it heard.
func (ch *chair) hear(agent string) string {
	var b strings.Builder
	for _, u := range ch.said[ch.heard[agent]:] {
		if u.by == agent {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if u.by == "" {
			fmt.Fprintf(&b, "<request>\n%s\n</request>", u.text)
		} else {
			fmt.Fprintf(&b, "<message from=%q>\n%s\n</message>", u.by, u.text)
		}
	}
	ch.heard[agent] = len(ch.said)
	return b.String()
}
