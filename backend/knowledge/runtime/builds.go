package runtime

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"knowledge/runner"
	"knowledge/semantic"
)

// The first build of an Evaluation's semantic layer (#9), as Knowledge
// Runtime keeps it and tells Knowledge Runner's gate what it needs: whether
// the work of the first round's tasks is kept, what the build organizes, and
// whether the layer it left is usable to ask of. LoadBuild, SaveBuild,
// Unkept, FirstScope and Usable are those of runner.Builds.

var _ runner.Builds = (*Runtime)(nil)

// LoadBuild returns the build kept for the Evaluation, and whether there is
// one.
func (rt *Runtime) LoadBuild(ctx context.Context, evaluation string) (runner.Build, bool, error) {
	var b *runner.Build
	err := rt.store.View(ctx, func(r Reader) (err error) {
		b, err = r.Build(evaluation)
		return err
	})
	switch {
	case IsNotFound(err):
		return runner.Build{}, false, nil
	case err != nil:
		return runner.Build{}, false, err
	}
	return *b, true, nil
}

// SaveBuild keeps b if it is the next revision of the build kept, or the
// first of one never kept; otherwise it fails with an error that wraps
// runner.ErrStaleBuild. The first naming a task of another Evaluation's build
// fails with an error that wraps runner.ErrTaskTaken: work is kept by task,
// so the other's work would be taken for its own; a task dropped is still of
// the Evaluation that dispatched it. The first drops no task. A later one
// waits for the tasks the first did, having dropped the same, or, while the
// build waits, drops more (runner.Dropping); any other fails with an error
// that wraps runner.ErrOtherTasks. A build that ended is kept as it ended:
// a later revision of it fails with an error that wraps runner.ErrEnded.
func (rt *Runtime) SaveBuild(ctx context.Context, b runner.Build) error {
	if b.Evaluation == "" {
		return fmt.Errorf("%w: a build names its Evaluation", semantic.ErrInvalid)
	}
	return rt.store.Update(ctx, func(tx Tx) error {
		k, err := tx.Build(b.Evaluation)
		switch {
		case IsNotFound(err):
			if b.Revision != 1 {
				return fmt.Errorf("runtime: build of %s, revision %d of none kept: %w", b.Evaluation, b.Revision, runner.ErrStaleBuild)
			}
			if len(b.Dropped) > 0 {
				return fmt.Errorf("runtime: build of %s: a first round starts with no task dropped: %w", b.Evaluation, runner.ErrOtherTasks)
			}
			if err := ownTasks(tx, b); err != nil {
				return err
			}
		case err != nil:
			return err
		case b.Revision != k.Revision+1:
			return fmt.Errorf("runtime: build of %s, revision %d on %d: %w", b.Evaluation, b.Revision, k.Revision, runner.ErrStaleBuild)
		case k.State == runner.BuildEnded:
			return fmt.Errorf("runtime: build of %s, revision %d: %w", b.Evaluation, b.Revision, runner.ErrEnded)
		case !(slices.Equal(b.Tasks, k.Tasks) && slices.Equal(b.Dropped, k.Dropped)) && !runner.Dropping(*k, b):
			return fmt.Errorf("runtime: build of %s waits for %v, %v dropped, not %v, %v dropped: %w", b.Evaluation, k.Tasks, k.Dropped, b.Tasks, b.Dropped, runner.ErrOtherTasks)
		}
		return tx.KeepBuild(b)
	})
}

// ownTasks fails if a task of b is one another Evaluation's build waits for.
func ownTasks(r Reader, b runner.Build) error {
	for _, task := range b.Tasks {
		switch other, err := r.BuildFor(task); {
		case IsNotFound(err):
		case err != nil:
			return err
		case other != b.Evaluation:
			return fmt.Errorf("runtime: task %s of %s: dispatched in %s: %w", task, b.Evaluation, other, runner.ErrTaskTaken)
		}
	}
	return nil
}

// Unkept returns those of the tasks no accepted work of which is kept: work
// is written only once Task Agents accepted it.
func (rt *Runtime) Unkept(ctx context.Context, tasks []string) ([]string, error) {
	var unkept []string
	err := rt.store.View(ctx, func(r Reader) error {
		for _, task := range tasks {
			works, err := r.WorksFor(task)
			if err != nil {
				return err
			}
			if len(works) == 0 {
				unkept = append(unkept, task)
			}
		}
		return nil
	})
	return unkept, err
}

// CandidateObject names a candidate as an object of a run's scope: its
// work's ID and its own, each escaped as a path segment, joined by a slash, so
// no two candidates are named alike.
func CandidateObject(s semantic.Source) runner.ObjectID {
	return runner.ObjectID(url.PathEscape(s.Work) + "/" + url.PathEscape(s.Candidate))
}

