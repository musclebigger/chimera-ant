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

	mu     sync.Mutex
	active map[string]bool // runs going on in this Runner
}

// ErrActive is returned for a run that is going on in this Runner already.
var ErrActive = errors.New("runner: the run is going on already")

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
// kept, which leaves the kept record behind the run.
func (rn *Runner) Start(ctx context.Context, id string, first Scope) (*Run, error) {
	return rn.start(ctx, id, "", first)
}

// Resume starts the run with id to take up what the ended run previous had
// yet to do when it was forced to stop.
func (rn *Runner) Resume(ctx context.Context, id, previous string) (*Run, error) {
	if rn.Knowledge == nil {
		return nil, errors.New("runner: Knowledge is required")
	}
	rec, ok, err := rn.Knowledge.LoadRun(ctx, previous)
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
	if rn.Knowledge == nil || rn.Space == nil {
		return nil, errors.New("runner: Knowledge and Space are required")
	}
	if !rn.claim(id) {
		return nil, fmt.Errorf("runner: run %s: %w", id, ErrActive)
	}
	defer rn.release(id)

	rec, ok, err := rn.Knowledge.LoadRun(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("runner: read run %s: %w", id, err)
	}
	if ok {
		run, err := RestoreRun(rec)
		if err != nil {
			return nil, fmt.Errorf("runner: run %s: %w", id, err)
		}
		if run.State() == Running {
			return rn.interrupt(ctx, run, run.used(), Abandoned, "the run was found left running, as by a restart")
		}
		return run, nil
	}

	version, err := rn.Knowledge.Version(ctx)
	if err != nil {
		return nil, fmt.Errorf("runner: read the semantic version: %w", err)
	}
	run, err := NewRun(id, previous, first, version, rn.Budget, rn.now())
	if err != nil {
		return nil, err
	}
	if err := rn.Knowledge.SaveRun(ctx, run.Record()); err != nil {
		return nil, fmt.Errorf("runner: keep run %s: %w", id, err)
	}

	limited, cancel := context.WithTimeoutCause(ctx, rn.Budget.Duration, errOutOfTime)
	defer cancel()
	var saveErr error
	idle := func(ctx context.Context, used Usage) (*Scope, error) {
		out, err := rn.Knowledge.Outcome(ctx, id, run.since())
		if err != nil {
			return nil, fmt.Errorf("runner: read what layer %d made take effect: %w", len(run.layers), err)
		}
		next, err := run.OnIdle(out, used, rn.now())
		if err != nil {
			return nil, err
		}
		if err := rn.Knowledge.SaveRun(ctx, run.Record()); err != nil {
			saveErr = fmt.Errorf("runner: keep run %s: %w", id, err)
			return nil, saveErr
		}
		return next, nil
	}
	used, spaceErr := rn.Space.Organize(limited, id, first, rn.Budget.limits(), idle)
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
// whatever stopped it, and keeps the run as forced.
func (rn *Runner) interrupt(ctx context.Context, run *Run, used Usage, reason Reason, detail string) (*Run, error) {
	bg := context.WithoutCancel(ctx)
	out, err := rn.Knowledge.Outcome(bg, run.ID(), run.since())
	if err != nil {
		detail += fmt.Sprintf("; what the layer made take effect is unknown: %v", err)
		out = Outcome{}
	}
	if err := run.Interrupt(out, used, reason, detail, rn.now()); err != nil {
		return run, err
	}
	if err := rn.Knowledge.SaveRun(bg, run.Record()); err != nil {
		return run, fmt.Errorf("runner: keep run %s: %w", run.ID(), err)
	}
	return run, nil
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
