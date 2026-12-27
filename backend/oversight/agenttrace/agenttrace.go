// Package agenttrace is the record of what agents do in an Evaluation (the
// blueprint's Agent behavior trace), and its reading for people to watch:
// each event says which space, collaboration, round and agent instance it
// is of, as its source said, and where it falls in the record's order. The
// reading organizes what the record holds; it guesses nothing the record
// does not say, and changes nothing.
package agenttrace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// Event is one entry of the record. Seq is its place in the record, from 1,
// given by whoever writes the record in the order it writes; Time is when it
// happened, for people to read, never to order by. Evaluation, Space,
// Collaboration, Round and Agent say whose it is, those its source does
// not say left "": an Evaluation's own event is of no collaboration, round
// or agent; a collaboration's own, of no round or agent. Task is a test run's way of
// saying whose an event is (the run's ID, or the round's), unused by an
// Evaluation's record.
type Event struct {
	Seq           int       `json:"seq"`
	Task          string    `json:"task,omitempty"`
	Evaluation    string    `json:"evaluation,omitempty"`
	Space         string    `json:"space,omitempty"`
	Collaboration string    `json:"collaboration,omitempty"`
	Round         string    `json:"round,omitempty"`
	Agent         string    `json:"agent,omitempty"`
	Kind          string    `json:"kind"`
	Data          string    `json:"data,omitempty"`
	Time          time.Time `json:"time"`
}

// The kinds of an Evaluation's own events, which its Answerer writes first
// and last: an answering whose record lacks AnswerEnded did not end in the
// record, however it ended.
const (
	AnswerStarted = "answer.started"
	AnswerEnded   = "answer.ended" // its data, if any, says why the answering failed
)

// FactPrefix starts the kind of an event telling a fact of Task Agents' work
// (taskagents.Fact): FactPrefix + the fact's kind, its data a FactData.
const FactPrefix = "taskagents."

// FactData is what a fact of Task Agents' work says, besides its kind: of
// what round and task, by which Worker group, the collaboration it came of
// (a Worker group's or Task Agents', in its space), and its detail.
type FactData struct {
	Round         int    `json:"round"`
	Task          string `json:"task,omitempty"`
	Worker        string `json:"worker,omitempty"`
	Collaboration string `json:"collaboration,omitempty"`
	Detail        string `json:"detail,omitempty"`
}

// Ends reports whether events end with the end of the answering: the last
// of them is the Evaluation's own AnswerEnded.
func Ends(events []Event) bool {
	if len(events) == 0 {
		return false
	}
	last := events[len(events)-1]
	return last.Kind == AnswerEnded && last.Space == ""
}

// Record is a record as read: its events, in order, whether it says the
// answering ended, and if it could not be read through, what stopped it.
type Record struct {
	Events []Event
	// Ended: the record ends with AnswerEnded (see Ends).
	Ended bool
	// Problem says why the record could not be read past its Events, ""
	// if it could.
	Problem string
}

// Complete reports whether the record is all there is to read of the
// answering: read through, to its end.
func (r Record) Complete() bool { return r.Ended && r.Problem == "" }

// Read reads a record, one JSON event a line, each ended by a newline. It
// stops at the first line that is not a whole event in its place (one cut
// short as its writing stopped, say), keeping what came before, and says
// so; an event without a place, as records written before events had one
// hold, takes its line's.
func Read(r io.Reader) Record {
	var rec Record
	data, err := io.ReadAll(r)
	if err != nil {
		rec.Problem = "the record could not be read: " + err.Error()
		return rec
	}
	for line := 1; len(data) > 0; line++ {
		text, rest, whole := bytes.Cut(data, []byte("\n"))
		data = rest
		var e Event
		switch {
		case !whole:
			rec.Problem = fmt.Sprintf("line %d is cut short", line)
			return rec
		case json.Unmarshal(text, &e) != nil || e.Kind == "":
			rec.Problem = fmt.Sprintf("line %d is no event", line)
			return rec
		case e.Seq == 0:
			e.Seq = line
		case e.Seq != line:
			rec.Problem = fmt.Sprintf("line %d holds event %d", line, e.Seq)
			return rec
		}
		rec.Events = append(rec.Events, e)
	}
	rec.Ended = Ends(rec.Events)
	return rec
}

// Summary is what a record holds, organized by whose it is: each space, in
// the order it first appears, "" for events that do not say theirs.
type Summary struct {
	Spaces []Space `json:"spaces"`
}

// Space is what a record holds of one space: its collaborations, in the
// order each first appears; and of Task Agents, the facts of their rounds,
// such as decisions and the first build, and the tasks they told facts of.
type Space struct {
	Space          string          `json:"space"`
	Collaborations []Collaboration `json:"collaborations"`
	Stages         []Stage         `json:"stages,omitempty"`
	Tasks          []Task          `json:"tasks,omitempty"`
}

