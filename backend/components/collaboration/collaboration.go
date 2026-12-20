// Package collaboration runs collaborations of agents: the user's input goes
// to one agent, and the agents work on it together, round after round, until
// that agent answers the user.
//
// An agent is a black box that takes one round at a time: it gets an input,
// works, and ends its reply in one of the ways its team's style allows (see
// guide.go). How a round is actually run — which agent harness, where, with
// what access — is the caller's concern, through Rounds; this package only
// decides what each round is given and what follows from its reply. Every
// message is an A2A task between two agents, or between the user and an
// agent, reported as A2A events. It depends on nothing but the A2A Go SDK.
package collaboration

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// Style is how the agents of a team work together.
type Style int

const (
	// Messages: agents message their contacts. They give them tasks, answer
	// their questions and hand tasks over, and answer whoever gave them their
	// own task.
	Messages Style = iota
	// Handoffs: like Messages, except that agents do not give tasks: they
	// only hand the task they work on over, so one agent works at a time.
	Handoffs
	// GroupChat: the agents share one conversation, moderated by the entry
	// agent, which gives the floor to its contacts one at a time.
	GroupChat
	// Bus: agents publish to topics, and what is published wakes the agents
	// subscribed to the topic.
	Bus
)

// Team is how a set of agents, by name, collaborate.
type Team struct {
	Style Style
	// Contacts lists, by agent, the agents it may message: give tasks, give
	// the floor, hand over to.
	Contacts map[string][]string
	// Descriptions say, by agent, what it does, as the agents it works with
	// see it: its Agent Card, in A2A terms.
	Descriptions map[string]string
	// Topics are the topics of a Bus, by name.
	Topics map[string]Topic
	// MaxRounds caps how many rounds the agents of one collaboration take in
	// all, so that they cannot go on forever. 0 means 50.
	MaxRounds int
}

// Topic is a topic of a bus: the agents that may publish to it, and the
// agents woken by what is published to it.
type Topic struct {
	Publishers  []string
	Subscribers []string
}

// defaultMaxRounds is the round budget of a team that sets none.
const defaultMaxRounds = 50

// Validate fails for a style that does not exist, a negative budget, topics
// outside a bus, and topics that are unnamed or have no publisher or
// subscriber.
func (t Team) Validate() error {
	switch {
	case t.Style < Messages || t.Style > Bus:
		return fmt.Errorf("collaboration: unknown style %d", t.Style)
	case t.MaxRounds < 0:
		return errors.New("collaboration: negative MaxRounds")
	case t.Style != Bus && len(t.Topics) > 0:
		return errors.New("collaboration: only a bus has topics")
	}
	for name, topic := range t.Topics {
		switch {
		case name == "":
			return errors.New("collaboration: a topic has no name")
		case len(topic.Publishers) == 0 || len(topic.Subscribers) == 0:
			return fmt.Errorf("collaboration: topic %q needs publishers and subscribers", name)
		}
	}
	return nil
}

// Rounds runs the rounds of collaborations.
type Rounds interface {
	// Start starts r, or picks it up if a round with its ID was started
	// before, by an earlier run of the same collaboration.
	Start(r Round) error
	// Wait blocks until the round with the given ID ends, and returns how it
	// ended, or fails when ctx is done first.
	Wait(ctx context.Context, id string) (Result, error)
	// Cancel stops the round with the given ID. Cancelling a round that has
	// ended does nothing.
	Cancel(id string)
	// Resumable reports whether a collaboration interrupted for cause will
	// run again, in which case the rounds it has in flight are left to go on
	// rather than cancelled.
	Resumable(cause error) bool
}

// Round is one turn of one agent.
type Round struct {
	// ID identifies the round. It is derived from the collaboration's ID, so
	// a re-run of the collaboration starts its rounds under the same IDs.
	ID    string
	Agent string
	Input string
	// Conversation names the agent's conversation the round continues: one
	// path element, safe on any file system, unique to the collaboration.
	// Continue says an earlier round of it succeeded, so there is a kept
	// conversation to continue; false starts it.
	Conversation string
	Continue     bool
	// Entry is the agent the collaboration started with, which decides the
	// agent's part in it (see Team.Guide).
	Entry string
}

