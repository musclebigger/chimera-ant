// Package semanticagents runs the space of Semantic Agents (blueprint object
// 39) for Knowledge Runner: it implements the Space that knowledge/runner
// declares. The space is a bus: what Knowledge Runner puts to it goes on the
// bus as events, the Semantic Agents hand the work on among themselves by the
// topics they subscribe to, and each time the bus goes quiet Knowledge Runner
// decides whether there is a next layer.
//
// Knowledge Runner's hand in the space is its entry: an instance that calls no
// model. It publishes each layer's items, by organization task, to the topics
// they go to, and, woken because nothing more was published, asks Knowledge
// Runner what comes next, to publish it or conclude.
package semanticagents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"collaboration"
	"factory"
	"harness"
	krunner "knowledge/runner"
	"runner"
)

// Space is the space of Semantic Agents, ready to organize for Knowledge
// Runner.
type Space struct {
	// Assembly is the space's assembly: a bus whose topics have Entry among
	// their publishers. Space registers its entry under Entry itself, in a
	// registry of its own beside the instances of Assembly.Harnesses, and
	// sets MaxRounds to the rounds each run is given.
	Assembly factory.Assembly
	// Entry names the entry instance.
	Entry string
	// Topics maps an organization task to the topic its items are published
	// to: "" is for the items with no task, and for those whose task has no
	// topic of its own.
	Topics map[string]string
	// Contracts are the contracts of the tasks (#6): one kind of Semantic
	// Agent does every task, as the contract of the task it is given says,
	// and no task is given without one. Nil gives tasks as they are.
	Contracts krunner.Contracts
	// Intake names Knowledge Runtime's instance in the space, which Space
	// registers itself, beside the entry: it takes the change requests
	// published to the topics it subscribes to and submits them to Changes,
	// each checked against the contract of the task Tasks says its member
	// is given; what was rejected, and why, it publishes to the topic
	// Receipts names for the member, which the member alone subscribes to.
	Intake   string
	Changes  Changes
	Tasks    map[string]string
	Receipts map[string]string
	// Render writes the items published to a topic as the event its
	// subscribers get; whole says the layer is to cover all of the semantic
	// layer. It must not write the closing tag </publish>, nor a line the
	// bus would read as an event (collaboration.ReadsAsEvent): a layer that
	// could not be written, or published, fails the run.
	Render func(ctx context.Context, topic string, items []krunner.Item, whole bool) (string, error)
	// Concurrency caps how many rounds run at once (see runner.Options).
	Concurrency int
	// Emit receives the events of the collaboration; nil discards them.
	Emit func(runner.Event)
}

var _ krunner.Space = (*Space)(nil)

// Organize implements knowledge/runner.Space. The rounds the run takes are
// the rounds its collaboration starts, the entry's included; its tokens are
// what the members' harnesses tell they used (harness.EventUsage). A run that
// goes beyond its tokens is stopped at once, mid-layer.
func (s *Space) Organize(ctx context.Context, run string, first krunner.Scope, limits krunner.Limits, idle func(context.Context, krunner.Usage) (*krunner.Scope, error)) (krunner.Usage, error) {
	switch {
	case s.Entry == "" || s.Render == nil || s.Assembly.Harnesses == nil:
		return krunner.Usage{}, errors.New("semanticagents: Entry, Render and Assembly.Harnesses are required")
	case s.Assembly.Style != collaboration.Bus:
		return krunner.Usage{}, errors.New("semanticagents: the space must be a bus")
	case limits.Rounds <= 0 || limits.Tokens < 0:
		return krunner.Usage{}, errors.New("semanticagents: a run needs rounds, and no negative limit of tokens")
	}
	if err := s.receipts(); err != nil {
		return krunner.Usage{}, err
	}
	input, err := s.publications(ctx, first)
	if err != nil {
		return krunner.Usage{}, err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	m := &meter{limit: limits.Tokens, stop: stop}
	reg := harness.NewRegistry()
	for _, name := range s.Assembly.Harnesses.Names() {
		if name == s.Entry || name == s.Intake {
			continue
		}
		h, _ := s.Assembly.Harnesses.Get(name)
		if err := reg.Register(name, h); err != nil {
			return krunner.Usage{}, err
		}
	}
	if err := reg.Register(s.Entry, entry{space: s, idle: idle, meter: m}); err != nil {
		return krunner.Usage{}, err
	}
	if s.Intake != "" {
		if err := reg.Register(s.Intake, intake{space: s, run: run, stop: stop}); err != nil {
			return krunner.Usage{}, err
		}
	}
	a := s.Assembly
	a.Harnesses = reg
	a.MaxRounds = limits.Rounds
	u, err := factory.Build(a)
	if err != nil {
		return krunner.Usage{}, fmt.Errorf("semanticagents: %w", err)
	}
	emit := func(ev runner.Event) {
		m.count(ev)
		if s.Emit != nil {
			s.Emit(ev)
		}
	}
	_, err = runner.Collaborate(ctx, u, run, s.Entry, input, runner.Options{Concurrency: s.Concurrency}, emit)
	used := m.used()
	switch {
	case errors.Is(context.Cause(ctx), errOutOfTokens):
		return used, fmt.Errorf("%w: %d tokens used, the limit is %d", krunner.ErrTokensExhausted, used.Tokens, limits.Tokens)
	case errors.Is(context.Cause(ctx), errIntake):
		return used, context.Cause(ctx)
	case errors.Is(err, collaboration.ErrOutOfRounds):
		return used, fmt.Errorf("%w: %w", krunner.ErrRoundsExhausted, err)
	}
	return used, err
}

var errOutOfTokens = errors.New("semanticagents: out of tokens")

// receipts reports why the intake, if the space has one, could not tell a
// member what of its change requests was rejected, or check them: each who
// publishes to it must have a topic of receipts of its own, which the intake
// publishes to and no one else subscribes to, and, with contracts, be given a
// task that has one.
func (s *Space) receipts() error {
	if s.Intake == "" {
		return nil
	}
	if s.Changes == nil {
		return errors.New("semanticagents: the intake needs Changes to submit to")
	}
	for name, topic := range s.Assembly.Topics {
		if !slices.Contains(topic.Subscribers, s.Intake) {
			continue
		}
		for _, member := range topic.Publishers {
			r, ok := s.Assembly.Topics[s.Receipts[member]]
			if !ok || !slices.Contains(r.Publishers, s.Intake) || !slices.Equal(r.Subscribers, []string{member}) {
				return fmt.Errorf("semanticagents: %s publishes change requests to %q, but has no topic of receipts of its own (Receipts): one the intake publishes to and it alone subscribes to", member, name)
			}
			if _, ok := s.Contracts[s.Tasks[member]]; s.Contracts != nil && !ok {
				return fmt.Errorf("semanticagents: %s publishes change requests to %q, but is given no task with a contract (Tasks) to check them against", member, name)
			}
		}
	}
	return nil
}

// meter counts what a run uses, and stops it when it goes beyond its tokens.
// A round counts once it reports anything: every round the collaboration
// starts reports at least how it ended, even one cancelled before it ran, so
// the count is the rounds the collaboration charged against its budget.
type meter struct {
	mu     sync.Mutex
	limit  int64
	stop   context.CancelCauseFunc
	rounds map[string]bool
	usage  krunner.Usage
}

func (m *meter) count(ev runner.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ev.Round != "" && !m.rounds[ev.Round] {
		if m.rounds == nil {
			m.rounds = map[string]bool{}
		}
		m.rounds[ev.Round] = true
		m.usage.Rounds++
	}
	switch {
	case ev.Kind == harness.EventUsage:
		var u harness.Usage
		if json.Unmarshal(ev.Data, &u) == nil {
			m.usage.Tokens += u.Total()
		}
		if m.limit > 0 && m.usage.Tokens > m.limit {
			m.stop(errOutOfTokens)
		}
	}
}

func (m *meter) used() krunner.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usage
}

