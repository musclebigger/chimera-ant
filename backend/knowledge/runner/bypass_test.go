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

// backlog is a scripted backlog: what waits, new candidates and changes,
// the run holding it and what each run took.
type backlog struct {
	mu       sync.Mutex
	pending  []string // candidates, and changes named change:...
	running  string
	runs     int
	last     time.Time
	took     map[string][]string
	done     []string
	settled  []string
	failures int
	stall    bool // the database stalls: reads wait until ctx is done
	failWait int  // fail this many reads of what waits
	// waited, if set, is called once what waits is read, without the lock.
	waited func()
	// claimed, if set, answers a claim once it is made, as when the answer
	// is lost; onClaim is called before a claim is made, and once it is,
	// without the lock.
	claimed          func() error
	onClaim, onTaken func()
}

func (b *backlog) Waiting(ctx context.Context) (Backlogged, error) {
	if b.stall {
		<-ctx.Done()
		return Backlogged{}, ctx.Err()
	}
	w, err := b.waiting()
	if err == nil && b.waited != nil {
		b.waited()
	}
	return w, err
}

func (b *backlog) waiting() (Backlogged, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failWait > 0 {
		b.failWait--
		return Backlogged{}, errors.New("the database is busy")
	}
	changes := 0
	for _, id := range b.pending {
		if strings.HasPrefix(id, "change:") {
			changes++
		}
	}
	return Backlogged{New: len(b.pending) - changes, Changes: changes, Running: b.running, Runs: b.runs, Last: b.last, Version: "v9"}, nil
}

func (b *backlog) Claim(_ context.Context, limit int) (string, Scope, error) {
	if b.onClaim != nil {
		b.onClaim()
	}
	run, sc, err := b.claim(limit)
	if err == nil && b.onTaken != nil {
		b.onTaken()
	}
	return run, sc, err
}

func (b *backlog) claim(limit int) (string, Scope, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running != "" {
		return "", Scope{}, ErrBacklogHeld
	}
	run := fmt.Sprintf("bypass/%d", b.runs+1)
	n := len(b.pending)
	if limit > 0 {
		n = min(n, limit)
	}
	took := slices.Clone(b.pending[:n])
	b.pending = b.pending[n:]
	b.running, b.runs = run, b.runs+1
	if b.took == nil {
		b.took = map[string][]string{}
	}
	b.took[run] = took
	if b.claimed != nil {
		return "", Scope{}, b.claimed()
	}
	return run, b.scopeOf(run), nil
}

func (b *backlog) scopeOf(run string) Scope {
	var sc Scope
	for _, id := range b.took[run] {
		sc.Items = append(sc.Items, item(id, "new"))
	}
	return sc
}

func (b *backlog) Held(_ context.Context, run string) (Scope, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scopeOf(run), nil
}

func (b *backlog) Settle(_ context.Context, run string, left Scope, failed bool) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.settled = append(b.settled, run)
	processed := 0
	for _, id := range b.took[run] {
		if failed || slices.ContainsFunc(left.Items, func(i Item) bool { return string(i.Object) == id }) {
			b.pending = append(b.pending, id)
		} else {
			b.done = append(b.done, id)
			processed++
		}
	}
	if failed {
		b.failures++
	}
	b.running, b.last = "", t0
	return processed, nil
}

