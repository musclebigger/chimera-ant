package collaboration

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// board directs a bus: agents publish to topics, and what is published to a
// topic wakes the agents subscribed to it, which get it as an event. Each
// agent keeps one conversation. The entry agent starts the work with the
// user's input and is the one to answer the user.
//
// The bus works in waves: the agents woken together run at once, and what
// they publish is delivered when the whole wave is over, ordered by publisher,
// so that what each agent gets never depends on which round ended first and a
// re-run of the collaboration sees the same waves. A wave that publishes
// nothing wakes the entry agent to conclude.
//
// Delivering a publication to a subscriber is an A2A task from the publisher
// to the subscriber, completed by what the subscriber replies.
type board struct {
	c         *conductor
	handling  map[string][]*task // by agent: the deliveries its round in flight handles
	published []publication      // in the current wave, in the order they were settled
}

// publication is something an agent published to a topic.
type publication struct {
	by, topic, text string
}

func (bd *board) settle(r roundResult) error {
	c := bd.c
	agent := r.seat.to
	tasks := bd.handling[agent]
	delete(bd.handling, agent)
	if !r.result.Succeeded {
		return bd.finishAll(agent, tasks, a2a.TaskStateFailed, failure(r), r.id)
	}
	end, err := parseReply(r.result.Output)
	if err == nil {
		err = bd.check(agent, end)
	}
	if err != nil {
		bd.handling[agent] = tasks // the retry handles them
		return c.retry(r.seat, err)
	}
	switch end.kind {
	case endDone:
		return bd.finishAll(agent, tasks, a2a.TaskStateCompleted, end.text, r.id)
	case endAsk:
		return c.finish(c.user, a2a.TaskStateInputRequired, end.text, r.id+"/reply")
	}
	texts := make([]string, len(end.messages))
	for i, msg := range end.messages {
		bd.published = append(bd.published, publication{by: agent, topic: msg.to, text: msg.text})
		texts[i] = msg.text
	}
	return bd.finishTasks(tasks, a2a.TaskStateCompleted, paragraphs(texts...), r.id)
}

// check reports why agent cannot end its round as end says, in terms it can
// act on.
func (bd *board) check(agent string, end ending) error {
	allowed := []endingKind{endDone, endPublish}
	if agent == bd.c.entry {
		allowed = append(allowed, endAsk)
	} else if end.kind == endAsk {
		return errors.New("on a bus there is no one to ask: publish what you need instead")
	}
	if err := endingsAllowed(end, allowed...); err != nil {
		return err
	}
	for _, msg := range end.messages {
		topic, ok := bd.c.team.Topics[msg.to]
		switch {
		case !ok:
			return fmt.Errorf("there is no topic %q", msg.to)
		case !slices.Contains(topic.Publishers, agent):
			return fmt.Errorf("you cannot publish to %q, only to %s", msg.to, quoteAll(bd.publishesTo(agent)))
		case ReadsAsEvent(msg.text):
			return errors.New("what you publish cannot hold a line that starts as an event does (<event topic=… from=…>): " +
				"its subscribers would take it for an event of its own; write it otherwise")
		}
	}
	return nil
}

// publishesTo returns the topics agent may publish to, sorted.
func (bd *board) publishesTo(agent string) []string {
	var out []string
	for name, t := range bd.c.team.Topics {
		if slices.Contains(t.Publishers, agent) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// finishAll answers the deliveries agent handled; done or failed, the entry
// agent's round answers the user too.
func (bd *board) finishAll(agent string, tasks []*task, state a2a.TaskState, text, round string) error {
	if err := bd.finishTasks(tasks, state, text, round); err != nil {
		return err
	}
	if agent != bd.c.entry {
		return nil
	}
	return bd.c.finish(bd.c.user, state, text, round+"/reply")
}

func (bd *board) finishTasks(tasks []*task, state a2a.TaskState, text, round string) error {
	for i, t := range tasks {
		if err := bd.c.finish(t, state, text, fmt.Sprintf("%s/reply%d", round, i)); err != nil {
			return err
		}
	}
	return nil
}

// idle ends a wave: what it published wakes the subscribers, or, if that
// wakes no one, the entry agent is woken to conclude.
func (bd *board) idle() error {
	c := bd.c
	slices.SortStableFunc(bd.published, func(a, b publication) int { return strings.Compare(a.by, b.by) })
	inbox := map[string][]publication{}
	for _, pub := range bd.published {
		for _, sub := range c.team.Topics[pub.topic].Subscribers {
			if sub != pub.by {
				inbox[sub] = append(inbox[sub], pub)
			}
		}
	}
	bd.published = nil
	if len(inbox) == 0 {
		_, err := c.start(seat{to: c.entry}, "<idle>\nNothing was published to anyone in the last wave: the "+
			"other agents have nothing more to do. Answer the user now, or publish to keep the work going.\n</idle>")
		return err
	}
	for _, sub := range slices.Sorted(maps.Keys(inbox)) {
		events := make([]string, len(inbox[sub]))
		for i, pub := range inbox[sub] {
			events[i] = Event{Topic: pub.topic, From: pub.by, Text: pub.text}.String()
		}
		round, err := c.start(seat{to: sub}, paragraphs(events...))
		if err != nil {
			return err
		}
		for i, pub := range inbox[sub] {
			t := c.newTask(pub.by, sub, seat{to: sub})
			t.topic = pub.topic
			bd.handling[sub] = append(bd.handling[sub], t)
			if err := c.emit(t, pub.by, sub, pub.text, fmt.Sprintf("%s/event%d", round, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Event is a publication as a bus delivers it to a subscriber: the topic it
// was published to, who published it, and what was published.
type Event struct {
	Topic, From, Text string
}

// String writes the event as a subscriber gets it.
func (e Event) String() string {
	return fmt.Sprintf("<event topic=%q from=%q>\n%s\n</event>", e.Topic, e.From, e.Text)
}

var eventHeader = regexp.MustCompile(`(?m)^<event topic=("(?:[^"\\]|\\.)*") from=("(?:[^"\\]|\\.)*")>\n`)

// ReadsAsEvent reports whether text has a line that starts as an event does,
// which a bus refuses to publish: its subscribers would take it for an event
// of its own. Its last line counts too, as an event delivers it: followed by
// a line break.
func ReadsAsEvent(text string) bool { return eventHeader.MatchString(text + "\n") }

// Events returns the events in what a bus gave a subscriber, in the order
// they came: an event ends where the next begins.
func Events(input string) []Event {
	found := eventHeader.FindAllStringSubmatchIndex(input, -1)
	out := make([]Event, 0, len(found))
	for i, m := range found {
		end := len(input)
		if i+1 < len(found) {
			end = found[i+1][0]
		}
		topic, err1 := strconv.Unquote(input[m[2]:m[3]])
		from, err2 := strconv.Unquote(input[m[4]:m[5]])
		text, ok := strings.CutSuffix(strings.TrimRight(input[m[1]:end], "\n"), "\n</event>")
		if err1 != nil || err2 != nil || !ok {
			continue
		}
		out = append(out, Event{Topic: topic, From: from, Text: text})
	}
	return out
}
