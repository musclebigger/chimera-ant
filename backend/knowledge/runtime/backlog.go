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
// affects) waits until a bypass run took it up since it last changed; a
// candidate or a recheck a run took and put back waits, whatever the run
// made of it. The candidates
// of a first round wait only once its first build released the second
// round: until then they are the build's to organize. Only what a run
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
	// Candidate is the candidate a candidate's entry is of; Causes, why a
	// task left is to be done, as the run left it.
	Candidate semantic.Source
	Causes    []string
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
		rechecks, err := r.WaitingRechecks(0)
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
			run = runner.BypassRunID(runs)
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
			rechecks, err := tx.WaitingRechecks(max(rest, 0))
			if err != nil {
				return err
			}
			taken = append(taken, rechecks...)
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
		if run == "" || b.Running != run {
			return fmt.Errorf("%w: %q does not hold the backlog, %q does", semantic.ErrState, run, b.Running)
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
		// What was left and what was taken, by object, and by object and
		// task: a candidate is told by its object, anything else by both.
		type task struct {
			object runner.ObjectID
			task   string
		}
		leftObjects, leftTasks := map[runner.ObjectID]bool{}, map[task][]string{}
		for _, it := range left.Items {
			k := task{it.Object, it.Task}
			leftObjects[it.Object], leftTasks[k] = true, union(leftTasks[k], it.Causes)
		}
		takenCandidates, takenTasks := map[runner.ObjectID]bool{}, map[task]bool{}
		for i, e := range claimed {
			switch e.Kind {
			case BacklogWhole:
			case BacklogCandidate:
				takenCandidates[given[i].Object] = true
			default:
				takenTasks[task{given[i].Object, given[i].Task}] = true
			}
		}
		isLeft := func(i int) bool {
			switch claimed[i].Kind {
			case BacklogWhole:
				return left.Whole
			case BacklogCandidate:
				return leftObjects[given[i].Object]
			}
			_, ok := leftTasks[task{given[i].Object, given[i].Task}]
			return ok
		}
		taken := func(it runner.Item) bool {
			return takenCandidates[it.Object] || takenTasks[task{it.Object, it.Task}]
		}
		for i, e := range claimed {
			e.State = BacklogProcessed
			if failed || isLeft(i) {
				e.State, e.Run = BacklogWaiting, ""
				if e.Kind == BacklogLeft {
					// Left again, it is to be done for the causes it was
					// left with before and those it is left with now.
					e.Causes = union(e.Causes, leftTasks[task{given[i].Object, given[i].Task}])
				}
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
			// One waiting already, not taken by the run, is to be done for
			// the causes it waited for too.
			e := BacklogEntry{Kind: BacklogLeft, Ref: leftRef(it), Causes: leftTasks[task{it.Object, it.Task}], State: BacklogWaiting, At: v}
			switch kept, ok, err := tx.BacklogEntry(e.Kind, e.Ref); {
			case err != nil:
				return err
			case ok && kept.State == BacklogWaiting:
				e.Causes = union(kept.Causes, e.Causes)
			}
			if err := tx.KeepBacklog(e); err != nil {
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
		return runner.Item{Object: runner.ObjectID(it[0]), Task: it[1], Causes: e.Causes}, nil
	}
	return runner.Item{}, fmt.Errorf("runtime: no %q is taken up from the backlog", e.Kind)
}

// union returns a and those of b not in a, in order.
func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// leftRef names a task a run left by its object and task.
func leftRef(it runner.Item) string {
	ref, _ := json.Marshal([2]string{string(it.Object), it.Task})
	return string(ref)
}