// publications writes a scope as what the entry publishes: its items grouped
// by the topic of their task, in the order the topics first come up.
func (s *Space) publications(ctx context.Context, scope krunner.Scope) (string, error) {
	var order []string
	byTopic := map[string][]krunner.Item{}
	for _, it := range scope.Items {
		if _, ok := s.Contracts[it.Task]; s.Contracts != nil && it.Task != "" && !ok {
			return "", fmt.Errorf("semanticagents: no contract for task %q", it.Task)
		}
		topic, ok := s.Topics[it.Task]
		if !ok {
			topic, ok = s.Topics[""]
		}
		if !ok {
			return "", fmt.Errorf("semanticagents: no topic for task %q", it.Task)
		}
		if _, seen := byTopic[topic]; !seen {
			order = append(order, topic)
		}
		byTopic[topic] = append(byTopic[topic], it)
	}
	if scope.Whole && len(order) == 0 {
		topic, ok := s.Topics[""]
		if !ok {
			return "", errors.New(`semanticagents: no topic for a layer over all of the semantic layer: set Topics[""]`)
		}
		order = append(order, topic)
	}
	var b strings.Builder
	for _, topic := range order {
		body, err := s.Render(ctx, topic, byTopic[topic], scope.Whole)
		if err != nil {
			return "", fmt.Errorf("semanticagents: writing the layer for %s: %w", topic, err)
		}
		if strings.Contains(body, "</publish>") {
			return "", errors.New("semanticagents: Render wrote </publish>")
		}
		if collaboration.ReadsAsEvent(body) {
			return "", errors.New("semanticagents: Render wrote a line that reads as an event")
		}
		fmt.Fprintf(&b, "<publish topic=%q>\n%s\n</publish>\n", topic, body)
	}
	return b.String(), nil
}

// What the bus gives its entry starts with idlePrefix when a wave published
// nothing, and with errorPrefix when what it replied could not be delivered
// (see collaboration).
const (
	idlePrefix  = "<idle>"
	errorPrefix = "<error>"
)

// Concluded is the entry's answer when a run is over.
const Concluded = "语义组织结束。"

// entry is Knowledge Runner's hand in the space. Its first input is the first
// layer, written already; after that it is woken only when the bus goes quiet,
// since it subscribes to nothing, and asks Knowledge Runner what comes next.
type entry struct {
	space *Space
	idle  func(context.Context, krunner.Usage) (*krunner.Scope, error)
	meter *meter
}

func (e entry) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	input := string(req.Input)
	switch {
	case strings.HasPrefix(input, errorPrefix):
		// What the entry wrote was refused: it is code, and would write it
		// again; going on would end the run as if the layer were done.
		return harness.Response{}, fmt.Errorf("semanticagents: the bus refused what the entry wrote: %s: %w", input, harness.ErrPermanent)
	case !strings.HasPrefix(input, idlePrefix):
		return harness.Response{Output: req.Input}, nil
	}
	next, err := e.idle(ctx, e.meter.used())
	if err != nil {
		return harness.Response{}, fmt.Errorf("semanticagents: %w: %w", err, harness.ErrPermanent)
	}
	if next == nil {
		return harness.Response{Output: []byte(Concluded)}, nil
	}
	out, err := e.space.publications(ctx, *next)
	if err != nil {
		return harness.Response{}, fmt.Errorf("%w: %w", err, harness.ErrPermanent)
	}
	return harness.Response{Output: []byte(out)}, nil
}