// keepRun keeps a run under id over first, as a record of it left behind,
// started past the reserve on bypass IDs.
func keepRun(t *testing.T, k *knowledge, id string, first Scope) {
	t.Helper()
	rn := newRunner(k, &space{})
	if !rn.claim(id) {
		t.Fatalf("%s claimed", id)
	}
	defer rn.release(id)
	if _, err := rn.claimed(context.Background(), id, "", first); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, b *Bypass) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Wait(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestBypassRunsWhenATriggerIsDue: a run goes when enough new nodes wait,
// or the timer is due, and not otherwise; each takes a batch at most, and
// runs follow one another until nothing due is left.
func TestBypassRunsWhenATriggerIsDue(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}, last: t0}
	s := &space{}
	b := &Bypass{Runner: newRunner(&knowledge{}, s), Backlog: bl, Every: 6 * time.Hour, NewNodes: 3, Batch: 2, Now: func() time.Time { return t0.Add(time.Hour) }}
	b.Notify()
	waitFor(t, b)
	if len(s.scopes) != 0 {
		t.Fatalf("a run with one new node waiting and the timer not due: %v", s.scopes)
	}
	bl.mu.Lock()
	bl.pending = append(bl.pending, "W1/c2", "W2/c1", "W2/c2", "W3/c1")
	bl.mu.Unlock()
	b.Notify()
	waitFor(t, b)
	// Five wait: two batches of two take them below the threshold; the one
	// left waits for the timer.
	if len(s.scopes) != 2 || len(s.scopes[0].Items) != 2 || len(bl.pending) != 1 {
		t.Fatalf("runs over %v; %v left", s.scopes, bl.pending)
	}
	b.Now = func() time.Time { return t0.Add(7 * time.Hour) }
	b.Notify()
	waitFor(t, b)
	if len(s.scopes) != 3 || len(bl.pending) != 0 || len(bl.done) != 5 || !slices.Equal(bl.settled, []string{"bypass/1", "bypass/2", "bypass/3"}) {
		t.Errorf("with the timer due: runs %v, left %v, done %v, settled %v", s.scopes, bl.pending, bl.done, bl.settled)
	}
}

// TestBypassTakesNoticesWhileARunGoesOnOnce: notices while a run goes on
// make no run alongside it, and the backlog is looked at again once it ends;
// changes waiting trigger a run with no new node at all.
func TestBypassTakesNoticesWhileARunGoesOnOnce(t *testing.T) {
	bl := &backlog{pending: []string{"change:recheck-N1"}}
	release, started := make(chan struct{}), make(chan struct{})
	s := &space{work: func(_ context.Context, layer int) error {
		if layer == 1 {
			close(started)
			<-release
		}
		return nil
	}}
	b := &Bypass{Runner: newRunner(&knowledge{}, s), Backlog: bl, Changes: 1}
	b.Notify()
	for i := 0; i < 5; i++ {
		b.Notify()
	}
	<-started
	bl.mu.Lock()
	held := bl.running
	bl.mu.Unlock()
	close(release)
	waitFor(t, b)
	if held != "bypass/1" {
		t.Errorf("the backlog was held by %q while the run went on", held)
	}
	if bl.runs != 1 || !slices.Equal(bl.done, []string{"change:recheck-N1"}) {
		t.Errorf("%d runs, done %v", bl.runs, bl.done)
	}
}

