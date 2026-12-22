package runner

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Runner runs Semantic Runs: it carries out what a Run decides, against
// Knowledge Runtime and the space of Semantic Agents, and keeps the run's
// record after every step. One Runner serves one Knowledge Runtime.
type Runner struct {
	Knowledge Knowledge
	Space     Space
	Budget    Budget
	// Now tells the time; nil means time.Now.
	Now func() time.Time
	// CallTimeout caps how long each call to Knowledge Runtime may take; 0
	// means DefaultCallTimeout. A call that takes longer fails with
	// ErrRuntimeTimeout, even if Knowledge Runtime does not heed its context,
	// so a run never hangs on Knowledge Runtime.
	CallTimeout time.Duration

	mu     sync.Mutex
	active map[string]bool // runs going on in this Runner
	// looking is whether a Bypass of this Runner looks at the backlog;
	// asked counts the claims of the backlog any asked for, not yet
	// answered; answered is closed once none is.
	looking  bool
	askers   []*Bypass // those that asked to look as one looked
	asked    int
	answered chan struct{}
}

// DefaultCallTimeout is the CallTimeout of a Runner that sets none.
const DefaultCallTimeout = 30 * time.Second

// ErrActive is returned for a run that is going on in this Runner already.
var ErrActive = errors.New("runner: the run is going on already")

// ErrRuntimeTimeout is wrapped by the error of a call to Knowledge Runtime
// that did not answer within CallTimeout.
var ErrRuntimeTimeout = errors.New("runner: Knowledge Runtime did not answer in time")

func (rn *Runner) now() time.Time {
	if rn.Now != nil {
		return rn.Now()
	}
	return time.Now()
}

// Start runs the Semantic Run with id over first, until it ends, and returns
// it: how it ended is its Exit. A run that the space or a limit stopped short
// still returns, Forced, with what it had yet to do.
//
// Starting a run is idempotent: a run whose record says it ended is returned
// as it ended, without running again, and a run going on in this Runner is
// refused with ErrActive. A run whose record says it is running, but that is
// not going on here, was left so, as by a restart: it is ended as Abandoned,
// with what it had yet to do, and returned.
//
// Start fails only when the run cannot be started, or its record cannot be
// kept, which leaves the kept record behind the run: the run returned with
// such an error stands as it is in memory, not as it is kept. An ID of
// Bypass's, as BypassRunID names them, is refused with an error that wraps
// ErrReservedID.
//
// Start returns in finite time whatever Knowledge Runtime does: within the
// budget's Duration for the run, then at most two calls' CallTimeout to find
// out what the last layer made take effect and keep how the run ended, even
// when ctx is done.
func (rn *Runner) Start(ctx context.Context, id string, first Scope) (*Run, error) {
	return rn.start(ctx, id, "", first)
}

// Resume starts the run with id to take up what the ended run previous had
// yet to do when it was forced to stop; an ID of Bypass's is refused as by
// Start.
func (rn *Runner) Resume(ctx context.Context, id, previous string) (*Run, error) {
	if bypassRun(id) {
		return nil, fmt.Errorf("runner: run %s: %w", id, ErrReservedID)
	}
	if rn.Knowledge == nil {
		return nil, errors.New("runner: Knowledge is required")
	}
	rec, ok, err := rn.load(ctx, previous)
	switch {
	case err != nil:
		return nil, fmt.Errorf("runner: read run %s: %w", previous, err)
	case !ok:
		return nil, fmt.Errorf("runner: there is no run %s to take up", previous)
	case rec.State == Running:
		return nil, fmt.Errorf("runner: run %s has not ended", previous)
	case rec.Exit.Remaining.empty():
		return nil, fmt.Errorf("runner: run %s left nothing to take up", previous)
	}
	return rn.start(ctx, id, previous, rec.Exit.Remaining)
}

