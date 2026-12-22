package runtime

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"knowledge/runner"
	"knowledge/semantic"
)

// The backlog organizing beside the main line works from (#10). What waits
// is told from the semantic layer itself, not queued apart: a candidate of
// the work kept waits until a node is made of it or a bypass run took it up;
// an open recheck (what a changed source, a correction, a revised concept
// affects) waits until a bypass run took it up since it last changed. A run
// holds the backlog while it goes on, one at a time; settling, what it left,
// or all it took if it failed, waits again, and the rest is processed.
// Waiting, Claim and Settle are those of runner.Backlog.

var _ runner.Backlog = (*Runtime)(nil)

// BacklogEntry is what a bypass run did with something of the backlog: a
// candidate, named as CandidateObject names it, or a recheck, by its ID; the
// version it was at when taken up.
type BacklogEntry struct {
	Kind string
	Ref  string
	// Candidate is the candidate a candidate's entry is of.
	Candidate semantic.Source
	State     BacklogState
	Run       string
	At        Version
}

// What can be taken up from the backlog.
const (
	BacklogCandidate = "candidate"
	BacklogRecheck   = "recheck"
)

// BacklogState is what came of something a bypass run took up.
type BacklogState string

const (
	BacklogWaiting    BacklogState = "waiting"
	BacklogProcessing BacklogState = "processing"
	BacklogProcessed  BacklogState = "processed"
)

// Bypassing is who holds the backlog, how many bypass runs there were, and
// when the last ended.
type Bypassing struct {
	Running string
	Runs    int
	Last    time.Time
}

// Waiting returns what waits in the backlog.
func (rt *Runtime) Waiting(ctx context.Context) (runner.Backlogged, error) {
	var out runner.Backlogged
	err := rt.store.View(ctx, func(r Reader) error {
		candidates, err := r.WaitingCandidates(0)
		if err != nil {
			return err
		}
		rechecks, err := waitingRechecks(r, 0)
		if err != nil {
			return err
		}
		b, err := r.Bypassing()
		if err != nil {
			return err
		}
		v, err := r.Version()
		if err != nil {
			return err
		}
		out = runner.Backlogged{New: len(candidates), Changes: len(rechecks), Running: b.Running, Runs: b.Runs, Last: b.Last,
			Version: strconv.FormatInt(int64(v), 10)}
		return nil
	})
	return out, err
}

// Claim makes run hold the backlog and takes up to limit of what waits, 0
// for all: the candidates first, then the rechecks, the objects of which are
// to be verified again.
func (rt *Runtime) Claim(ctx context.Context, run string, limit int) (runner.Scope, error) {
	var scope runner.Scope
	err := rt.store.Update(ctx, func(tx Tx) error {
		b, err := tx.Bypassing()
		if err != nil {
			return err
		}
		if b.Running != "" {
			return fmt.Errorf("runtime: %s, while %s goes on: %w", run, b.Running, runner.ErrBacklogHeld)
		}
		candidates, err := tx.WaitingCandidates(limit)
		if err != nil {
			return err
		}
		v, err := tx.Version()
		if err != nil {
			return err
		}
		for _, c := range candidates {
			object := CandidateObject(c)
			if err := tx.KeepBacklog(BacklogEntry{Kind: BacklogCandidate, Ref: string(object), Candidate: c, State: BacklogProcessing, Run: run, At: v}); err != nil {
				return err
			}
			scope.Items = append(scope.Items, runner.Item{Object: object, Causes: []string{"new"}})
		}
		rest := 0 // all
		if limit > 0 {
			rest = limit - len(candidates)
		}
		if limit == 0 || rest > 0 {
			rechecks, err := waitingRechecks(tx, rest)
			if err != nil {
				return err
			}
			for _, w := range rechecks {
				if err := tx.KeepBacklog(BacklogEntry{Kind: BacklogRecheck, Ref: w.rc.ID, State: BacklogProcessing, Run: run, At: w.at}); err != nil {
					return err
				}
				scope.Items = append(scope.Items, runner.Item{Object: runner.ObjectID(w.rc.Object), Task: "verify", Causes: []string{"recheck:" + w.rc.ID}})
			}
		}
		return tx.SetBypassing(Bypassing{Running: run, Runs: b.Runs + 1, Last: b.Last})
	})
	return scope, err
}

// Settle ends run's hold on the backlog: what it left, or all it took if it
// failed, waits again, and the rest it took is processed.
func (rt *Runtime) Settle(ctx context.Context, run string, left runner.Scope, failed bool) error {
	at := rt.stamp(semantic.Caller{}).At
	return rt.store.Update(ctx, func(tx Tx) error {
		b, err := tx.Bypassing()
		if err != nil {
			return err
		}
		if b.Running != run {
			return fmt.Errorf("%w: %s does not hold the backlog, %q does", semantic.ErrState, run, b.Running)
		}
		claimed, err := tx.Claimed(run)
		if err != nil {
			return err
		}
		for _, e := range claimed {
			e.State = BacklogProcessed
			if failed || slices.ContainsFunc(left.Items, func(it runner.Item) bool { return leaves(it, e) }) {
				e.State, e.Run = BacklogWaiting, ""
			}
			if err := tx.KeepBacklog(e); err != nil {
				return err
			}
		}
		return tx.SetBypassing(Bypassing{Runs: b.Runs, Last: at})
	})
}

// leaves reports whether the item left is the entry taken up.
func leaves(it runner.Item, e BacklogEntry) bool {
	if e.Kind == BacklogCandidate {
		return string(it.Object) == e.Ref
	}
	return slices.Contains(it.Causes, "recheck:"+e.Ref)
}

// waitingRecheck is an open recheck that waits, and the version it last
// changed at.
type waitingRecheck struct {
	rc *semantic.Recheck
	at Version
}

// waitingRechecks returns up to limit, 0 for all, of the open rechecks no
// bypass run took up since they last changed.
func waitingRechecks(r Reader, limit int) ([]waitingRecheck, error) {
	open, err := r.OpenRechecks()
	if err != nil {
		return nil, err
	}
	var out []waitingRecheck
	for _, rc := range open {
		if limit > 0 && len(out) == limit {
			break
		}
		changes, err := r.Changes(ChangeFilter{Kind: semantic.KindRecheck, Object: rc.ID})
		if err != nil {
			return nil, err
		}
		var at Version
		if len(changes) > 0 {
			at = changes[len(changes)-1].Version
		}
		e, ok, err := r.BacklogEntry(BacklogRecheck, rc.ID)
		if err != nil {
			return nil, err
		}
		if ok && (e.State == BacklogProcessing || e.State == BacklogProcessed && e.At >= at) {
			continue
		}
		out = append(out, waitingRecheck{rc: rc, at: at})
	}
	return out, nil
}
