package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	gens     map[string]int64 // the latest generation assigned to each run
	failSave int              // fail the save with this number, counting from 1
	failOut  error
	// cancel is called at the save numbered cancelSave, which fails, as
	// when the caller cancels while the record is being kept; the record
	// is left in late, to be written late.
	cancelSave int
	cancel     context.CancelFunc
	late       *RunRecord
	// onLoad, if set, is called as a record is read, with the reader's
	// context, before the read heeds it; failLoad fails the read.
	onLoad   func()
	failLoad error
}

func (k *knowledge) Begin(_ context.Context, run string) (int64, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.gens == nil {
		k.gens = map[string]int64{}
	}
	k.gens[run]++
	return k.gens[run], nil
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

// SaveRun keeps r only if it is newer than the record kept, as
// Knowledge.SaveRun must.
func (k *knowledge) SaveRun(_ context.Context, r RunRecord) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.saved)+1 == k.failSave {
		return errors.New("disk full")
	}
	if len(k.saved)+1 == k.cancelSave {
		k.cancelSave = 0
		k.late = &r
		k.cancel()
		return context.Canceled
	}
	if kept, ok := k.records[r.ID]; ok && !r.Newer(kept) {
		return fmt.Errorf("run %s, generation %d revision %d: %w", r.ID, r.Generation, r.Revision, ErrStaleRecord)
	}
	k.saved = append(k.saved, r)
	if k.records == nil {
		k.records = map[string]RunRecord{}
	}
	k.records[r.ID] = r
	return nil
}

