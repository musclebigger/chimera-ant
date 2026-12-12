package collaboration

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// messenger directs collaborations in the Messages and Handoffs styles.
//
// An agent works on one task per requester at a time, in a conversation of
// its own with that requester. When it messages agents, the task it works on
// waits until every one of them has answered, then the agent takes a round
// with all the answers. With handoffsOnly, an agent cannot message agents to
// give them tasks, only hand its own task over, so one agent works at a time.
type messenger struct {
	c            *conductor
	handoffsOnly bool
}

func (m *messenger) settle(r roundResult) error {
	c := m.c
	t := c.seats[r.seat].open
	if !r.result.Succeeded {
		return m.reply(t, a2a.TaskStateFailed, failure(r), r.id+"/reply")
	}
	end, err := parseReply(r.result.Output)
	if err == nil {
		err = m.check(t, end)
	}
	if err != nil {
		return c.retry(r.seat, err)
	}
	switch end.kind {
	case endDone:
		return m.reply(t, a2a.TaskStateCompleted, end.text, r.id+"/reply")
	case endAsk:
		return m.reply(t, a2a.TaskStateInputRequired, end.text, r.id+"/reply")
	case endSend:
		for _, msg := range end.messages {
			if err := m.message(t, t.to, msg.to, msg.text); err != nil {
				return err
			}
		}
	case endHandoff:
		return m.handoff(t, end.to, end.text)
	}
	return nil
}

func (m *messenger) idle() error { return nil }

// check reports why the agent working on t cannot end its round as end says,
// in terms it can act on.
func (m *messenger) check(t *task, end ending) error {
	c := m.c
	self := t.to
	if m.handoffsOnly && end.kind == endSend {
		return errors.New("this team does not give each other tasks: hand yours over with <handoff> instead")
	}
	if err := endingsAllowed(end, endDone, endAsk, endSend, endHandoff); err != nil {
		return err
	}
	switch end.kind {
	case endSend:
		seen := map[string]bool{}
		for _, msg := range end.messages {
			if err := c.reachable(self, msg.to); err != nil {
				return err
			}
			if seen[msg.to] {
				return fmt.Errorf("%q gets two messages; put everything for it in one <send>", msg.to)
			}
			seen[msg.to] = true
			if open := c.openIn(seat{self, msg.to}); open != nil && open.state == a2a.TaskStateWorking {
				return fmt.Errorf("%q is still working on your last message to it", msg.to)
			}
		}
	case endHandoff:
		if end.to == t.from {
			return fmt.Errorf("%q gave you this task; answer it with <done> or <ask> instead", end.to)
		}
		if err := c.reachable(self, end.to); err != nil {
			return err
		}
		if c.openIn(seat{t.from, end.to}) != nil {
			return fmt.Errorf("%q is already working on a task from whoever gave you yours", end.to)
		}
	}
	return nil
}

// message gives agent to a message from agent from: a new task, or more for
// the task it asked about. parent is the task from is working on.
func (m *messenger) message(parent *task, from, to, text string) error {
	c := m.c
	s := seat{from, to}
	st := c.seat(s)
	t := st.open
	if t == nil {
		t = c.newTask(from, to, s)
		st.open = t
	}
	t.parent, t.state = parent, a2a.TaskStateWorking
	round, err := c.start(s, fmt.Sprintf("<message from=%q>\n%s\n</message>", from, text))
	if err != nil {
		return err
	}
	parent.outstanding++
	return c.emit(t, from, to, text, round)
}

// handoff passes t, worked on by its agent, over to agent to.
func (m *messenger) handoff(t *task, to, text string) error {
	c := m.c
	from := t.to
	c.seats[t.seat].open = nil
	t.to, t.seat = to, seat{t.from, to}
	c.seat(t.seat).open = t
	round, err := c.start(t.seat, fmt.Sprintf("<handoff from=%q>\n%s\n</handoff>", from, text))
	if err != nil {
		return err
	}
	return c.emit(t, from, to, text, round)
}

// reply answers t, giving it its new state. The requester's task gets the
// answer; once every task it messaged has answered, its agent takes a round
// with all the answers.
func (m *messenger) reply(t *task, state a2a.TaskState, text, messageID string) error {
	c := m.c
	if state.Terminal() {
		c.seats[t.seat].open = nil
	}
	if err := c.finish(t, state, text, messageID); err != nil {
		return err
	}
	p := t.parent
	if p == nil {
		return nil // the user's task: the collaboration's answer
	}
	p.replies = append(p.replies, reply{from: t.to, state: state, text: text})
	if p.outstanding--; p.outstanding > 0 {
		return nil
	}
	// Answers arrive in whatever order the rounds end; a re-run must see them
	// in the same order.
	slices.SortFunc(p.replies, func(a, b reply) int { return strings.Compare(a.from, b.from) })
	var input strings.Builder
	for i, r := range p.replies {
		if i > 0 {
			input.WriteString("\n\n")
		}
		fmt.Fprintf(&input, "<reply from=%q status=%q>\n%s\n</reply>", r.from, statusNames[r.state], r.text)
	}
	p.replies = nil
	_, err := c.start(p.seat, input.String())
	return err
}

var statusNames = map[a2a.TaskState]string{
	a2a.TaskStateCompleted:     "completed",
	a2a.TaskStateInputRequired: "input-required",
	a2a.TaskStateFailed:        "failed",
}
