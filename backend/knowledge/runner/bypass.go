package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// Organizing beside the main line (#10). After the first build, the work the
// Workers keep writing, and the changes that call for organizing again
// (evidence no longer valid, a merge taken back, a concept revised, what a
// correction affects: Knowledge Runtime's open rechecks), wait in Knowledge
// Runtime's backlog. Bypass organizes them in Semantic Runs of their own,
// one at a time, when the timer is due, enough new nodes wait, or enough
// changes do; nothing on the main line waits for it.
//
// Each run claims a batch of what waits, at most Batch, which bounds what it
// takes up, not what the agents may read. What a run leaves, as it is forced
// to stop or as it fails, waits again, the tasks it found to do on the way
// with it; only what a run took up and did not leave is processed. Triggers
// met together, or while a run goes on, make one run, and the backlog is
// looked at again once it ends; after a run that failed or got nothing of
// its batch done, only at the next notice, so that such a run is not tried
// again and again at once.
//
// Like every Runner, a Bypass's Runner is the one Runner of its Knowledge
// Runtime: a run found holding the backlog with none going on in it was left
// by a restart.

// Backlogged is what waits in the backlog: new candidates not organized yet,
// changes that call for organizing again, the bypass run holding the
// backlog, if one does, the number the last bypass run was given, when it
// ended, and the current semantic version.
type Backlogged struct {
	New, Changes int
	Running      string
	Runs         int
	Last         time.Time
	Version      string
}

// Backlog is what Bypass needs of Knowledge Runtime.
type Backlog interface {
	// Waiting returns what waits.
	Waiting(ctx context.Context) (Backlogged, error)
	// Claim makes the next run hold the backlog, giving its ID, and takes
	// up to limit of what waits for it, as its first scope; it fails with an
	// error that wraps ErrBacklogHeld while another run holds it.
	Claim(ctx context.Context, limit int) (string, Scope, error)
	// Held returns what run took up and holds.
	Held(ctx context.Context, run string) (Scope, error)
	// Settle ends run's hold: what it left, or all it took if it failed,
	// waits again, and the rest it took is processed; it returns how many
	// of what it took that is.
	Settle(ctx context.Context, run string, left Scope, failed bool) (int, error)
}

// ErrBacklogHeld is wrapped by the error of claiming the backlog another run
// holds.
var ErrBacklogHeld = errors.New("runner: another run holds the backlog")

// BypassRunID names the bypass run numbered n. The IDs are Bypass's alone:
// a run is not started by one but by Bypass, so no other run's record is
// ever taken for a batch's.
func BypassRunID(n int) string { return fmt.Sprintf("bypass/%d", n) }

// ErrReservedID is wrapped by the error of starting a run by an ID only
// Bypass starts runs by.
var ErrReservedID = errors.New("runner: the ID is Bypass's")

func bypassRun(id string) bool { return strings.HasPrefix(id, "bypass/") }

// look makes a Bypass the one of its Runner looking at the backlog, and
// reports whether it is; unlook ends its look. Claiming, running and taking
// up a run left are one Bypass's at a time, so none takes another's claim,
// as it is made, for a hold left. A Bypass asking to look as another does,
// asker, is told once that one is through, to look by its own triggers.
func (rn *Runner) look(asker *Bypass) bool {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if rn.looking {
		if asker != nil && !slices.Contains(rn.askers, asker) {
			rn.askers = append(rn.askers, asker)
		}
		return false
	}
	rn.looking = true
	return true
}

// unlook ends the look, and tells those that asked to look meanwhile.
func (rn *Runner) unlook() {
	rn.mu.Lock()
	askers := rn.askers
	rn.looking, rn.askers = false, nil
	rn.mu.Unlock()
	for _, b := range askers {
		b.Notify()
	}
}

// claimAsked counts a claim of the backlog asked for, and claimAnswered its
// answer.
func (rn *Runner) claimAsked() {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if rn.asked == 0 {
		rn.answered = make(chan struct{})
	}
	rn.asked++
}