// TestBypassPutsBackWhatAFailedRunTook: what a failed run took, and what a
// run stopped by the Evaluation's end took, waits again; a run left holding
// the backlog by a restart is taken up and its batch put back.
func TestBypassPutsBackWhatAFailedRunTook(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1", "W1/c2"}}
	b := &Bypass{Runner: newRunner(&knowledge{failOut: context.DeadlineExceeded}, &space{}), Backlog: bl, NewNodes: 1}
	b.Notify()
	waitFor(t, b)
	if bl.failures != 1 || len(bl.done) != 0 || len(bl.pending) != 2 {
		t.Errorf("after a failed run: %d failed, done %v, waiting %v", bl.failures, bl.done, bl.pending)
	}

	bl = &backlog{pending: []string{"W1/c1"}}
	started := make(chan struct{})
	s := &space{work: func(ctx context.Context, layer int) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	b = &Bypass{Runner: newRunner(&knowledge{}, s), Backlog: bl, NewNodes: 1}
	b.Notify()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	left, err := b.Close(ctx)
	if err != nil || left.New != 1 || left.Running != "" || left.Version != "v9" {
		t.Errorf("as the Evaluation ended: %+v, %v", left, err)
	}
	b.Notify()
	if err := b.Wait(ctx); err != nil || bl.runs != 1 {
		t.Errorf("a notice after closing ran %d runs: %v", bl.runs, err)
	}

	k := &knowledge{}
	bl = &backlog{pending: []string{"W1/c1"}}
	if _, _, err := bl.Claim(ctx, 0); err != nil {
		t.Fatal(err)
	}
	gen, _ := k.Begin(ctx, "bypass/1")
	must(t, k.SaveRun(ctx, RunRecord{ID: "bypass/1", Generation: gen, Revision: 1, Budget: budget, Started: t0, State: Running,
		Layers: []Layer{{Number: 1, Scope: scope(item("W1/c1", "new"))}}}))
	b = &Bypass{Runner: newRunner(k, &space{}), Backlog: bl}
	b.Notify()
	waitFor(t, b)
	if bl.running != "" || len(bl.pending) != 1 || bl.failures != 1 {
		t.Errorf("after a restart: held by %q, waiting %v, %d failed", bl.running, bl.pending, bl.failures)
	}
}

// TestABypassRunCancelledAsItIsKeptIsSettledAsKept: a bypass run cancelled
// as its record is kept is settled as it is kept, not as it stood: one kept
// is ended as abandoned, one never kept is ended as cancelled at a
// generation of its own; either way its batch waits again, the backlog is
// held no more, and the record its cancelled save would have kept, written
// late, is stale.
func TestABypassRunCancelledAsItIsKeptIsSettledAsKept(t *testing.T) {
	for _, save := range []int{1, 2} {
		t.Run(fmt.Sprintf("at save %d", save), func(t *testing.T) {
			bl := &backlog{pending: []string{"W1/c1"}}
			k := &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "W1/c1", "a")}}}, cancelSave: save}
			b := &Bypass{Runner: newRunner(k, &space{}), Backlog: bl, NewNodes: 1}
			k.cancel = func() {
				b.mu.Lock()
				defer b.mu.Unlock()
				b.cancel()
			}
			b.Notify()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			b.Wait(ctx)
			if bl.running != "" || len(bl.pending) != 1 || bl.failures != 1 {
				t.Errorf("held by %q, waiting %v, %d failed; want it put back", bl.running, bl.pending, bl.failures)
			}
			if rec, ok, _ := k.LoadRun(ctx, "bypass/1"); !ok || rec.State == Running {
				t.Errorf("the run kept %+v, %v; want it ended", rec, ok)
			}
			if err := k.SaveRun(ctx, *k.late); !errors.Is(err, ErrStaleRecord) {
				t.Errorf("the run's record written late: %v", err)
			}
		})
	}
}

// TestBypassWaitsForKnowledgeRuntimeOnlySoLong: a stalled read of the
// backlog ends the look within the Runner's CallTimeout.
func TestBypassWaitsForKnowledgeRuntimeOnlySoLong(t *testing.T) {
	rn := newRunner(&knowledge{}, &space{})
	rn.CallTimeout = 20 * time.Millisecond
	b := &Bypass{Runner: rn, Backlog: &backlog{stall: true}, NewNodes: 1}
	b.Notify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Wait(ctx); !errors.Is(err, ErrRuntimeTimeout) {
		t.Errorf("a stalled read: %v", err)
	}
}

// TestABypassRunThatGetsNothingDoneIsNotRunAgainAtOnce: a run that ran out
// of its budget with nothing of its batch done is not followed by another at
// once, due as one still is: the next waits for a notice.
func TestABypassRunThatGetsNothingDoneIsNotRunAgainAtOnce(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1", "W1/c2"}}
	s := &space{work: func(context.Context, int) error { return ErrRoundsExhausted }}
	b := &Bypass{Runner: newRunner(&knowledge{}, s), Backlog: bl, NewNodes: 1}
	b.Notify()
	waitFor(t, b)
	if bl.runs != 1 || len(bl.pending) != 2 {
		t.Errorf("%d runs, waiting %v; want one run, its batch put back", bl.runs, bl.pending)
	}
}

