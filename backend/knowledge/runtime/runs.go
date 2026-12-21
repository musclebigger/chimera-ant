package runtime

import (
	"context"
	"fmt"

	"knowledge/runner"
	"knowledge/semantic"
)

// Semantic Runs' records (#19). Knowledge Runner keeps the record of each run
// in Knowledge Runtime: its ID, state, layers, what each was given and made
// of it, how it ended, what it left and what it used. They are the facts of
// the runs, kept with the semantic layer they organized and read with it; a
// run's changes are in the Semantic Change Log, by its ID. Begin, SaveRun and
// LoadRun are those of runner.Knowledge.

// Begin assigns the next generation of the run with the given ID, greater
// than every one assigned to it before.
func (rt *Runtime) Begin(ctx context.Context, run string) (int64, error) {
	var generation int64
	err := rt.store.Update(ctx, func(tx Tx) (err error) {
		generation, err = tx.NextGeneration(run)
		return err
	})
	return generation, err
}

// SaveRun keeps the run's record if it is newer than the one kept; otherwise
// it fails with an error that wraps runner.ErrStaleRecord.
func (rt *Runtime) SaveRun(ctx context.Context, rec runner.RunRecord) error {
	if rec.ID == "" {
		return fmt.Errorf("%w: a run's record names the run", semantic.ErrInvalid)
	}
	return rt.store.Update(ctx, func(tx Tx) error {
		kept, err := tx.Run(rec.ID)
		switch {
		case IsNotFound(err):
		case err != nil:
			return err
		case !rec.Newer(*kept):
			return fmt.Errorf("runtime: run %s, generation %d revision %d: %w", rec.ID, rec.Generation, rec.Revision, runner.ErrStaleRecord)
		}
		return tx.KeepRun(rec)
	})
}

// LoadRun returns the record kept for the run with the given ID, and whether
// there is one.
func (rt *Runtime) LoadRun(ctx context.Context, id string) (runner.RunRecord, bool, error) {
	var rec *runner.RunRecord
	err := rt.store.View(ctx, func(r Reader) (err error) {
		rec, err = r.Run(id)
		return err
	})
	switch {
	case IsNotFound(err):
		return runner.RunRecord{}, false, nil
	case err != nil:
		return runner.RunRecord{}, false, err
	}
	return *rec, true, nil
}

// Runs returns the records of the runs in a state, or of all if state is
// empty, in the order they started.
func (rt *Runtime) Runs(ctx context.Context, state runner.State) ([]runner.RunRecord, error) {
	var out []runner.RunRecord
	err := rt.store.View(ctx, func(r Reader) error {
		runs, err := r.Runs(state)
		for _, rec := range runs {
			out = append(out, *rec)
		}
		return err
	})
	return out, err
}
