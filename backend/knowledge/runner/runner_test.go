package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// knowledge is a scripted Knowledge Runtime: each Outcome call returns the next
// outcome, and the records kept are remembered.
type knowledge struct {
	mu       sync.Mutex
	outcomes []Outcome
	since    []string
	saved    []RunRecord
	records  map[string]RunRecord
	failSave int // fail the save with this number, counting from 1
	failOut  error
}

func (k *knowledge) Version(context.Context) (string, error) { return "v1", nil }

func (k *knowledge) Outcome(_ context.Context, run, since string) (Outcome, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.failOut != nil {
		return Outcome{}, k.failOut
	}
	k.since = append(k.since, run+"@"+since)
	if len(k.outcomes) == 0 {
		return Outcome{}, nil
	}
	out := k.outcomes[0]
	k.outcomes = k.outcomes[1:]
	return out, nil
}

func (k *knowledge) SaveRun(_ context.Context, r RunRecord) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.saved)+1 == k.failSave {
		return errors.New("disk full")
	}
	k.saved = append(k.saved, r)
	if k.records == nil {
		k.records = map[string]RunRecord{}
	}
	k.records[r.ID] = r
	return nil
}

func (k *knowledge) LoadRun(_ context.Context, id string) (RunRecord, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	r, ok := k.records[id]
	return r, ok, nil
}

func (k *knowledge) states() []State {
	var s []State
	for _, r := range k.saved {
		s = append(s, r.State)
	}
	return s
}

// space is a scripted space of Semantic Agents: it goes quiet layer after
// layer, asking idle each time, until idle returns nil; work, when set, is
// what a layer does before going quiet, and may stop the space.
// Each layer takes three rounds and 1000 tokens.
type space struct {
	limits Limits
	scopes []Scope // the scopes it was given, the first included
	work   func(ctx context.Context, layer int) error
}

func (s *space) Organize(ctx context.Context, run string, first Scope, limits Limits, idle func(context.Context, Usage) (*Scope, error)) (Usage, error) {
	s.limits = limits
	s.scopes = append(s.scopes, first)
	var used Usage
	for layer := 1; ; layer++ {
		if s.work != nil {
			if err := s.work(ctx, layer); err != nil {
				return used, err
			}
		}
		used.Rounds += 3
		used.Tokens += 1000
		next, err := idle(ctx, used)
		if err != nil {
			return used, err
		}
		if next == nil {
			return used, nil
		}
		s.scopes = append(s.scopes, *next)
	}
}

func newRunner(k *knowledge, s Space) *Runner {
	clock := t0
	return &Runner{Knowledge: k, Space: s, Budget: budget, Now: func() time.Time {
		clock = clock.Add(time.Minute)
		return clock
	}}
}

func TestStartRunsLayersUntilTheRunEnds(t *testing.T) {
	k := &knowledge{outcomes: []Outcome{
		{Version: "v2", Changes: []Change{chg("c1", "concept:refund", "a")}, Impacts: []Item{item("n3", "c1")}},
		{Version: "v3", Changes: []Change{chg("c2", "n3", "b")}, Unresolved: []Unresolved{{ID: "u1"}}},
	}}
	s := &space{}
	run, err := newRunner(k, s).Start(context.Background(), "r1", scope(item("n1", "new"), item("n2", "new")))
	if err != nil {
		t.Fatal(err)
	}
	if run.State() != Waiting || run.Exit().Version != "v3" {
		t.Fatalf("state %s, exit %+v", run.State(), run.Exit())
	}
	if len(s.scopes) != 2 || !slices.Equal(s.scopes[1].Items, []Item{item("n3", "c1")}) || s.limits != (Limits{Rounds: budget.Rounds}) {
		t.Errorf("the space was given %+v within %+v", s.scopes, s.limits)
	}
	if u := run.Exit().Used; u != (Usage{Rounds: 6, Tokens: 2000}) {
		t.Errorf("the run used %+v, as the space told", u)
	}
	if !slices.Equal(k.since, []string{"r1@v1", "r1@v2"}) {
		t.Errorf("outcomes asked %v: want each layer's starting version", k.since)
	}
	// Kept at the start and after every layer.
	if got := k.states(); !slices.Equal(got, []State{Running, Running, Waiting}) {
		t.Errorf("records kept %v", got)
	}
}