func (rn *Runner) start(ctx context.Context, id, previous string, first Scope) (*Run, error) {
	if bypassRun(id) {
		return nil, fmt.Errorf("runner: run %s: %w", id, ErrReservedID)
	}
	if !rn.claim(id) {
		return nil, fmt.Errorf("runner: run %s: %w", id, ErrActive)
	}
	defer rn.release(id)
	return rn.claimed(ctx, id, previous, first)
}

// claimed starts the run with id, claimed by the caller in this Runner.
func (rn *Runner) claimed(ctx context.Context, id, previous string, first Scope) (*Run, error) {
	if rn.Knowledge == nil || rn.Space == nil {
		return nil, errors.New("runner: Knowledge and Space are required")
	}
	if run, ok, err := rn.takeUp(ctx, id); err != nil || ok {
		return run, err
	}

	version, err := bounded(ctx, rn.callTimeout(), rn.Knowledge.Version)
	if err != nil {
		return nil, fmt.Errorf("runner: read the semantic version: %w", err)
	}
	run, err := NewRun(id, previous, first, version, rn.Budget, rn.now())
	if err != nil {
		return nil, err
	}
	gen, err := rn.begin(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("runner: begin run %s: %w", id, err)
	}
	run.fence(gen)
	if err := rn.save(ctx, run); err != nil {
		return nil, fmt.Errorf("runner: keep run %s: %w", id, err)
	}

	limited, cancel := context.WithTimeoutCause(ctx, rn.Budget.Duration, errOutOfTime)
	defer cancel()
	var saveErr error
	idle := func(ctx context.Context, used Usage) (*Scope, error) {
		out, err := rn.outcome(ctx, run)
		if err != nil {
			return nil, fmt.Errorf("runner: read what layer %d made take effect: %w", len(run.layers), err)
		}
		next, err := run.OnIdle(out, used, rn.now())
		if err != nil {
			return nil, err
		}
		if err := rn.save(ctx, run); err != nil {
			saveErr = fmt.Errorf("runner: keep run %s: %w", id, err)
			return nil, saveErr
		}
		return next, nil
	}
	// The space is given the first layer as the run kept it, its tasks
	// merged: what is organized is what is recorded.
	used, spaceErr := rn.Space.Organize(limited, id, run.layers[0].Scope, rn.Budget.limits(), idle)
	if saveErr != nil {
		return run, saveErr
	}
	if run.State() != Running {
		return run, nil
	}
	reason, detail := interruption(spaceErr, limited, ctx)
	return rn.interrupt(ctx, run, used, reason, detail)
}

// interrupt finds out what the run's current layer made take effect,
// whatever stopped it, and keeps the run as forced. It does so even when ctx
// is done, each call within CallTimeout.
func (rn *Runner) interrupt(ctx context.Context, run *Run, used Usage, reason Reason, detail string) (*Run, error) {
	bg := context.WithoutCancel(ctx)
	out, err := rn.outcome(bg, run)
	if err != nil {
		detail += fmt.Sprintf("; what the layer made take effect is unknown: %v", err)
		out = Outcome{}
	}
	if err := run.Interrupt(out, used, reason, detail, rn.now()); err != nil {
		return run, err
	}
	if err := rn.save(bg, run); err != nil {
		return run, fmt.Errorf("runner: keep run %s: %w", run.ID(), err)
	}
	return run, nil
}

func (rn *Runner) callTimeout() time.Duration {
	if rn.CallTimeout > 0 {
		return rn.CallTimeout
	}
	return DefaultCallTimeout
}

// The calls to Knowledge Runtime, each within CallTimeout.

func (rn *Runner) load(ctx context.Context, id string) (RunRecord, bool, error) {
	type found struct {
		rec RunRecord
		ok  bool
	}
	f, err := bounded(ctx, rn.callTimeout(), func(ctx context.Context) (found, error) {
		rec, ok, err := rn.Knowledge.LoadRun(ctx, id)
		return found{rec, ok}, err
	})
	return f.rec, f.ok, err
}

func (rn *Runner) begin(ctx context.Context, id string) (int64, error) {
	return bounded(ctx, rn.callTimeout(), func(ctx context.Context) (int64, error) {
		return rn.Knowledge.Begin(ctx, id)
	})
}