// Result is how a round ended.
type Result struct {
	// Succeeded tells a reply from a failure.
	Succeeded bool
	// Output is the agent's reply; Failure describes how the round failed.
	Output  string
	Failure string
}

// EventA2A is the kind of event a collaboration emits whenever one of its A2A
// tasks changes state. Its data is the JSON of an a2a.TaskStatusUpdateEvent
// whose context is the collaboration, whose status message is the message that
// brought the change, and whose metadata names that message's sender ("from")
// and recipient ("to"), "" being the user, and for a bus the topic the message
// was published to ("topic").
const EventA2A = "a2a.status"

// ErrFailed marks a collaboration that ended without the user's task being
// answered, in a way that running it again cannot change: the entry agent
// failed, the budget ran out, or nothing more could happen.
var ErrFailed = errors.New("collaboration: failed")

// ErrOutOfRounds is wrapped, along with ErrFailed, by the error of a
// collaboration that used up its budget of rounds.
var ErrOutOfRounds = errors.New("collaboration: out of rounds")

// Run runs the collaboration with the given ID: input goes, as a message from
// the user, to entry, and the team works on it, its rounds run through rounds,
// until entry answers. Run returns that answer, whether entry completed the
// task or asks the user something; the last EventA2A says which.
//
// Every change of an A2A task is reported through emit. Run fails with
// ErrFailed when the collaboration fails, and with ctx's cause when ctx is
// done first. Rounds still in flight then are cancelled, unless rounds deems
// the interruption resumable: a re-run under the same ID picks up the rounds
// started before instead of running them again, and reports their events
// again, with the same message IDs.
func (t Team) Run(ctx context.Context, id string, rounds Rounds, emit func(kind string, data []byte), entry, input string) (string, error) {
	c := &conductor{
		team:     t,
		ctx:      ctx,
		id:       id,
		rounds:   rounds,
		emitter:  emit,
		entry:    entry,
		seats:    map[seat]*seatState{},
		inFlight: map[string]bool{},
		results:  make(chan roundResult),
	}
	switch t.Style {
	case Handoffs:
		c.d = &messenger{c: c, handoffsOnly: true}
	case GroupChat:
		c.d = newChair(c, input)
	case Bus:
		c.d = &board{c: c, handling: map[string][]*task{}}
	default:
		c.d = &messenger{c: c}
	}
	return c.conduct(input)
}

// director decides what happens in a collaboration of one style.
type director interface {
	// settle acts on a finished round.
	settle(r roundResult) error
	// idle is called when no round is in flight and the user has no answer
	// yet; it starts more rounds, or none if the collaboration cannot go on.
	idle() error
}

// conductor runs one collaboration: the rounds, the conversations they
// continue, the budget and the events, leaving what the rounds mean to its
// director. Its state is touched only by the goroutine running conduct;
// rounds report back through results.
type conductor struct {
	team     Team
	ctx      context.Context
	id       string
	rounds   Rounds
	emitter  func(kind string, data []byte)
	entry    string
	d        director
	seats    map[seat]*seatState
	started  int             // rounds started, against the budget
	inFlight map[string]bool // IDs of the rounds started and not settled
	waiting  int             // goroutines waiting for a round, each to send a result
	results  chan roundResult
	user     *task  // the user's task
	answer   *reply // its answer, once given
}

// seat is one conversation of one agent, kept between its rounds. from tells
// an agent's conversations apart: the requester it works for, the moderator
// of its group chat, or "" for the user and for a bus.
type seat struct {
	from string
	to   string // the agent
}