func TestStartForcesARunTheSpaceStopped(t *testing.T) {
	stopping := func(err error) func(context.CancelFunc) Space {
		return func(context.CancelFunc) Space {
			return &space{work: func(context.Context, int) error { return err }}
		}
	}
	cases := []struct {
		name   string
		space  func(cancel context.CancelFunc) Space // cancel stops the run from outside
		budget Budget
		reason Reason
	}{
		{name: "out of rounds", reason: OutOfRounds, space: stopping(fmt.Errorf("40 rounds: %w", ErrRoundsExhausted))},
		{name: "out of tokens", reason: OutOfTokens, space: stopping(fmt.Errorf("90000 tokens: %w", ErrTokensExhausted))},
		{name: "failed", reason: Failed, space: stopping(errors.New("harness: endpoint down"))},
		{name: "concluded early", reason: Failed, space: func(context.CancelFunc) Space { return concluding{} }},
		{name: "out of time", reason: OutOfTime, budget: Budget{Layers: 5, Rounds: 100, Duration: 20 * time.Millisecond, Stall: 2},
			space: func(context.CancelFunc) Space {
				return &space{work: func(ctx context.Context, _ int) error { <-ctx.Done(); return context.Cause(ctx) }}
			}},
		{name: "cancelled", reason: Cancelled, space: func(cancel context.CancelFunc) Space {
			return &space{work: func(context.Context, int) error { cancel(); return context.Canceled }}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}, Impacts: []Item{item("n2", "c1")}}}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			rn := newRunner(k, c.space(cancel))
			if c.budget != (Budget{}) {
				rn.Budget = c.budget
			}
			run, err := rn.Start(ctx, "r1", scope(item("n1", "new")))
			if err != nil {
				t.Fatal(err)
			}
			e := run.Exit()
			if run.State() != Forced || e.Reason != c.reason || e.Detail == "" {
				t.Fatalf("state %s, exit %+v", run.State(), e)
			}
			// What the layer made take effect is read even so, and what
			// it was given and what it called for are kept for later.
			if e.Version != "v2" || !slices.Equal(e.Remaining.Items, []Item{item("n1", "new"), item("n2", "c1")}) {
				t.Errorf("exit %+v", e)
			}
			if got := k.states(); got[len(got)-1] != Forced {
				t.Errorf("records kept %v", got)
			}
		})
	}
}

// concluding is a space that concludes without ever going quiet.
type concluding struct{}

func (concluding) Organize(context.Context, string, Scope, Limits, func(context.Context, Usage) (*Scope, error)) (Usage, error) {
	return Usage{Rounds: 2, Tokens: 700}, nil
}

func TestStartKeepsWhatItCannotRead(t *testing.T) {
	k := &knowledge{failOut: errors.New("database locked")}
	run, err := newRunner(k, &space{}).Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil {
		t.Fatal(err)
	}
	e := run.Exit()
	if run.State() != Forced || e.Reason != Failed || e.Version != "v1" {
		t.Fatalf("state %s, exit %+v", run.State(), e)
	}
	if !slices.Equal(e.Remaining.Items, []Item{item("n1", "new")}) {
		t.Errorf("remaining %+v: what the layer was given must be kept", e.Remaining)
	}
}

func TestStartIsIdempotent(t *testing.T) {
	k := &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}}}}
	s := &space{}
	rn := newRunner(k, s)
	first, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil {
		t.Fatal(err)
	}
	// The same trigger again: the ended run is returned as it ended.
	again, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil {
		t.Fatal(err)
	}
	if again.State() != Completed || again.Exit().Version != first.Exit().Version || len(s.scopes) != 1 {
		t.Fatalf("the run ran again: state %s, the space was given %+v", again.State(), s.scopes)
	}
	if n := len(k.saved); n != 2 {
		t.Errorf("%d records kept: an ended run was kept again", n)
	}
}

