package runtime

import (
	"context"
	"encoding/json"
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
// affects) waits until a bypass run took it up since it last changed; one a
// run took and put back waits, whatever the run made of it. Only what a run
// left of what it found to do on the way, a task no candidate or recheck
// stands for, or the whole layer to verify, is kept apart, and waits as
// left. A run holds the
// backlog while it goes on, one at a time; settling, what it left, or all it
// took if it failed, waits again, and the rest is processed. Waiting, Claim,
// Held and Settle are those of runner.Backlog.

var _ runner.Backlog = (*Runtime)(nil)

// BacklogEntry is what a bypass run did with something of the backlog: a
// candidate, named as CandidateObject names it; a recheck, by its ID; a
// task a run left, by its object and task; or the whole layer a run left;
// the version it was at when taken up.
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
	BacklogLeft      = "left"
	BacklogWhole     = "whole"
)

// BacklogState is what came of something a bypass run took up.
type BacklogState string

const (
	BacklogWaiting    BacklogState = "waiting"
	BacklogProcessing BacklogState = "processing"
	BacklogProcessed  BacklogState = "processed"
)

// Bypassing is who holds the backlog, the number the last bypass run was
// given, and when it ended.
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
		left, err := r.WaitingLeft(0)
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
		out = runner.Backlogged{New: len(candidates), Changes: len(rechecks) + len(left), Running: b.Running, Runs: b.Runs, Last: b.Last,
			Version: strconv.FormatInt(int64(v), 10)}
		return nil
	})
	return out, err
}

// Claim makes the next bypass run, bypass/<n>, hold the backlog, and takes
// up to limit of what waits, 0 for all: the candidates first, then the
// rechecks, the objects of which are to be verified again, then what runs
// left. The run's ID is given in the same transaction, one no run kept has,
// so no two runs share one.
func (rt *Runtime) Claim(ctx context.Context, limit int) (string, runner.Scope, error) {
	var run string
	var scope runner.Scope
	err := rt.store.Update(ctx, func(tx Tx) error {
		b, err := tx.Bypassing()
		if err != nil {
			return err
		}
		if b.Running != "" {
			return fmt.Errorf("runtime: while %s goes on: %w", b.Running, runner.ErrBacklogHeld)
		}
		// The next ID no run kept has: a run may be started by any ID.
		runs := b.Runs + 1
		for ; ; runs++ {
			run = fmt.Sprintf("bypass/%d", runs)
			if _, err := tx.Run(run); IsNotFound(err) {
				break
			} else if err != nil {
				return err
			}
		}
		v, err := tx.Version()
		if err != nil {
			return err
		}
		var taken []BacklogEntry
		candidates, err := tx.WaitingCandidates(limit)
		if err != nil {
			return err
		}
		for _, c := range candidates {
			taken = append(taken, BacklogEntry{Kind: BacklogCandidate, Ref: string(CandidateObject(c)), Candidate: c, At: v})
		}
		if rest := limit - len(taken); limit == 0 || rest > 0 {
			rechecks, err := waitingRechecks(tx, max(rest, 0))
			if err != nil {
				return err
			}
			for _, w := range rechecks {
				taken = append(taken, BacklogEntry{Kind: BacklogRecheck, Ref: w.rc.ID, At: w.at})
			}
		}
		if rest := limit - len(taken); limit == 0 || rest > 0 {
			left, err := tx.WaitingLeft(max(rest, 0))
			if err != nil {
				return err
			}
			for _, e := range left {
				e.At = v
				taken = append(taken, e)
			}
		}
		for _, e := range taken {
			e.State, e.Run = BacklogProcessing, run
			if err := tx.KeepBacklog(e); err != nil {
				return err
			}
			if err := give(tx, &scope, e); err != nil {
				return err
			}
		}
		return tx.SetBypassing(Bypassing{Running: run, Runs: runs, Last: b.Last})
	})
	return run, scope, err
}

// Held returns what run took up and holds, as it was given it.
func (rt *Runtime) Held(ctx context.Context, run string) (runner.Scope, error) {
	var scope runner.Scope
	err := rt.store.View(ctx, func(r Reader) error {
		claimed, err := r.Claimed(run)
		if err != nil {
			return err
		}
		for _, e := range claimed {
			if err := give(r, &scope, e); err != nil {
				return err
			}
		}
		return nil
	})
	return scope, err
}

