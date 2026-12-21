package runtime

import (
	"context"
	"fmt"
	"slices"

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
// runner.ErrStaleBuild.
func (rt *Runtime) SaveBuild(ctx context.Context, b runner.Build) error {
	if b.Evaluation == "" {
		return fmt.Errorf("%w: a build names its Evaluation", semantic.ErrInvalid)
	}
	return rt.store.Update(ctx, func(tx Tx) error {
		kept := 0
		switch k, err := tx.Build(b.Evaluation); {
		case IsNotFound(err):
		case err != nil:
			return err
		default:
			kept = k.Revision
		}
		if b.Revision != kept+1 {
			return fmt.Errorf("runtime: build of %s, revision %d on %d: %w", b.Evaluation, b.Revision, kept, runner.ErrStaleBuild)
		}
		return tx.KeepBuild(b)
	})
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

// FirstScope returns the candidates of the tasks' work, each named
// work/candidate, as new.
func (rt *Runtime) FirstScope(ctx context.Context, tasks []string) (runner.Scope, error) {
	var scope runner.Scope
	err := rt.store.View(ctx, func(r Reader) error {
		return eachCandidate(r, tasks, func(s semantic.Source) error {
			scope.Items = append(scope.Items, runner.Item{Object: runner.ObjectID(s.Work + "/" + s.Candidate), Causes: []string{"new"}})
			return nil
		})
	})
	return scope, err
}

// Usable returns what keeps the semantic layer the run left from being usable
// to ask of: an ontology in effect, every candidate of the tasks' work made a
// node of, an index organizing the layer, and a version the run committed,
// with its Diff. What is referred to holds, as every commit checks it.
func (rt *Runtime) Usable(ctx context.Context, run string, tasks []string) ([]string, error) {
	var problems []string
	ontology, err := rt.Ontology(ctx, Latest)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(ontology.Concepts, func(c *semantic.Concept) bool { return c.Usable() == nil }) {
		problems = append(problems, "no concept is in effect")
	}
	err = rt.store.View(ctx, func(r Reader) error {
		changes, err := r.Changes(ChangeFilter{Run: run})
		if err != nil {
			return err
		}
		if len(changes) == 0 {
			problems = append(problems, "run "+run+" committed no version")
		}
		indexes, err := r.FindIndexes("", "")
		if err != nil {
			return err
		}
		if len(indexes) == 0 {
			problems = append(problems, "no index organizes the semantic layer")
		}
		return eachCandidate(r, tasks, func(s semantic.Source) error {
			made, err := r.Organized(s)
			if err == nil && !made {
				problems = append(problems, fmt.Sprintf("candidate %s of work %s is made no node of", s.Candidate, s.Work))
			}
			return err
		})
	})
	return problems, err
}

// eachCandidate calls f with each candidate of the tasks' work.
func eachCandidate(r Reader, tasks []string, f func(semantic.Source) error) error {
	for _, task := range tasks {
		works, err := r.WorksFor(task)
		if err != nil {
			return err
		}
		for _, w := range works {
			for _, c := range w.Candidates {
				if err := f(semantic.Source{Work: w.ID, Candidate: c.ID}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