func (rn *Runner) outcome(ctx context.Context, run *Run) (Outcome, error) {
	id, since := run.ID(), run.since()
	return bounded(ctx, rn.callTimeout(), func(ctx context.Context) (Outcome, error) {
		return rn.Knowledge.Outcome(ctx, id, since)
	})
}

func (rn *Runner) save(ctx context.Context, run *Run) error {
	rec := run.toKeep()
	_, err := bounded(ctx, rn.callTimeout(), func(ctx context.Context) (struct{}, error) {
		return struct{}{}, rn.Knowledge.SaveRun(ctx, rec)
	})
	return err
}

// bounded calls f with a context that ends within limit, and returns when f
// does or the context ends, whichever comes first: a call that does not heed
// its context is left behind, its result dropped.
func bounded[T any](ctx context.Context, limit time.Duration, f func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, limit, ErrRuntimeTimeout)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f(ctx)
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, context.Cause(ctx)
	}
}

// takeUp returns the run with id as it is kept, ended as Abandoned if it was
// left running, and whether it is kept at all; it starts nothing. The caller
// claimed the run in this Runner.
func (rn *Runner) takeUp(ctx context.Context, id string) (*Run, bool, error) {
	rec, ok, err := rn.load(ctx, id)
	if err != nil {
		return nil, false, fmt.Errorf("runner: read run %s: %w", id, err)
	}
	if !ok {
		return nil, false, nil
	}
	run, err := RestoreRun(rec)
	if err != nil {
		return nil, true, fmt.Errorf("runner: run %s: %w", id, err)
	}
	if run.State() == Running {
		// Ending it is an attempt at the run of its own, fencing off
		// whatever the attempt that left it may still write.
		gen, err := rn.begin(ctx, id)
		if err != nil {
			return nil, true, fmt.Errorf("runner: begin run %s: %w", id, err)
		}
		run.fence(gen)
		run, err = rn.interrupt(ctx, run, run.used(), Abandoned, "the run was found left running, as by a restart")
		return run, true, err
	}
	return run, true, nil
}

// fenceOff ends the run with id, claimed and found not kept, forced for
// reason, over first, at a generation of its own: a record of it that a start
// cut short may yet write, late, is stale. It returns the run as kept.
func (rn *Runner) fenceOff(ctx context.Context, id string, first Scope, reason Reason, detail string) (*Run, error) {
	version, err := bounded(ctx, rn.callTimeout(), rn.Knowledge.Version)
	if err != nil {
		return nil, fmt.Errorf("runner: read the semantic version: %w", err)
	}
	run, err := NewRun(id, "", first, version, rn.Budget, rn.now())
	if err != nil {
		return nil, err
	}
	gen, err := rn.begin(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("runner: begin run %s: %w", id, err)
	}
	run.fence(gen)
	return rn.interrupt(ctx, run, Usage{}, reason, detail)
}

func (rn *Runner) claim(id string) bool {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if rn.active[id] {
		return false
	}
	if rn.active == nil {
		rn.active = map[string]bool{}
	}
	rn.active[id] = true
	return true
}

func (rn *Runner) release(id string) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	delete(rn.active, id)
}

var errOutOfTime = errors.New("runner: the run reached its time limit")

// interruption says why the space stopped before the run was over.
func interruption(err error, limited, parent context.Context) (Reason, string) {
	switch {
	case errors.Is(context.Cause(limited), errOutOfTime):
		return OutOfTime, errOutOfTime.Error()
	case parent.Err() != nil:
		return Cancelled, fmt.Sprint(context.Cause(parent))
	case errors.Is(err, ErrRoundsExhausted):
		return OutOfRounds, err.Error()
	case errors.Is(err, ErrTokensExhausted):
		return OutOfTokens, err.Error()
	case err != nil:
		return Failed, err.Error()
	}
	return Failed, "the space concluded before the run was over"
}