func (rn *Runner) claimAnswered() {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if rn.asked--; rn.asked == 0 {
		close(rn.answered)
	}
}

// claimsAnswered returns a channel closed once every claim of the backlog
// asked for is answered.
func (rn *Runner) claimsAnswered() <-chan struct{} {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if rn.asked == 0 {
		none := make(chan struct{})
		close(none)
		return none
	}
	return rn.answered
}

// Bypass organizes what waits in the backlog beside the main line.
type Bypass struct {
	Runner  *Runner
	Backlog Backlog
	// Every is how long after the last bypass run the timer is due, or,
	// before any, after From; NewNodes and Changes, how many new nodes or
	// changes waiting make a run due. A zero sets no such trigger.
	Every    time.Duration
	NewNodes int
	Changes  int
	// Batch is the most one run takes up; 0 sets no limit.
	Batch int
	// From is when organizing beside the main line began, as the first
	// build released the second round; zero means at the first notice.
	From time.Time
	// Now tells the time; nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	going   bool // the loop looking at the backlog goes on
	again   bool // asked to look again while it went on
	closed  bool
	cancel  context.CancelFunc
	done    chan struct{}
	lastErr error
}

// Notify asks Bypass to look at the backlog: new work was written, a change
// was committed, or the timer ticked. It never waits: a run goes on in the
// background, and a notice while one goes on is taken once it ends.
func (b *Bypass) Notify() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if b.From.IsZero() {
		b.From = b.now()
	}
	if b.going {
		b.again = true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.going, b.cancel, b.done = true, cancel, make(chan struct{})
	go b.loop(ctx, b.done)
}

// Watch notifies Bypass as its timer may come due, until ctx is done.
func (b *Bypass) Watch(ctx context.Context) {
	if b.Every <= 0 {
		return
	}
	tick := time.NewTicker(min(b.Every, time.Minute))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			b.Notify()
		}
	}
}

// Wait waits until Bypass looks at the backlog no more, or ctx is done, and
// returns the error the last look ended with, if any.
func (b *Bypass) Wait(ctx context.Context) error {
	b.mu.Lock()
	done, going := b.done, b.going
	b.mu.Unlock()
	if going {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastErr
}

// Close ends bypass organizing as the Evaluation ends: it takes no more
// notices, stops the run going on, whose batch waits again, and returns what
// still waits and the semantic version the delivery is bound to. A hold left
// by the stopping, as by a claim whose answer was lost to it, is ended as its
// run is kept before. Task Agents end the Evaluation; Bypass neither
// lengthens nor ends it.
func (b *Bypass) Close(ctx context.Context) (Backlogged, error) {
	b.mu.Lock()
	b.closed = true
	done, going := b.done, b.going
	if going {
		b.cancel()
	}
	b.mu.Unlock()
	if going {
		select {
		case <-done:
		case <-ctx.Done():
			return Backlogged{}, ctx.Err()
		}
	}
	// Whatever the last look ended with, what is kept now is what counts:
	// held, so that no Bypass of the Runner claims the backlog any more,
	// once every claim cut short is answered, as it may be made all the
	// same.
	if !b.Runner.look(nil) {
		return Backlogged{}, fmt.Errorf("runner: closing while another Bypass of the Runner looks at the backlog: %w", ErrBacklogHeld)
	}
	defer b.Runner.unlook()
	select {
	case <-b.Runner.claimsAnswered():
	case <-ctx.Done():
		return Backlogged{}, ctx.Err()
	case <-time.After(b.Runner.callTimeout()):
		return Backlogged{}, fmt.Errorf("runner: a claim of the backlog is not answered: %w", ErrRuntimeTimeout)
	}
	w, err := b.waiting(ctx)
	if err != nil || w.Running == "" {
		return w, err
	}
	if _, err := b.takeUp(ctx, w.Running); err != nil {
		return Backlogged{}, err
	}
	return b.waiting(ctx)
}

func (b *Bypass) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Bypass) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	for {
		b.mu.Lock()
		b.again = false
		b.mu.Unlock()
		ran, done, err := b.once(ctx)
		b.mu.Lock()
		b.lastErr = err
		// After a run that got nothing done, only a notice after it looks
		// again; with none run, any notice meanwhile.
		if err != nil || b.closed || ran && !done || !ran && !b.again {
			b.going = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
	}
}