// String identifies the seat within a collaboration, unambiguously.
func (s seat) String() string {
	from := "user"
	if s.from != "" {
		from = strconv.Quote(s.from)
	}
	return from + ">" + strconv.Quote(s.to)
}

type seatState struct {
	rounds int   // rounds started
	tasks  int   // tasks started
	kept   bool  // a round succeeded, so there is a conversation to continue
	open   *task // the task worked on in the seat, until it is completed or fails
}

// task is an A2A task: work an agent does for whoever gave it.
type task struct {
	id       a2a.TaskID
	from, to string // whoever gave it, "" for the user, and the agent working on it
	seat     seat   // the conversation it is worked on in
	topic    string // the topic it was published to, on a bus
	state    a2a.TaskState
	// parent is the task the requester was working on when it last messaged
	// this one, which gets this one's answer.
	parent *task
	// outstanding counts the tasks the agent messaged while working on this
	// one and that have not answered yet; replies holds the answers in.
	outstanding int
	replies     []reply
}

// reply is an agent's answer to a task.
type reply struct {
	from  string
	state a2a.TaskState // completed, input-required or failed
	text  string
}

type roundResult struct {
	id     string
	seat   seat
	result Result
	err    error // the wait for the round was interrupted
}

// conduct gives the user's input to entry and settles rounds until the user's
// task is answered.
func (c *conductor) conduct(input string) (string, error) {
	if err := c.begin(input); err != nil {
		return "", c.halt(err)
	}
	for c.answer == nil {
		if len(c.inFlight) == 0 {
			if err := c.d.idle(); err != nil {
				return "", c.halt(err)
			}
			if len(c.inFlight) == 0 {
				return "", fmt.Errorf("%w: the collaboration ended without an answer", ErrFailed)
			}
		}
		r := <-c.results
		c.waiting--
		if r.err != nil {
			return "", c.halt(r.err)
		}
		delete(c.inFlight, r.id)
		if r.result.Succeeded {
			c.seat(r.seat).kept = true
		}
		if err := c.d.settle(r); err != nil {
			return "", c.halt(err)
		}
	}
	if c.answer.state == a2a.TaskStateFailed {
		return "", c.halt(fmt.Errorf("%w: %s", ErrFailed, c.answer.text))
	}
	return c.answer.text, c.halt(nil)
}

// begin gives the user's input, as it is, to entry: the user's task.
func (c *conductor) begin(input string) error {
	s := seat{to: c.entry}
	c.user = c.newTask("", c.entry, s)
	c.seat(s).open = c.user
	round, err := c.start(s, input)
	if err != nil {
		return err
	}
	return c.emit(c.user, "", c.entry, input, round)
}

// halt winds the collaboration down, returning err. Rounds in flight are
// cancelled, unless the collaboration was interrupted in a way it resumes
// from. Cancelling a round is asynchronous: the rounds may end shortly after
// the collaboration does.
func (c *conductor) halt(err error) error {
	if c.ctx.Err() == nil || !c.rounds.Resumable(context.Cause(c.ctx)) {
		for id := range c.inFlight {
			c.rounds.Cancel(id)
		}
	}
	// Every wait returns promptly now: interrupted, or its round cancelled.
	for ; c.waiting > 0; c.waiting-- {
		<-c.results
	}
	return err
}

// start runs a round of the seat's agent on input, continuing the seat's
// conversation, and returns the round's ID.
func (c *conductor) start(s seat, input string) (string, error) {
	budget := cmp.Or(c.team.MaxRounds, defaultMaxRounds)
	if c.started >= budget {
		return "", fmt.Errorf("%w: %w: the collaboration used up its budget of %d rounds", ErrFailed, ErrOutOfRounds, budget)
	}
	st := c.seat(s)
	id := fmt.Sprintf("%s/%s/%d", c.id, s, st.rounds)
	st.rounds++
	c.started++
	if err := c.rounds.Start(Round{
		ID: id, Agent: s.to, Input: input,
		Conversation: c.conversation(s), Continue: st.kept,
		Entry: c.entry,
	}); err != nil {
		return "", fmt.Errorf("collaboration: start round %s: %w", id, err)
	}
	c.inFlight[id] = true
	c.waiting++
	go func() {
		result, err := c.rounds.Wait(c.ctx, id)
		c.results <- roundResult{id: id, seat: s, result: result, err: err}
	}()
	return id, nil
}

