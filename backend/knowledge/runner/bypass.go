package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
// to stop or as it fails, waits again; only what a run took up and did not
// leave is processed. Triggers met together, or while a run goes on, make
// one run, and the backlog is looked at again once it ends; after a run that
// failed, only at the next notice, so that a failing run is not tried again
// and again at once.

// Backlogged is what waits in the backlog: new candidates not organized yet,
// changes that call for organizing again, the bypass run holding the
// backlog, if one does, how many bypass runs there were, when the last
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
	// Claim makes run hold the backlog and takes up to limit of what waits
	// for it, as its first scope; it fails with an error that wraps
	// ErrBacklogHeld while another run holds it.
	Claim(ctx context.Context, run string, limit int) (Scope, error)
	// Settle ends run's hold: what it left, or all it took if it failed,
	// waits again, and the rest it took is processed.
	Settle(ctx context.Context, run string, left Scope, failed bool) error
}

// ErrBacklogHeld is wrapped by the error of claiming the backlog another run
// holds.
var ErrBacklogHeld = errors.New("runner: another run holds the backlog")

// Bypass organizes what waits in the backlog beside the main line.
type Bypass struct {
	Runner  *Runner
	Backlog Backlog
	// Every is how long after the last bypass run the timer is due; NewNodes
	// and Changes, how many new nodes or changes waiting make a run due. A
	// zero sets no such trigger.
	Every    time.Duration
	NewNodes int
	Changes  int
	// Batch is the most one run takes up; 0 sets no limit.
	Batch int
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
// still waits and the semantic version the delivery is bound to. Task Agents
// end the Evaluation; Bypass neither lengthens nor ends it.
func (b *Bypass) Close(ctx context.Context) (Backlogged, error) {
	b.mu.Lock()
	b.closed = true
	if b.going {
		b.cancel()
	}
	b.mu.Unlock()
	if err := b.Wait(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return Backlogged{}, err
	}
	return b.Backlog.Waiting(ctx)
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
		ran, err := b.once(ctx)
		b.mu.Lock()
		b.lastErr = err
		if (!ran && !b.again) || err != nil || b.closed {
			b.going = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
	}
}

// once runs the backlog once if a run is due, and reports whether one ran
// and did not fail.
func (b *Bypass) once(ctx context.Context) (bool, error) {
	w, err := b.Backlog.Waiting(ctx)
	if err != nil {
		return false, err
	}
	if w.Running != "" {
		// Left holding the backlog, as by a restart: the run is taken up,
		// and its hold ended as it ended.
		run, err := b.Runner.Start(ctx, w.Running, Scope{})
		if err != nil {
			// It cannot be taken up, as when it stopped before its record
			// was kept: all it took waits again.
			return false, errors.Join(err, b.Backlog.Settle(context.WithoutCancel(ctx), w.Running, Scope{}, true))
		}
		return b.settle(ctx, run)
	}
	if !b.due(w) {
		return false, nil
	}
	id := fmt.Sprintf("bypass/%d", w.Runs+1)
	scope, err := b.Backlog.Claim(ctx, id, b.Batch)
	if errors.Is(err, ErrBacklogHeld) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if scope.empty() {
		// What waited was taken up meanwhile.
		return false, b.Backlog.Settle(context.WithoutCancel(ctx), id, scope, false)
	}
	run, err := b.Runner.Start(ctx, id, scope)
	if err != nil {
		if run == nil {
			return false, errors.Join(err, b.Backlog.Settle(context.WithoutCancel(ctx), id, scope, true))
		}
		_, serr := b.settle(ctx, run)
		return false, errors.Join(err, serr)
	}
	return b.settle(ctx, run)
}

// settle ends run's hold on the backlog as run ended, and reports whether
// it ended without failing.
func (b *Bypass) settle(ctx context.Context, run *Run) (bool, error) {
	e := run.Exit()
	failed := slices.Contains([]Reason{Failed, Cancelled, Abandoned}, e.Reason)
	return !failed, b.Backlog.Settle(context.WithoutCancel(ctx), run.ID(), e.Remaining, failed)
}

// due reports whether what waits makes a run due.
func (b *Bypass) due(w Backlogged) bool {
	if w.New+w.Changes == 0 {
		return false
	}
	return (b.Every > 0 && b.now().Sub(w.Last) >= b.Every) ||
		(b.NewNodes > 0 && w.New >= b.NewNodes) ||
		(b.Changes > 0 && w.Changes >= b.Changes)
}