// once runs the backlog once if a run is due, and reports whether one ran,
// and whether it got something of its batch done. A run's hold on the
// backlog is ended as the run is kept, not as it stands in memory.
func (b *Bypass) once(ctx context.Context) (ran, done bool, err error) {
	if !b.Runner.look(b) {
		// Another Bypass of the Runner looks at it, and tells this one
		// once it is through.
		return false, false, nil
	}
	defer b.Runner.unlook()
	return b.lookAt(ctx)
}

// lookAt looks at the backlog, as the one of the Runner looking.
func (b *Bypass) lookAt(ctx context.Context) (ran, done bool, err error) {
	w, err := b.waiting(ctx)
	if err != nil {
		return false, false, err
	}
	if w.Running != "" {
		done, err := b.takeUp(ctx, w.Running)
		return true, done, err
	}
	if !b.due(w) {
		return false, false, nil
	}
	id, scope, err := b.claim(ctx)
	if errors.Is(err, ErrBacklogHeld) {
		// Free as it was read, it is held now: by a claim cut short, made
		// after all; it is taken up at once.
		w, err := b.waiting(ctx)
		if err != nil || w.Running == "" {
			return false, false, err
		}
		done, err := b.takeUp(ctx, w.Running)
		return true, done, err
	} else if err != nil {
		return false, false, err
	}
	if !b.Runner.claim(id) {
		// A run starting in the Runner has the ID, not yet kept: nothing is
		// organized under it, and its end is never taken for the batch's.
		_, err := b.settleAs(ctx, id, Scope{}, true)
		return false, false, err
	}
	defer b.Runner.release(id)
	// Claimed, no run starts under the ID in the Runner; one kept under it
	// already is another's, taken meanwhile, and its end is not the batch's.
	if _, kept, err := b.Runner.load(ctx, id); err != nil {
		_, serr := b.settleAs(ctx, id, Scope{}, true)
		return false, false, errors.Join(err, serr)
	} else if kept {
		_, err := b.settleAs(ctx, id, Scope{}, true)
		return false, false, err
	}
	if scope.empty() {
		// What waited was taken up meanwhile.
		_, err := b.settleAs(ctx, id, scope, false)
		return false, false, err
	}
	run, err := b.Runner.claimed(ctx, id, "", scope)
	if err == nil && !ofBatch(run, scope) {
		// A record of another run under the ID came late, as the run
		// started: its end is not the batch's.
		_, err := b.settleAs(ctx, id, Scope{}, true)
		return true, false, err
	}
	if err == nil {
		done, err := b.settle(ctx, run)
		return true, done, err
	}
	reason := Failed
	if ctx.Err() != nil {
		reason = Cancelled
	}
	_, rerr := b.recover(ctx, id, scope, reason, "the run stopped before it was kept: "+err.Error())
	return true, false, errors.Join(err, rerr)
}

// takeUp takes up the run left holding the backlog, as by a restart, and
// reports whether it got something done.
func (b *Bypass) takeUp(ctx context.Context, id string) (bool, error) {
	if !b.Runner.claim(id) {
		// No run of a batch goes on but as a Bypass looks, as this one
		// does: one starting in the Runner under the ID is another's, and
		// the batch waits again.
		_, err := b.settleAs(ctx, id, Scope{}, true)
		return false, err
	}
	defer b.Runner.release(id)
	took, err := b.held(ctx, id)
	if err != nil {
		return false, err
	}
	return b.recover(ctx, id, took, Abandoned, "the run was found holding the backlog, not kept, as by a restart")
}

