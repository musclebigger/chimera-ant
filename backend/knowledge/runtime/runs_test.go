package runtime_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"knowledge/runner"
)

// TestRunsAreKeptWithTheLayer: Knowledge Runtime keeps each Semantic Run's
// record: a generation greater than every one before, whether saved or not;
// a record not newer than the one kept refused; the runs listed by state, in
// the order they started, after the database is opened again.
func TestRunsAreKeptWithTheLayer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	rt := open(t, path)
	if _, ok, err := rt.LoadRun(ctx, "run-1"); ok || err != nil {
		t.Fatalf("a run never kept: %v, %v", ok, err)
	}
	for want := int64(1); want <= 3; want++ {
		if g, err := rt.Begin(ctx, "run-1"); err != nil || g != want {
			t.Fatalf("generation %d, %v; want %d", g, err, want)
		}
	}
	started := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	first := runner.RunRecord{ID: "run-1", Generation: 3, Revision: 2, Started: started, State: runner.Forced,
		Exit: runner.Exit{State: runner.Forced, Reason: runner.OutOfRounds, Remaining: runner.Scope{Items: []runner.Item{{Object: "N1", Task: "classify"}}}}}
	must(t, rt.SaveRun(ctx, first))
	stale := first
	stale.Revision, stale.State = 1, runner.Running
	if err := rt.SaveRun(ctx, stale); !errors.Is(err, runner.ErrStaleRecord) {
		t.Errorf("an older revision: %v", err)
	}
	older := first
	older.Generation, older.Revision = 2, 9
	if err := rt.SaveRun(ctx, older); !errors.Is(err, runner.ErrStaleRecord) {
		t.Errorf("an older generation: %v", err)
	}
	must(t, rt.SaveRun(ctx, runner.RunRecord{ID: "run-0", Generation: 1, Revision: 1, Started: started.Add(-time.Hour), State: runner.Completed}))
	must(t, rt.SaveRun(ctx, runner.RunRecord{ID: "run-2", Previous: "run-1", Generation: 1, Revision: 1, Started: started.Add(time.Hour), State: runner.Waiting}))
	rt.Close()

	rt = open(t, path)
	if g, err := rt.Begin(ctx, "run-1"); err != nil || g != 4 {
		t.Errorf("the generation after reopening %d, %v", g, err)
	}
	kept, ok, err := rt.LoadRun(ctx, "run-1")
	if err != nil || !ok || kept.Revision != 2 || kept.Exit.Reason != runner.OutOfRounds || len(kept.Exit.Remaining.Items) != 1 {
		t.Errorf("run-1 kept %+v, %v, %v", kept, ok, err)
	}
	ids := func(state runner.State) []string {
		runs, err := rt.Runs(ctx, state)
		must(t, err)
		var out []string
		for _, r := range runs {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(""); len(got) != 3 || got[0] != "run-0" || got[1] != "run-1" || got[2] != "run-2" {
		t.Errorf("runs %v", got)
	}
	if got := ids(runner.Forced); len(got) != 1 || got[0] != "run-1" {
		t.Errorf("runs forced to stop %v", got)
	}
}