func (k *knowledge) LoadRun(ctx context.Context, id string) (RunRecord, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.onLoad != nil {
		k.onLoad()
		if err := ctx.Err(); err != nil {
			return RunRecord{}, false, err
		}
	}
	if k.failLoad != nil {
		return RunRecord{}, false, k.failLoad
	}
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
	if len(s.scopes) != 2 || !sameItems(s.scopes[1].Items, []Item{item("n3", "c1")}) || s.limits != (Limits{Rounds: budget.Rounds}) {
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
			if e.Version != "v2" || !sameItems(e.Remaining.Items, []Item{item("n1", "new"), item("n2", "c1")}) {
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
	if !sameItems(e.Remaining.Items, []Item{item("n1", "new")}) {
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
	if !sameItems(e.Remaining.Items, []Item{item("n1", "new"), item("n2", "c1")}) {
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
	if next.Previous() != "r1" || next.State() != Completed || !sameItems(s.scopes[1].Items, []Item{item("n2", "c1")}) {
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

// stuck is a Knowledge Runtime that stops answering, heeding no context:
// Outcome when stuckOutcome is set, and SaveRun from the save with the number
// stuckSave on, counting from 1. What it holds back is let go when the test
// ends.
type stuck struct {
	*knowledge
	stuckOutcome bool
	stuckSave    int
	saves        int
	release      chan struct{}
}

func newStuck(t *testing.T, k *knowledge) *stuck {
	s := &stuck{knowledge: k, release: make(chan struct{})}
	t.Cleanup(func() { close(s.release) })
	return s
}

func (s *stuck) Outcome(ctx context.Context, run, since string) (Outcome, error) {
	if s.stuckOutcome {
		<-s.release
	}
	return s.knowledge.Outcome(ctx, run, since)
}

func (s *stuck) SaveRun(ctx context.Context, r RunRecord) error {
	s.knowledge.mu.Lock()
	s.saves++
	n := s.saves
	s.knowledge.mu.Unlock()
	if s.stuckSave > 0 && n >= s.stuckSave {
		<-s.release
	}
	return s.knowledge.SaveRun(ctx, r)
}

// startWithin runs Start and fails the test unless it returns within limit.
func startWithin(t *testing.T, rn *Runner, limit time.Duration) (*Run, error) {
	t.Helper()
	type result struct {
		run *Run
		err error
	}
	done := make(chan result, 1)
	go func() {
		run, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
		done <- result{run, err}
	}()
	select {
	case r := <-done:
		return r.run, r.err
	case <-time.After(limit):
		t.Fatalf("Start did not return within %s", limit)
		return nil, nil
	}
}

func TestStartReturnsWhenRuntimeIsStuck(t *testing.T) {
	t.Run("keeping how the run ended", func(t *testing.T) {
		// The space failed; keeping the forced run gets no answer.
		k := newStuck(t, &knowledge{outcomes: []Outcome{{Version: "v2"}}})
		k.stuckSave = 2
		rn := newRunner(k.knowledge, &space{work: func(context.Context, int) error { return errors.New("endpoint down") }})
		rn.Knowledge = k
		rn.CallTimeout = 50 * time.Millisecond
		run, err := startWithin(t, rn, 2*time.Second)
		if !errors.Is(err, ErrRuntimeTimeout) {
			t.Fatalf("err = %v, want ErrRuntimeTimeout: the run must not be reported kept", err)
		}
		if run == nil || run.State() != Forced {
			t.Errorf("the run as it stands: %+v", run)
		}
		if got := k.states(); got[len(got)-1] != Running {
			t.Errorf("records kept %v: the forced run was not kept", got)
		}
	})
	t.Run("reading what the layer made take effect", func(t *testing.T) {
		// Outcome never answers: the layer's idle fails, the space with it,
		// and finishing cannot read the outcome either, but keeps the run.
		k := newStuck(t, &knowledge{})
		k.stuckOutcome = true
		rn := newRunner(k.knowledge, &space{})
		rn.Knowledge = k
		rn.CallTimeout = 50 * time.Millisecond
		run, err := startWithin(t, rn, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		e := run.Exit()
		if run.State() != Forced || e.Reason != Failed || !strings.Contains(e.Detail, "unknown") ||
			!sameItems(e.Remaining.Items, []Item{item("n1", "new")}) {
			t.Fatalf("state %s, exit %+v", run.State(), e)
		}
		if got := k.states(); got[len(got)-1] != Forced {
			t.Errorf("records kept %v", got)
		}
	})
	t.Run("when the run's own context is done", func(t *testing.T) {
		// Cancelled from outside; finishing still gets its own time, and no
		// more.
		k := newStuck(t, &knowledge{})
		k.stuckSave = 2
		ctx, cancel := context.WithCancel(context.Background())
		rn := newRunner(k.knowledge, &space{work: func(context.Context, int) error { cancel(); return context.Canceled }})
		rn.Knowledge = k
		rn.CallTimeout = 50 * time.Millisecond
		done := make(chan error, 1)
		go func() { _, err := rn.Start(ctx, "r1", scope(item("n1", "new"))); done <- err }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrRuntimeTimeout) {
				t.Errorf("err = %v, want ErrRuntimeTimeout", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Start did not return")
		}
	})
	t.Run("reading the run's record", func(t *testing.T) {
		rn := newRunner(&knowledge{}, &space{})
		rn.Knowledge = stuckLoad{newStuck(t, &knowledge{})}
		rn.CallTimeout = 50 * time.Millisecond
		if _, err := startWithin(t, rn, 2*time.Second); !errors.Is(err, ErrRuntimeTimeout) {
			t.Errorf("err = %v, want ErrRuntimeTimeout", err)
		}
	})
}

// stuckLoad never answers LoadRun.
type stuckLoad struct{ *stuck }

func (s stuckLoad) LoadRun(context.Context, string) (RunRecord, bool, error) {
	<-s.release
	return RunRecord{}, false, nil
}

// late is a Knowledge Runtime whose first SaveRun lands only after delay,
// heeding no context, and reports on landed what it returned.
//
// With hold set, the first save lands when hold is closed instead; onBegin,
// when set, is called as each Begin is, with its number counting from 1.
type late struct {
	*knowledge
	delay   time.Duration
	hold    chan struct{}
	onBegin func(n int)
	saves   int
	begins  int
	landed  chan error
}

func (l *late) Begin(ctx context.Context, run string) (int64, error) {
	l.knowledge.mu.Lock()
	l.begins++
	n := l.begins
	l.knowledge.mu.Unlock()
	gen, err := l.knowledge.Begin(ctx, run)
	if l.onBegin != nil {
		l.onBegin(n)
	}
	return gen, err
}

func (l *late) SaveRun(ctx context.Context, r RunRecord) error {
	l.knowledge.mu.Lock()
	l.saves++
	first := l.saves == 1
	l.knowledge.mu.Unlock()
	if !first {
		return l.knowledge.SaveRun(ctx, r)
	}
	if l.hold != nil {
		<-l.hold
	} else {
		time.Sleep(l.delay)
	}
	err := l.knowledge.SaveRun(ctx, r)
	l.landed <- err
	return err
}

// TestALateWriteDoesNotUndoANewerRecord: the first save of a run gets no
// answer in time, so the attempt fails; the run is started again and
// completes; then the first save lands, late. It must not take the kept
// record back to running.
func TestALateWriteDoesNotUndoANewerRecord(t *testing.T) {
	l := &late{knowledge: &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}}}},
		delay: 300 * time.Millisecond, landed: make(chan error, 1)}
	rn := newRunner(l.knowledge, &space{})
	rn.Knowledge = l
	rn.CallTimeout = 50 * time.Millisecond
	if _, err := rn.Start(context.Background(), "r1", scope(item("n1", "new"))); !errors.Is(err, ErrRuntimeTimeout) {
		t.Fatalf("first attempt: err = %v, want ErrRuntimeTimeout", err)
	}
	run, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil || run.State() != Completed {
		t.Fatalf("second attempt: %v, %+v", err, run)
	}
	if err := <-l.landed; !errors.Is(err, ErrStaleRecord) {
		t.Errorf("the late write: %v, want it refused as stale", err)
	}
	kept, ok, _ := l.LoadRun(context.Background(), "r1")
	if !ok || kept.State != Completed || kept.Generation != run.Record().Generation {
		t.Errorf("the kept record says %s, generation %d: the late write undid the completed run", kept.State, kept.Generation)
	}
}

// TestALateWriteDoesNotUndoANewerRecordWhenTheClockGoesBack: as above, with
// the clock set back between the attempts. Which attempt is newer is not
// the clocks' to say.
func TestALateWriteDoesNotUndoANewerRecordWhenTheClockGoesBack(t *testing.T) {
	l := &late{knowledge: &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}}}},
		delay: 300 * time.Millisecond, landed: make(chan error, 1)}
	rn := newRunner(l.knowledge, &space{})
	rn.Knowledge = l
	rn.CallTimeout = 50 * time.Millisecond
	clock := t0.Add(time.Hour)
	rn.Now = func() time.Time { return clock }
	if _, err := rn.Start(context.Background(), "r1", scope(item("n1", "new"))); !errors.Is(err, ErrRuntimeTimeout) {
		t.Fatalf("first attempt: err = %v, want ErrRuntimeTimeout", err)
	}
	clock = t0 // set back an hour
	run, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil || run.State() != Completed {
		t.Fatalf("second attempt: %v, %+v", err, run)
	}
	if err := <-l.landed; !errors.Is(err, ErrStaleRecord) {
		t.Errorf("the late write: %v, want it refused as stale", err)
	}
	if kept, ok, _ := l.LoadRun(context.Background(), "r1"); !ok || kept.State != Completed {
		t.Errorf("the kept record says %s: the late write undid the completed run", kept.State)
	}
}