// recover ends run id's hold on the backlog as the run is kept: as it ended,
// or as abandoned if it was left running; and reports whether it got
// something done. One not kept, which a start of it may yet keep, late, is
// ended for reason over what it took, at a generation of its own, so that is
// stale. Until that is told, the hold is kept, and the run taken up at the
// next notice.
func (b *Bypass) recover(ctx context.Context, id string, took Scope, reason Reason, detail string) (bool, error) {
	fin := context.WithoutCancel(ctx)
	run, ok, err := b.Runner.takeUp(fin, id)
	if err == nil && !ok {
		if took.empty() {
			_, err := b.settleAs(ctx, id, took, true)
			return false, err
		}
		run, err = b.Runner.fenceOff(fin, id, took, reason, detail)
	}
	if err != nil {
		return false, err
	}
	if !ofBatch(run, took) {
		// Kept under the ID, but over another scope: another run took the
		// ID before the batch's ran, and its end is not the batch's.
		_, err := b.settleAs(ctx, id, Scope{}, true)
		return false, err
	}
	return b.settle(ctx, run)
}

// ofBatch reports whether run was given the batch first: the same whole,
// and the same tasks, whatever their causes.
func ofBatch(run *Run, batch Scope) bool {
	layers := run.Layers()
	if len(layers) == 0 {
		return false
	}
	first := layers[0].Scope
	tasks := func(s Scope) map[task]bool {
		out := map[task]bool{}
		for _, it := range s.Items {
			out[taskOf(it)] = true
		}
		return out
	}
	return first.Whole == batch.Whole && maps.Equal(tasks(first), tasks(batch))
}

// settle ends run's hold on the backlog as run ended, and reports whether
// it ended without failing and the backlog processed something it took.
func (b *Bypass) settle(ctx context.Context, run *Run) (bool, error) {
	e := run.Exit()
	failed := slices.Contains([]Reason{Failed, Cancelled, Abandoned}, e.Reason)
	processed, err := b.settleAs(ctx, run.ID(), e.Remaining, failed)
	return !failed && processed > 0, err
}

// The calls to Knowledge Runtime, each within the Runner's CallTimeout; a
// hold is ended even when ctx is done.

func (b *Bypass) waiting(ctx context.Context) (Backlogged, error) {
	return bounded(ctx, b.Runner.callTimeout(), b.Backlog.Waiting)
}

func (b *Bypass) claim(ctx context.Context) (string, Scope, error) {
	type claimed struct {
		id    string
		scope Scope
	}
	b.Runner.claimAsked()
	c, err := bounded(ctx, b.Runner.callTimeout(), func(ctx context.Context) (claimed, error) {
		defer b.Runner.claimAnswered()
		id, scope, err := b.Backlog.Claim(ctx, b.Batch)
		return claimed{id, scope}, err
	})
	return c.id, c.scope, err
}

func (b *Bypass) held(ctx context.Context, id string) (Scope, error) {
	return bounded(ctx, b.Runner.callTimeout(), func(ctx context.Context) (Scope, error) {
		return b.Backlog.Held(ctx, id)
	})
}

func (b *Bypass) settleAs(ctx context.Context, id string, left Scope, failed bool) (int, error) {
	return bounded(context.WithoutCancel(ctx), b.Runner.callTimeout(), func(ctx context.Context) (int, error) {
		return b.Backlog.Settle(ctx, id, left, failed)
	})
}

// due reports whether what waits makes a run due.
func (b *Bypass) due(w Backlogged) bool {
	if w.New+w.Changes == 0 {
		return false
	}
	since := w.Last
	if since.IsZero() {
		b.mu.Lock()
		since = b.From
		b.mu.Unlock()
	}
	return (b.Every > 0 && b.now().Sub(since) >= b.Every) ||
		(b.NewNodes > 0 && w.New >= b.NewNodes) ||
		(b.Changes > 0 && w.Changes >= b.Changes)
}