// CandidateSource reads an object as CandidateObject names a candidate, and
// says whether it names one so.
func CandidateSource(o runner.ObjectID) (semantic.Source, bool) {
	work, cand, ok := strings.Cut(string(o), "/")
	if !ok {
		return semantic.Source{}, false
	}
	work, err1 := url.PathUnescape(work)
	cand, err2 := url.PathUnescape(cand)
	return semantic.Source{Work: work, Candidate: cand}, err1 == nil && err2 == nil
}

// FirstScope returns the candidates of the tasks' work, as new.
func (rt *Runtime) FirstScope(ctx context.Context, tasks []string) (runner.Scope, error) {
	var scope runner.Scope
	err := rt.store.View(ctx, func(r Reader) error {
		candidates, err := candidatesOf(r, tasks)
		for _, s := range candidates {
			scope.Items = append(scope.Items, runner.Item{Object: CandidateObject(s), Causes: []string{"new"}})
		}
		return err
	})
	return scope, err
}

// Usable returns the version the run left the semantic layer at, the last it
// committed, "" if none, and what keeps the layer at that version from being
// usable to ask of: a version the run committed, with its Diff; a concept in
// effect; an index organizing the layer; and every candidate of the tasks'
// work made a node of that stands, live or merged into one live. What is referred to holds, as every commit checks it.
// A run that committed nothing is judged on the latest version.
func (rt *Runtime) Usable(ctx context.Context, run string, tasks []string) (string, []string, error) {
	var problems []string
	var candidates []semantic.Source
	at := Latest
	err := rt.store.View(ctx, func(r Reader) error {
		changes, err := r.Changes(ChangeFilter{Run: run})
		if err != nil {
			return err
		}
		if len(changes) == 0 {
			problems = append(problems, "run "+run+" committed no version")
		} else {
			at = changes[len(changes)-1].Version
		}
		candidates, err = candidatesOf(r, tasks)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	err = rt.store.Snapshot(ctx, at, func(snap Snapshot) error {
		concepts, err := live(snap, semantic.KindConcept, snap.Concept, func(c *semantic.Concept) bool { return c.Usable() == nil })
		if err != nil {
			return err
		}
		if !concepts {
			problems = append(problems, "no concept is in effect")
		}
		indexes, err := live(snap, semantic.KindIndex, snap.Index, (*semantic.Index).Live)
		if err != nil {
			return err
		}
		if !indexes {
			problems = append(problems, "no index organizes the semantic layer")
		}
		made := map[semantic.Source]bool{}
		ids, err := snap.IDs(semantic.KindNode)
		if err != nil {
			return err
		}
		for _, id := range ids {
			n, err := snap.Node(id)
			if err != nil {
				return err
			}
			if stands, err := stands(snap, n); err != nil {
				return err
			} else if !stands {
				continue
			}
			for _, s := range n.Sources {
				made[s] = true
			}
		}
		for _, s := range candidates {
			if !made[s] {
				problems = append(problems, fmt.Sprintf("candidate %s of work %s is made no node of", s.Candidate, s.Work))
			}
		}
		return nil
	})
	if err != nil || at == Latest {
		return "", problems, err
	}
	return strconv.FormatInt(int64(at), 10), problems, nil
}

// stands reports whether the node stands at the snapshot: it is live, or
// merged into a node that stands, down the chain. An invalidated node keeps
// what it was merged into, and stands no more.
func stands(snap Snapshot, n *semantic.Node) (bool, error) {
	for seen := map[string]bool{}; n.State == semantic.Merged && !seen[n.ID]; {
		seen[n.ID] = true
		next, err := snap.Node(n.MergedInto)
		if err != nil {
			return false, err
		}
		n = next
	}
	return n.Live(), nil
}

// live reports whether some object of the kind at the snapshot, got by get,
// is as wanted.
func live[T any](snap Snapshot, kind semantic.ObjectKind, get func(string) (T, error), wanted func(T) bool) (bool, error) {
	ids, err := snap.IDs(kind)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		o, err := get(id)
		if err != nil {
			return false, err
		}
		if wanted(o) {
			return true, nil
		}
	}
	return false, nil
}

// candidatesOf returns the candidates of the tasks' work, in order.
func candidatesOf(r Reader, tasks []string) ([]semantic.Source, error) {
	var out []semantic.Source
	for _, task := range tasks {
		works, err := r.WorksFor(task)
		if err != nil {
			return nil, err
		}
		for _, w := range works {
			for _, c := range w.Candidates {
				out = append(out, semantic.Source{Work: w.ID, Candidate: c.ID})
			}
		}
	}
	return out, nil
}