// TestALateWriteLandingFirstIsOverwritten: the first attempt's save lands
// once the second attempt has begun and before it kept anything, so it is
// kept for a moment; the second attempt's records, of a greater generation,
// overwrite it, and the run is kept as the second attempt ended it.
func TestALateWriteLandingFirstIsOverwritten(t *testing.T) {
	l := &late{knowledge: &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}}}},
		hold: make(chan struct{}), landed: make(chan error, 1)}
	var lateErr error
	l.onBegin = func(n int) {
		if n == 2 {
			close(l.hold)
			lateErr = <-l.landed
		}
	}
	rn := newRunner(l.knowledge, &space{})
	rn.Knowledge = l
	rn.CallTimeout = 200 * time.Millisecond
	if _, err := rn.Start(context.Background(), "r1", scope(item("n1", "new"))); !errors.Is(err, ErrRuntimeTimeout) {
		t.Fatalf("first attempt: err = %v, want ErrRuntimeTimeout", err)
	}
	run, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil || run.State() != Completed {
		t.Fatalf("second attempt: %v, %+v", err, run)
	}
	if lateErr != nil {
		t.Errorf("the late write, landing first: %v", lateErr)
	}
	if kept, ok, _ := l.LoadRun(context.Background(), "r1"); !ok || kept.State != Completed || kept.Generation != 2 {
		t.Errorf("the kept record: %s, generation %d", kept.State, kept.Generation)
	}
}