// TestAHoldIsKeptUntilItsRunIsTold: a run left holding the backlog whose
// record cannot be read keeps its hold, to be taken up at the next notice,
// rather than leave a record running that nothing takes up.
func TestAHoldIsKeptUntilItsRunIsTold(t *testing.T) {
	ctx := context.Background()
	bl := &backlog{pending: []string{"W1/c1"}}
	if _, _, err := bl.Claim(ctx, 0); err != nil {
		t.Fatal(err)
	}
	k := &knowledge{failLoad: errors.New("the database is gone")}
	b := &Bypass{Runner: newRunner(k, &space{}), Backlog: bl}
	b.Notify()
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := b.Wait(wctx); err == nil || bl.running != "bypass/1" {
		t.Errorf("the record unreadable: %v; held by %q, want bypass/1 still", err, bl.running)
	}
	k.mu.Lock()
	k.failLoad = nil
	k.mu.Unlock()
	b.Notify()
	if err := b.Wait(wctx); err != nil || bl.running != "" || len(bl.pending) != 1 {
		t.Errorf("at the next notice: %v; held by %q, waiting %v", err, bl.running, bl.pending)
	}
}

// TestClosingEndsAHoldItsClaimLeft: a claim made as Bypass closes, its
// answer lost to the cancelling, leaves the backlog held; closing ends that
// hold as its run is kept before it says what still waits.
func TestClosingEndsAHoldItsClaimLeft(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}, claimed: func() error { return context.Canceled }}
	b := &Bypass{Runner: newRunner(&knowledge{}, &space{}), Backlog: bl, NewNodes: 1}
	b.Notify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.Wait(ctx)
	left, err := b.Close(ctx)
	if err != nil || left.Running != "" || left.New != 1 {
		t.Errorf("closed with a hold its claim left: %+v, %v; want it ended, W1/c1 waiting", left, err)
	}
}

// TestANoticeDuringAnUnsuccessfulRunDoesNotRunAgain: a notice that came as
// a run got nothing done does not start another at once; the next does.
func TestANoticeDuringAnUnsuccessfulRunDoesNotRunAgain(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	var b *Bypass
	s := &space{work: func(context.Context, int) error {
		b.Notify()
		return ErrRoundsExhausted
	}}
	b = &Bypass{Runner: newRunner(&knowledge{}, s), Backlog: bl, NewNodes: 1}
	b.Notify()
	waitFor(t, b)
	if bl.runs != 1 {
		t.Errorf("%d runs; want one, the notice during it not running another", bl.runs)
	}
}

// TestProgressIsWhatTheBacklogProcessed: whether a run got something done
// is what the backlog processed as it settled: a candidate left to classify
// is not done, though the run did more with it than it was given.
func TestProgressIsWhatTheBacklogProcessed(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	k := &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "W1/c1", "a")},
		Proposals: []Item{{Object: "W1/c1", Task: "classify", Causes: []string{"made a node"}}}}}}
	s := &space{work: func(_ context.Context, layer int) error {
		if layer == 2 {
			return ErrRoundsExhausted
		}
		return nil
	}}
	b := &Bypass{Runner: newRunner(k, s), Backlog: bl, NewNodes: 1}
	b.Notify()
	waitFor(t, b)
	if bl.runs != 1 || len(bl.pending) != 1 {
		t.Errorf("%d runs, waiting %v; want one run, W1/c1 left to classify", bl.runs, bl.pending)
	}
}

// TestClosingRecoversAfterAnEarlierFailure: an earlier look that failed
// does not keep closing from ending the hold left and saying what waits.
func TestClosingRecoversAfterAnEarlierFailure(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}, failWait: 1}
	b := &Bypass{Runner: newRunner(&knowledge{}, &space{}), Backlog: bl, NewNodes: 1}
	b.Notify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Wait(ctx); err == nil {
		t.Fatal("the look with the database busy")
	}
	if left, err := b.Close(ctx); err != nil || left.New != 1 {
		t.Errorf("closing after it: %+v, %v", left, err)
	}
}