// retry has the seat's agent reply again, telling it why its last reply was
// not delivered.
func (c *conductor) retry(s seat, why error) error {
	_, err := c.start(s, fmt.Sprintf("<error>\nYour last reply was not delivered: %v. "+
		"Reply again, ending it as your instructions describe.\n</error>", why))
	return err
}

// newTask returns a task agent to does for from, worked on in seat s.
func (c *conductor) newTask(from, to string, s seat) *task {
	st := c.seat(s)
	t := &task{
		id:   a2a.TaskID(fmt.Sprintf("%s/%s/task%d", c.id, s, st.tasks)),
		from: from, to: to, seat: s,
		state: a2a.TaskStateWorking,
	}
	st.tasks++
	return t
}

// finish answers t with its new state, reporting the answer; the user's task
// answered is the collaboration's answer.
func (c *conductor) finish(t *task, state a2a.TaskState, text, messageID string) error {
	t.state = state
	if t == c.user {
		c.answer = &reply{from: t.to, state: state, text: text}
	}
	return c.emit(t, t.to, t.from, text, messageID)
}

// failure describes how a round that did not succeed ended.
func failure(r roundResult) string {
	return r.seat.to + " " + r.result.Failure
}

// conversation names the seat's conversation: one path element, safe on any
// file system, unique to the collaboration and the seat.
func (c *conductor) conversation(s seat) string {
	sum := sha256.Sum256([]byte(c.id + "\x00" + s.from + "\x00" + s.to))
	return hex.EncodeToString(sum[:8])
}

func (c *conductor) seat(s seat) *seatState {
	st, ok := c.seats[s]
	if !ok {
		st = &seatState{}
		c.seats[s] = st
	}
	return st
}

// openIn returns the seat's open task, if any.
func (c *conductor) openIn(s seat) *task {
	if st, ok := c.seats[s]; ok {
		return st.open
	}
	return nil
}

// emit reports t's state with the message from sent to to that brought it.
func (c *conductor) emit(t *task, from, to, text, messageID string) error {
	role := a2a.MessageRoleAgent
	if t.state == a2a.TaskStateWorking {
		role = a2a.MessageRoleUser // the side that gave the task
	}
	info := a2a.TaskInfo{TaskID: t.id, ContextID: c.id}
	msg := a2a.NewMessageForTask(role, info, a2a.NewTextPart(text))
	msg.ID = messageID
	ev := a2a.NewStatusUpdateEvent(info, t.state, msg)
	ev.Metadata = map[string]any{"from": from, "to": to}
	if t.topic != "" {
		ev.Metadata["topic"] = t.topic
	}
	data, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("collaboration: encode A2A event: %w", err)
	}
	c.emitter(EventA2A, data)
	return nil
}

// endingsAllowed fails for an ending that is not one of allowed.
func endingsAllowed(end ending, allowed ...endingKind) error {
	for _, k := range allowed {
		if end.kind == k {
			return nil
		}
	}
	return fmt.Errorf("<%s> is not one of the endings you can use here", tagNames[end.kind])
}

// reachable reports whether agent from may contact agent to.
func (c *conductor) reachable(from, to string) error {
	if to == from {
		return errors.New("you cannot message yourself")
	}
	contacts := c.team.Contacts[from]
	if !slices.Contains(contacts, to) {
		if len(contacts) == 0 {
			return fmt.Errorf("you cannot contact %q, or any other agent", to)
		}
		return fmt.Errorf("you cannot contact %q, only %s", to, quoteAll(contacts))
	}
	return nil
}