func TestStartRefusesARunGoingOn(t *testing.T) {
	k := &knowledge{}
	inside := make(chan struct{})
	finish := make(chan struct{})
	rn := newRunner(k, &space{work: func(context.Context, int) error {
		close(inside)
		<-finish
		return nil
	}})
	done := make(chan error)
	go func() {
		_, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
		done <- err
	}()
	<-inside
	if _, err := rn.Start(context.Background(), "r1", scope(item("n1", "new"))); !errors.Is(err, ErrActive) {
		t.Errorf("a second start of a run going on: %v", err)
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStartEndsARunLeftRunning(t *testing.T) {
	// A record says run r1 is running, but nothing runs it: the process that
	// did was restarted.
	left, err := NewRun("r1", "", scope(item("n1", "new")), "v1", budget, t0)
	if err != nil {
		t.Fatal(err)
	}
	k := &knowledge{records: map[string]RunRecord{"r1": left.Record()},
		outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}, Impacts: []Item{item("n2", "c1")}}}}
	s := &space{}
	run, err := newRunner(k, s).Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil {
		t.Fatal(err)
	}
	e := run.Exit()
	if run.State() != Forced || e.Reason != Abandoned || e.Version != "v2" || len(s.scopes) != 0 {
		t.Fatalf("state %s, exit %+v, the space was given %+v", run.State(), e, s.scopes)
	}
	if !slices.Equal(e.Remaining.Items, []Item{item("n1", "new"), item("n2", "c1")}) {
		t.Errorf("remaining %+v", e.Remaining)
	}
	if k.records["r1"].State != Forced {
		t.Errorf("the record kept says %s", k.records["r1"].State)
	}
}

func TestResumeTakesUpWhatARunLeft(t *testing.T) {
	k := &knowledge{outcomes: []Outcome{
		{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}, Impacts: []Item{item("n2", "c1")}},
		{Version: "v3", Changes: []Change{chg("c2", "n2", "a")}},
	}}
	s := &space{}
	rn := newRunner(k, s)
	rn.Budget.Layers = 1
	first, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil {
		t.Fatal(err)
	}
	if first.Exit().Reason != OutOfLayers {
		t.Fatalf("exit %+v", first.Exit())
	}
	rn.Budget.Layers = 5
	next, err := rn.Resume(context.Background(), "r2", "r1")
	if err != nil {
		t.Fatal(err)
	}
	if next.Previous() != "r1" || next.State() != Completed || !slices.Equal(s.scopes[1].Items, []Item{item("n2", "c1")}) {
		t.Fatalf("resumed run %+v, the space was given %+v", next.Record(), s.scopes)
	}
	for name, try := range map[string]func() error{
		"no such run":      func() error { _, err := rn.Resume(context.Background(), "r3", "nope"); return err },
		"nothing left":     func() error { _, err := rn.Resume(context.Background(), "r3", "r2"); return err },
		"taken up already": func() error { _, err := rn.Resume(context.Background(), "r2", "r2"); return err },
	} {
		if try() == nil {
			t.Errorf("%s: resumed", name)
		}
	}
}

func TestStartFailsWhenTheRecordCannotBeKept(t *testing.T) {
	if _, err := newRunner(&knowledge{failSave: 1}, &space{}).Start(context.Background(), "r1", scope(item("n1", "new"))); err == nil {
		t.Error("a run started without its record kept")
	}
	k := &knowledge{failSave: 2, outcomes: []Outcome{{Version: "v2"}}}
	run, err := newRunner(k, &space{}).Start(context.Background(), "r1", scope(item("n1", "new")))
	if err == nil {
		t.Fatal("a run ended without its record kept")
	}
	if run == nil || run.State() != Completed {
		t.Errorf("the run is not returned as it stands: %+v", run)
	}
	if _, err := (&Runner{Budget: budget}).Start(context.Background(), "r1", scope(item("n1", "new"))); err == nil {
		t.Error("a runner without Knowledge and Space started")
	}
	if _, err := newRunner(&knowledge{}, &space{}).Start(context.Background(), "", scope(item("n1", "new"))); err == nil {
		t.Error("a run without an ID started")
	}
}
