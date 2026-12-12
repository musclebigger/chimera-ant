package collaboration

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// An agent's reply in a collaboration says what happens next with tags around
// what it delivers: <done>, <ask>, one or more <send to="NAME">,
// <handoff to="NAME">, <next to="NAME"> or one or more
// <publish topic="TOPIC">. Only the tags are fixed; what is in them is the
// agent's to write, and text outside them is not delivered. A reply without
// any tag is delivered whole as done; one with something that only looks like
// a tag is sent back, rather than delivered as if it had none. Which endings an agent may use depends
// on the collaboration's style (see guide.go); parseReply only reads them.

// endingKind is how an agent ends a round.
type endingKind int

const (
	endDone    endingKind = iota // its task is complete
	endAsk                       // it needs more from whoever gave it the task
	endSend                      // it messages the agents it may contact
	endHandoff                   // it passes its task on to another agent
	endNext                      // it gives the floor of a group chat to a member
	endPublish                   // it publishes to topics of a bus
)

// ending is what an agent's reply to a round says should happen next.
type ending struct {
	kind     endingKind
	text     string    // what is delivered, for done, ask, handoff and next
	to       string    // the agent handed over to, or given the floor
	messages []message // for send and publish
}

// message is text for an agent, or for publish a topic, by name.
type message struct {
	to, text string
}

// tagNames names each kind of ending as its tag does.
var tagNames = map[endingKind]string{
	endDone: "done", endAsk: "ask", endSend: "send", endHandoff: "handoff", endNext: "next", endPublish: "publish",
}

// openTag matches the opening tag of an ending: <done> and <ask>, <send>,
// <handoff> and <next> with the agent they are for, and <publish> with its
// topic. Further attributes are ignored.
var openTag = regexp.MustCompile(`<(done|ask)>|<(send|handoff|next)\s+to="([^"]*)"[^>]*>|<publish\s+topic="([^"]*)"[^>]*>`)

// strayTag matches what looks like an ending's tag; outside the tags
// openTag found, it is one written wrong.
var strayTag = regexp.MustCompile(`</?(done|ask|send|handoff|next|publish)\b[^>]*>?`)

// parseReply reads the ending of an agent's reply. It fails, saying why in
// terms the agent can act on, when the tags are malformed or combined in a
// way that does not say one thing to do.
func parseReply(reply string) (ending, error) {
	var tags []ending // one per tag, kind and content
	rest := reply
	for {
		loc := openTag.FindStringSubmatchIndex(rest)
		outside := rest
		if loc != nil {
			outside = rest[:loc[0]]
		}
		if stray := strayTag.FindString(outside); stray != "" {
			return ending{}, fmt.Errorf("%s is not written as your instructions show", stray)
		}
		if loc == nil {
			break
		}
		var kind, to string
		switch {
		case loc[2] >= 0: // <done> or <ask>
			kind = rest[loc[2]:loc[3]]
		case loc[4] >= 0: // <send>, <handoff> or <next>
			kind, to = rest[loc[4]:loc[5]], rest[loc[6]:loc[7]]
		default:
			kind, to = "publish", rest[loc[8]:loc[9]]
		}
		opening := rest[loc[0]:loc[1]]
		body := rest[loc[1]:]
		end := strings.Index(body, "</"+kind+">")
		if end < 0 {
			return ending{}, fmt.Errorf("%s is not closed with </%s>", opening, kind)
		}
		if to == "" && (loc[4] >= 0 || loc[8] >= 0) {
			return ending{}, fmt.Errorf("%s does not name its recipient", opening)
		}
		tags = append(tags, ending{kind: kinds[kind], text: strings.TrimSpace(body[:end]), to: to})
		rest = body[end+len("</"+kind+">"):]
	}

	if len(tags) == 0 {
		return ending{kind: endDone, text: strings.TrimSpace(reply)}, nil
	}
	first := tags[0].kind
	if first != endSend && first != endPublish {
		if len(tags) > 1 {
			return ending{}, errors.New("a reply ends with one <done>, <ask>, <handoff> or <next>, or with <send> or <publish> alone")
		}
		return tags[0], nil
	}
	out := ending{kind: first}
	for _, t := range tags {
		if t.kind != first {
			return ending{}, fmt.Errorf("<%s> cannot be combined with other endings", tagNames[first])
		}
		out.messages = append(out.messages, message{to: t.to, text: t.text})
	}
	return out, nil
}

// kinds is tagNames the other way round.
var kinds = func() map[string]endingKind {
	m := make(map[string]endingKind, len(tagNames))
	for kind, name := range tagNames {
		m[name] = kind
	}
	return m
}()