// Settle ends run's hold on the backlog: what it left, or all it took if it
// failed, waits again, and the rest it took is processed; it returns how
// many of what it took that is. What it left that it did not take, a task it
// found to do on the way, or the whole layer, waits as left.
func (rt *Runtime) Settle(ctx context.Context, run string, left runner.Scope, failed bool) (int, error) {
	at := rt.stamp(semantic.Caller{}).At
	processed := 0
	err := rt.store.Update(ctx, func(tx Tx) error {
		processed = 0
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
		// Each entry as the run was given it, to tell it among what the
		// run left.
		given := make([]runner.Item, len(claimed))
		for i, e := range claimed {
			if e.Kind == BacklogWhole {
				continue
			}
			if given[i], err = itemOf(tx, e); err != nil {
				return err
			}
		}
		isLeft := func(i int) bool {
			if claimed[i].Kind == BacklogWhole {
				return left.Whole
			}
			return slices.ContainsFunc(left.Items, func(it runner.Item) bool { return leaves(it, claimed[i].Kind, given[i]) })
		}
		taken := func(it runner.Item) bool {
			for i, e := range claimed {
				if e.Kind != BacklogWhole && leaves(it, e.Kind, given[i]) {
					return true
				}
			}
			return false
		}
		for i, e := range claimed {
			e.State = BacklogProcessed
			if failed || isLeft(i) {
				e.State, e.Run = BacklogWaiting, ""
			} else {
				processed++
			}
			if err := tx.KeepBacklog(e); err != nil {
				return err
			}
		}
		v, err := tx.Version()
		if err != nil {
			return err
		}
		for _, it := range left.Items {
			if taken(it) {
				continue
			}
			if err := tx.KeepBacklog(BacklogEntry{Kind: BacklogLeft, Ref: leftRef(it), State: BacklogWaiting, At: v}); err != nil {
				return err
			}
		}
		if left.Whole && !slices.ContainsFunc(claimed, func(e BacklogEntry) bool { return e.Kind == BacklogWhole }) {
			if err := tx.KeepBacklog(BacklogEntry{Kind: BacklogWhole, Ref: BacklogWhole, State: BacklogWaiting, At: v}); err != nil {
				return err
			}
		}
		return tx.SetBypassing(Bypassing{Runs: b.Runs, Last: at})
	})
	return processed, err
}

// give gives scope what a run is given for an entry taken up: the whole
// layer, or an item.
func give(r Reader, scope *runner.Scope, e BacklogEntry) error {
	if e.Kind == BacklogWhole {
		scope.Whole = true
		return nil
	}
	it, err := itemOf(r, e)
	scope.Items = append(scope.Items, it)
	return err
}

// itemOf returns the item a run is given for an entry taken up.
func itemOf(r Reader, e BacklogEntry) (runner.Item, error) {
	switch e.Kind {
	case BacklogCandidate:
		return runner.Item{Object: CandidateObject(e.Candidate), Causes: []string{"new"}}, nil
	case BacklogRecheck:
		rc, err := r.Recheck(e.Ref)
		if err != nil {
			return runner.Item{}, err
		}
		return runner.Item{Object: runner.ObjectID(rc.Object), Task: "verify", Causes: []string{"recheck:" + rc.ID}}, nil
	case BacklogLeft:
		var it [2]string
		if err := json.Unmarshal([]byte(e.Ref), &it); err != nil {
			return runner.Item{}, fmt.Errorf("runtime: left %s: %w", e.Ref, err)
		}
		return runner.Item{Object: runner.ObjectID(it[0]), Task: it[1], Causes: []string{"left"}}, nil
	}
	return runner.Item{}, fmt.Errorf("runtime: no %q is taken up from the backlog", e.Kind)
}

// leftRef names a task a run left by its object and task.
func leftRef(it runner.Item) string {
	ref, _ := json.Marshal([2]string{string(it.Object), it.Task})
	return string(ref)
}

// leaves reports whether the item left is an entry of the kind taken up, as
// the run was given it: a candidate by its object, whatever was done with
// it; a recheck or a task left by its object and task, whatever causes it is
// left with.
func leaves(it runner.Item, kind string, given runner.Item) bool {
	if kind == BacklogCandidate {
		return it.Object == given.Object
	}
	return it.Object == given.Object && it.Task == given.Task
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