// Stage is a fact of a round of Task Agents': its kind (such as "decided",
// "building" or "built"), the collaboration it came of, if any, what it
// says, and its place in the record.
type Stage struct {
	Round         int    `json:"round"`
	Kind          string `json:"kind"`
	Collaboration string `json:"collaboration,omitempty"`
	Detail        string `json:"detail,omitempty"`
	Seq           int    `json:"seq"`
}

// Collaboration is one collaboration as the record holds it: its rounds,
// and where its events come first and last in the record. ID "" holds the
// events of the space that are of no collaboration said.
type Collaboration struct {
	ID     string  `json:"id"`
	First  int     `json:"first"`
	Last   int     `json:"last"`
	Rounds []Round `json:"rounds"`
}

// Round is one round of a collaboration: the agent instance taking it, its
// latest state said ("" until one is), and where its events come first and
// last.
type Round struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	State string `json:"state,omitempty"`
	First int    `json:"first"`
	Last  int    `json:"last"`
}

// Task is a task of Task Agents' as their facts told it: the round it is
// of, the Worker group that last reported on it, the latest fact told of it
// (its kind, such as "dispatched", "returned" or "accepted"), the
// collaborations its facts came of, in the order they first did (the Worker
// groups' that reported, Task Agents' that reviewed), and where its facts
// come first and last.
type Task struct {
	Task           string   `json:"task"`
	Round          int      `json:"round"`
	Worker         string   `json:"worker,omitempty"`
	Latest         string   `json:"latest"`
	Collaborations []string `json:"collaborations"`
	First          int      `json:"first"`
	Last           int      `json:"last"`
}

// Summarize organizes events by whose they are. The Evaluation's own events,
// of no space, are left out: they are the record's ends.
func Summarize(events []Event) Summary {
	var sum Summary
	spaces := map[string]int{}
	for _, e := range events {
		if e.Space == "" && (e.Kind == AnswerStarted || e.Kind == AnswerEnded) {
			continue
		}
		si, ok := spaces[e.Space]
		if !ok {
			si = len(sum.Spaces)
			spaces[e.Space] = si
			sum.Spaces = append(sum.Spaces, Space{Space: e.Space})
		}
		sp := &sum.Spaces[si]
		if kind, ok := strings.CutPrefix(e.Kind, FactPrefix); ok && e.Collaboration == "" {
			var f FactData
			if json.Unmarshal([]byte(e.Data), &f) == nil {
				if f.Task == "" {
					sp.Stages = append(sp.Stages, Stage{Round: f.Round, Kind: kind, Collaboration: f.Collaboration, Detail: f.Detail, Seq: e.Seq})
				} else {
					sp.task(f, kind, e.Seq)
				}
				continue
			}
		}
		c := sp.collaboration(e.Collaboration, e.Seq)
		c.Last = e.Seq
		if e.Round == "" {
			continue
		}
		r := c.round(e.Round, e.Agent, e.Seq)
		r.Last = e.Seq
		if state, ok := strings.CutPrefix(e.Kind, "state."); ok {
			r.State = state
		}
	}
	return sum
}

func (s *Space) collaboration(id string, seq int) *Collaboration {
	for i := range s.Collaborations {
		if s.Collaborations[i].ID == id {
			return &s.Collaborations[i]
		}
	}
	s.Collaborations = append(s.Collaborations, Collaboration{ID: id, First: seq, Rounds: []Round{}})
	return &s.Collaborations[len(s.Collaborations)-1]
}

func (c *Collaboration) round(id, agent string, seq int) *Round {
	for i := range c.Rounds {
		if c.Rounds[i].ID == id {
			return &c.Rounds[i]
		}
	}
	c.Rounds = append(c.Rounds, Round{ID: id, Agent: agent, First: seq})
	return &c.Rounds[len(c.Rounds)-1]
}

func (s *Space) task(f FactData, kind string, seq int) {
	i := slices.IndexFunc(s.Tasks, func(t Task) bool { return t.Task == f.Task })
	if i < 0 {
		i = len(s.Tasks)
		s.Tasks = append(s.Tasks, Task{Task: f.Task, Round: f.Round, Collaborations: []string{}, First: seq})
	}
	t := &s.Tasks[i]
	t.Latest, t.Last = kind, seq
	if f.Worker != "" {
		t.Worker = f.Worker
	}
	if f.Collaboration != "" && !slices.Contains(t.Collaborations, f.Collaboration) {
		t.Collaborations = append(t.Collaborations, f.Collaboration)
	}
}