// TestTheTimerCountsFromWhenBypassBegan: before any bypass run, the timer
// counts from when organizing beside the main line began, not from ever.
func TestTheTimerCountsFromWhenBypassBegan(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	s := &space{}
	now := t0
	b := &Bypass{Runner: newRunner(&knowledge{}, s), Backlog: bl, Every: time.Hour, From: t0, Now: func() time.Time { return now }}
	b.Notify()
	waitFor(t, b)
	if len(s.scopes) != 0 {
		t.Fatalf("a run as bypass began: %v", s.scopes)
	}
	now = t0.Add(2 * time.Hour)
	b.Notify()
	waitFor(t, b)
	if len(s.scopes) != 1 {
		t.Errorf("runs %v; want one, the timer due", s.scopes)
	}

	// Not told when it began, it began at the first notice.
	bl = &backlog{pending: []string{"W1/c1"}}
	s = &space{}
	b = &Bypass{Runner: newRunner(&knowledge{}, s), Backlog: bl, Every: time.Hour, Now: func() time.Time { return now }}
	b.Notify()
	waitFor(t, b)
	if len(s.scopes) != 0 || !b.From.Equal(now) {
		t.Errorf("runs %v at the first notice, from %v; want none, from %v", s.scopes, b.From, now)
	}
}

// TestARunTakenUpDoneLetsTheRestRun: a run left holding the backlog that
// had ended done, taken up, lets what waits and is due run at once.
func TestARunTakenUpDoneLetsTheRestRun(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{}
	bl := &backlog{pending: []string{"W1/c1", "W1/c2"}}
	id, took, err := bl.Claim(ctx, 1)
	must(t, err)
	// The run ended and kept how, then the service stopped before it
	// settled.
	keepRun(t, k, id, took)
	s := &space{}
	b := &Bypass{Runner: newRunner(k, s), Backlog: bl, NewNodes: 1}
	b.Notify()
	waitFor(t, b)
	if len(s.scopes) != 1 || len(bl.done) != 2 {
		t.Errorf("runs %v, done %v; want the rest run after the one taken up", s.scopes, bl.done)
	}
}

// TestABypassClaimingIsNotTakenUpByAnother: another Bypass of the same
// Runner, looking as one claims the backlog, does not take the claim for a
// hold left by a restart.
func TestABypassClaimingIsNotTakenUpByAnother(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	rn := newRunner(&knowledge{}, &space{})
	first := &Bypass{Runner: rn, Backlog: bl, NewNodes: 1}
	other := &Bypass{Runner: rn, Backlog: bl, NewNodes: 1}
	bl.onTaken = func() {
		bl.onTaken = nil
		other.Notify()
		waitFor(t, other)
	}
	first.Notify()
	waitFor(t, first)
	if bl.failures != 0 || len(bl.done) != 1 {
		t.Errorf("%d failed, done %v; want the claim organized by who made it", bl.failures, bl.done)
	}
}

// TestClosingWaitsForAClaimOutstanding: a claim the closing cut short that
// is made after all is ended before closing says what waits.
func TestClosingWaitsForAClaimOutstanding(t *testing.T) {
	claiming, release, made := make(chan struct{}), make(chan struct{}), make(chan struct{})
	bl := &backlog{pending: []string{"W1/c1"}}
	bl.onClaim = func() {
		close(claiming)
		<-release
	}
	bl.onTaken = func() { close(made) }
	b := &Bypass{Runner: newRunner(&knowledge{}, &space{}), Backlog: bl, NewNodes: 1}
	b.Notify()
	<-claiming
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(release)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	left, err := b.Close(ctx)
	<-made
	bl.mu.Lock()
	running := bl.running
	bl.mu.Unlock()
	if err != nil || left.Running != "" || running != "" {
		t.Errorf("closed: %+v, %v; held by %q after; want no hold", left, err, running)
	}
}