// TestStartOrganizesTheMergedFirstLayer: what the space is given is what the
// run keeps as its first layer, each task once.
func TestStartOrganizesTheMergedFirstLayer(t *testing.T) {
	k := &knowledge{}
	s := &space{}
	first := scope(todo("n1", "classify", "c1"), todo("n2", "relate", "c1"), todo("n1", "classify", "c2"))
	run, err := newRunner(k, s).Start(context.Background(), "r1", first)
	if err != nil {
		t.Fatal(err)
	}
	want := []Item{todo("n1", "classify", "c1", "c2"), todo("n2", "relate", "c1")}
	if !sameItems(s.scopes[0].Items, want) {
		t.Errorf("the space was given %+v, want %+v", s.scopes[0].Items, want)
	}
	if kept := k.records["r1"].Layers[0].Scope.Items; !sameItems(kept, s.scopes[0].Items) {
		t.Errorf("the kept first layer %+v differs from what was organized %+v", kept, s.scopes[0].Items)
	}
	if run.Record().Generation != 1 {
		t.Errorf("generation %d, want the one Knowledge Runtime assigned", run.Record().Generation)
	}
}

// slowBegin is a Knowledge Runtime whose first Begin answers only when hold
// is closed, heeding no context, and closes begun once it has.
type slowBegin struct {
	*knowledge
	hold   chan struct{}
	begun  chan struct{}
	begins int
}

func (s *slowBegin) Begin(ctx context.Context, run string) (int64, error) {
	s.knowledge.mu.Lock()
	s.begins++
	first := s.begins == 1
	s.knowledge.mu.Unlock()
	if !first {
		return s.knowledge.Begin(ctx, run)
	}
	<-s.hold
	gen, err := s.knowledge.Begin(ctx, run)
	close(s.begun)
	return gen, err
}

// TestALateBeginDoesNotStopARetry: the first attempt's Begin gets no answer
// in time, so the attempt gives up; the run is started again and goes on;
// meanwhile the first Begin is answered, late, with a greater generation.
// The attempt that gave up writes nothing, so it must not keep the retry
// from keeping its records: the retry completes, and its record is kept.
func TestALateBeginDoesNotStopARetry(t *testing.T) {
	k := &slowBegin{knowledge: &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}}}},
		hold: make(chan struct{}), begun: make(chan struct{})}
	retrying := &space{work: func(context.Context, int) error {
		close(k.hold) // the late Begin is answered while the retry runs
		<-k.begun
		return nil
	}}
	rn := newRunner(k.knowledge, retrying)
	rn.Knowledge = k
	rn.CallTimeout = 50 * time.Millisecond
	if _, err := rn.Start(context.Background(), "r1", scope(item("n1", "new"))); !errors.Is(err, ErrRuntimeTimeout) {
		t.Fatalf("first attempt: err = %v, want ErrRuntimeTimeout", err)
	}
	run, err := rn.Start(context.Background(), "r1", scope(item("n1", "new")))
	if err != nil || run.State() != Completed {
		t.Fatalf("the retry: %v, %+v", err, run)
	}
	if kept, ok, _ := k.LoadRun(context.Background(), "r1"); !ok || kept.State != Completed {
		t.Errorf("the kept record says %s: the late Begin kept the retry's records out", kept.State)
	}
}