// TestClosingWhileAnotherLooksFails: closing while another Bypass of the
// Runner looks at the backlog says it cannot close yet, rather than say what
// waits while that one may change it.
func TestClosingWhileAnotherLooksFails(t *testing.T) {
	rn := newRunner(&knowledge{}, &space{})
	b := &Bypass{Runner: rn, Backlog: &backlog{pending: []string{"W1/c1"}}, NewNodes: 1}
	if !rn.look(nil) {
		t.Fatal("the backlog claimed")
	}
	defer rn.unlook()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := b.Close(ctx); !errors.Is(err, ErrBacklogHeld) {
		t.Errorf("closing while another looks: %v", err)
	}
}

// TestABypassRunGivenAnIDInUseLetsItsBatchWait: a bypass run given an ID a
// run starting in the Runner has, not yet kept, organizes nothing under it:
// its batch waits again and the backlog is held no more, so that run's end
// is never taken for the batch's.
func TestABypassRunGivenAnIDInUseLetsItsBatchWait(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	rn := newRunner(&knowledge{}, &space{})
	if !rn.claim("bypass/1") {
		t.Fatal("bypass/1 claimed")
	}
	defer rn.release("bypass/1")
	b := &Bypass{Runner: rn, Backlog: bl, NewNodes: 1}
	b.Notify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.Wait(ctx)
	if bl.running != "" || len(bl.pending) != 1 || len(bl.done) != 0 {
		t.Errorf("held by %q, waiting %v, done %v; want the batch waiting, no hold", bl.running, bl.pending, bl.done)
	}
}

// TestClosingWaitsForAnotherBypassClaimOutstanding: a claim another Bypass
// of the Runner asked for, cut short and made after all, is ended before
// closing says what waits.
func TestClosingWaitsForAnotherBypassClaimOutstanding(t *testing.T) {
	claiming, release, made := make(chan struct{}), make(chan struct{}), make(chan struct{})
	bl := &backlog{pending: []string{"W1/c1"}}
	bl.onClaim = func() {
		close(claiming)
		<-release
	}
	bl.onTaken = func() { close(made) }
	rn := newRunner(&knowledge{}, &space{})
	rn.CallTimeout = 20 * time.Millisecond
	first := &Bypass{Runner: rn, Backlog: bl, NewNodes: 1}
	first.Notify()
	<-claiming
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first.Wait(ctx) // the claim timed out, and the first stopped looking
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(release)
	}()
	rn.CallTimeout = 0
	other := &Bypass{Runner: rn, Backlog: bl}
	left, err := other.Close(ctx)
	<-made
	bl.mu.Lock()
	running := bl.running
	bl.mu.Unlock()
	if err != nil || left.Running != "" || running != "" {
		t.Errorf("closed: %+v, %v; held by %q after; want no hold", left, err, running)
	}
}

// TestABypassRunGivenAnIDARunTookLetsItsBatchWait: a bypass run given an
// ID that another run took and kept meanwhile organizes nothing under it: its
// batch waits again, rather than be taken for done by that run's end.
func TestABypassRunGivenAnIDARunTookLetsItsBatchWait(t *testing.T) {
	k := &knowledge{}
	bl := &backlog{pending: []string{"W1/c1"}}
	bl.onTaken = func() {
		bl.onTaken = nil
		keepRun(t, k, "bypass/1", scope(item("X/1", "new")))
	}
	b := &Bypass{Runner: newRunner(k, &space{}), Backlog: bl, NewNodes: 1}
	b.Notify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.Wait(ctx)
	if bl.running != "" || len(bl.pending) != 1 || len(bl.done) != 0 {
		t.Errorf("held by %q, waiting %v, done %v; want the batch waiting", bl.running, bl.pending, bl.done)
	}
}

// TestClosingHoldsTheBacklogAsItWaits: closing holds the backlog as it
// waits for claims outstanding, so no other Bypass of the Runner claims it
// meanwhile.
func TestClosingHoldsTheBacklogAsItWaits(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	rn := newRunner(&knowledge{}, &space{})
	rn.claimAsked() // a claim outstanding
	closing := &Bypass{Runner: rn, Backlog: bl}
	closed := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		_, err := closing.Close(ctx)
		closed <- err
	}()
	for {
		// Closing holds the backlog once it waits.
		if !rn.look(nil) {
			break
		}
		rn.unlook()
		select {
		case err := <-closed:
			t.Fatalf("closed before the claim outstanding was answered: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	other := &Bypass{Runner: rn, Backlog: bl, NewNodes: 1}
	other.Notify()
	waitFor(t, other)
	bl.mu.Lock()
	runs := bl.runs
	bl.mu.Unlock()
	if runs != 0 {
		t.Errorf("%d runs claimed as closing waited, want none", runs)
	}
	rn.claimAnswered()
	if err := <-closed; err != nil {
		t.Errorf("closed: %v", err)
	}
	waitFor(t, other) // told once closing was through
}

// TestARunTakenUpOverAnotherBatchIsNotItsEnd: a run left holding the
// backlog whose record is of another batch, its ID taken by another run
// before it was taken up, is not taken for the batch's end: the batch waits
// again.
func TestARunTakenUpOverAnotherBatchIsNotItsEnd(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{}
	bl := &backlog{pending: []string{"W1/c1"}}
	if _, _, err := bl.Claim(ctx, 0); err != nil {
		t.Fatal(err)
	}
	keepRun(t, k, "bypass/1", scope(item("X/1", "new")))
	b := &Bypass{Runner: newRunner(k, &space{}), Backlog: bl}
	b.Notify()
	waitFor(t, b)
	if bl.running != "" || len(bl.pending) != 1 || len(bl.done) != 0 {
		t.Errorf("held by %q, waiting %v, done %v; want the batch waiting", bl.running, bl.pending, bl.done)
	}
}

// TestClosingWaitsForAClaimOnlySoLong: a claim outstanding that is never
// answered fails closing within the Runner's CallTimeout, rather than hold
// it for good.
func TestClosingWaitsForAClaimOnlySoLong(t *testing.T) {
	rn := newRunner(&knowledge{}, &space{})
	rn.CallTimeout = 20 * time.Millisecond
	rn.claimAsked()
	defer rn.claimAnswered()
	b := &Bypass{Runner: rn, Backlog: &backlog{}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := b.Close(ctx); !errors.Is(err, ErrRuntimeTimeout) {
		t.Errorf("closing with a claim never answered: %v", err)
	}
}

// TestClosingEndsAHoldUnderAnIDInUse: a hold left under an ID that a run
// starting in the Runner has is ended before closing says what waits: no
// run of the batch goes on, so the batch waits again.
func TestClosingEndsAHoldUnderAnIDInUse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bl := &backlog{pending: []string{"W1/c1"}}
	if _, _, err := bl.Claim(ctx, 0); err != nil {
		t.Fatal(err)
	}
	rn := newRunner(&knowledge{}, &space{})
	if !rn.claim("bypass/1") {
		t.Fatal("bypass/1 claimed")
	}
	defer rn.release("bypass/1")
	left, err := (&Bypass{Runner: rn, Backlog: bl}).Close(ctx)
	if err != nil || left.Running != "" || left.New != 1 {
		t.Errorf("closed: %+v, %v; want no hold, W1/c1 waiting", left, err)
	}
}

// TestTheBacklogIsHeldApartFromRunIDs: a run of any ID, the backlog's name
// included, keeps no Bypass from looking at the backlog.
func TestTheBacklogIsHeldApartFromRunIDs(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	rn := newRunner(&knowledge{}, &space{})
	if !rn.claim("the backlog") {
		t.Fatal("the backlog claimed")
	}
	defer rn.release("the backlog")
	b := &Bypass{Runner: rn, Backlog: bl, NewNodes: 1}
	b.Notify()
	waitFor(t, b)
	if len(bl.done) != 1 {
		t.Errorf("done %v; want W1/c1, a run named the backlog going on", bl.done)
	}
}

// TestARunOfAnotherBatchIsNotSettledAsTheBatchs: a record of another batch
// kept under the bypass run's ID just as the run starts is not settled as
// the batch's: the batch waits again.
func TestARunOfAnotherBatchIsNotSettledAsTheBatchs(t *testing.T) {
	ctx := context.Background()
	other := &knowledge{}
	keepRun(t, other, "bypass/1", scope(item("X/1", "new")))
	k := &knowledge{}
	loads := 0
	k.onLoad = func() {
		// The second read of the record, as the run starts, finds the
		// other's, kept late.
		if loads++; loads == 2 {
			if k.records == nil {
				k.records = map[string]RunRecord{}
			}
			k.records["bypass/1"] = other.records["bypass/1"]
		}
	}
	bl := &backlog{pending: []string{"W1/c1"}}
	b := &Bypass{Runner: newRunner(k, &space{}), Backlog: bl, NewNodes: 1}
	b.Notify()
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b.Wait(wctx)
	if bl.running != "" || len(bl.pending) != 1 || len(bl.done) != 0 {
		t.Errorf("held by %q, waiting %v, done %v; want the batch waiting", bl.running, bl.pending, bl.done)
	}
}

// TestOnlyBypassStartsBypassRuns: a run is not started, nor taken up from
// another, by a bypass ID: those are Bypass's alone.
func TestOnlyBypassStartsBypassRuns(t *testing.T) {
	rn := newRunner(&knowledge{}, &space{})
	if _, err := rn.Start(context.Background(), BypassRunID(1), scope(item("X/1", "new"))); !errors.Is(err, ErrReservedID) {
		t.Errorf("starting bypass/1: %v", err)
	}
	if _, err := rn.Resume(context.Background(), BypassRunID(2), "r1"); !errors.Is(err, ErrReservedID) {
		t.Errorf("resuming as bypass/2: %v", err)
	}
}

// TestANoticeToAnotherBypassIsLookedAt: a notice to a Bypass while another
// of the Runner looks is taken by it once that one is through, by its own
// triggers, so work due for it meanwhile runs.
func TestANoticeToAnotherBypassIsLookedAt(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	rn := newRunner(&knowledge{}, &space{})
	first := &Bypass{Runner: rn, Backlog: bl, NewNodes: 100}
	other := &Bypass{Runner: rn, Backlog: bl, NewNodes: 2}
	bl.waited = func() {
		bl.waited = nil
		// The first has seen one node waiting, not due; more work is
		// written, and the other is told as the first still looks.
		bl.mu.Lock()
		bl.pending = append(bl.pending, "W1/c2")
		bl.mu.Unlock()
		other.Notify()
		waitFor(t, other)
	}
	first.Notify()
	waitFor(t, first)
	waitFor(t, other)
	if bl.runs != 1 || len(bl.done) != 2 {
		t.Errorf("%d runs, done %v; want the work due for the other run", bl.runs, bl.done)
	}
}

// TestAClaimMadeLateIsTakenUpAtOnce: a claim cut short that is made after
// all, as the next look claims, is taken up then, not left holding the
// backlog until a notice.
func TestAClaimMadeLateIsTakenUpAtOnce(t *testing.T) {
	bl := &backlog{pending: []string{"W1/c1"}}
	bl.onClaim = func() {
		bl.onClaim = nil
		// The claim an earlier look cut short is made now.
		if _, _, err := bl.claim(0); err != nil {
			t.Error(err)
		}
	}
	b := &Bypass{Runner: newRunner(&knowledge{}, &space{}), Backlog: bl, NewNodes: 1}
	b.Notify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.Wait(ctx)
	if bl.running != "" || len(bl.pending) != 1 {
		t.Errorf("held by %q, waiting %v; want the late claim ended, its batch waiting", bl.running, bl.pending)
	}
}
