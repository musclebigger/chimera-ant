package sqlite_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"oversight/trace"
	"oversight/trace/sqlite"
)

var ctx = context.Background()

func open(t *testing.T, path string) *sqlite.Store {
	t.Helper()
	s, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// TestEventsAreKeptOnceAndFoundAgain: an event is kept once, whatever time
// zone it came in; another under its ID is refused; events come back by when
// they happened, selected, after the database is opened again; and a given
// correction leads back to what its maker had in view and said.
func TestEventsAreKeptOnceAndFoundAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.db")
	s := open(t, path)
	at := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	looked := trace.Event{ID: "ev-1", Actor: "person-1", Run: "run-1", Plane: trace.KCP, Kind: trace.Investigated,
		Target: trace.Ref{Kind: "diff", ID: "CR-5", Version: 7}, Context: []trace.Ref{{Kind: "evidence", ID: "E2"}}, Reason: trace.Unknown, At: at}
	fixed := trace.Event{ID: "ev-2", Actor: "person-1", Run: "run-1", Plane: trace.KCP, Kind: trace.Corrected,
		Target: trace.Ref{Kind: "node", ID: "N2", Version: 7}, Context: []trace.Ref{{Kind: "diff", ID: "CR-5"}, {Kind: "evidence", ID: "E2"}},
		Reason: trace.Said("two firms of one name"), Result: &trace.Ref{Kind: "correction", ID: "CR-9"}, At: at.Add(time.Minute)}
	run := trace.Event{ID: "ev-3", Actor: "person-2", Run: "run-2", Plane: trace.AgentTrace, Kind: trace.Observed,
		Target: trace.Ref{Kind: "trace", ID: "T-1"}, Reason: trace.Unknown, At: at.Add(-time.Minute)}
	for _, e := range []trace.Event{fixed, looked, run} {
		if added, err := s.Add(ctx, e); err != nil || !added {
			t.Fatalf("%s: %v, %v", e.ID, added, err)
		}
	}
	again := fixed
	again.At = fixed.At.In(time.FixedZone("CST", 8*3600))
	if added, err := s.Add(ctx, again); err != nil || added {
		t.Errorf("the same event again: %v, %v", added, err)
	}
	other := fixed
	other.Reason = trace.Said("something else")
	if _, err := s.Add(ctx, other); !errors.Is(err, trace.ErrConflict) {
		t.Errorf("another event under ev-2: %v", err)
	}
	s.Close()
	s = open(t, path)
	ids := func(f trace.Filter) []string {
		t.Helper()
		events, err := s.Events(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range events {
			out = append(out, e.ID)
		}
		return out
	}
	for name, c := range map[string]struct {
		f    trace.Filter
		want []string
	}{
		"all":        {trace.Filter{}, []string{"ev-3", "ev-1", "ev-2"}},
		"of a run":   {trace.Filter{Run: "run-1"}, []string{"ev-1", "ev-2"}},
		"on a plane": {trace.Filter{Plane: trace.AgentTrace}, []string{"ev-3"}},
		"of a kind":  {trace.Filter{Kind: trace.Corrected}, []string{"ev-2"}},
		"to N2":      {trace.Filter{Target: "N2"}, []string{"ev-2"}},
		"by actor":   {trace.Filter{Actor: "person-2"}, []string{"ev-3"}},
	} {
		if got := ids(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	made, err := s.Events(ctx, trace.Filter{Result: "CR-9"})
	if err != nil || len(made) != 1 || len(made[0].Context) != 2 || made[0].Reason.Text != "two firms of one name" || made[0].Target.Version != 7 {
		t.Errorf("what made CR-9: %+v, %v", made, err)
	}
	missing, err := trace.Unrecorded(ctx, s, []trace.Ref{{Kind: "correction", ID: "CR-9"}, {Kind: "correction", ID: "CR-10"}})
	if err != nil || len(missing) != 1 || missing[0].ID != "CR-10" {
		t.Errorf("unrecorded %v, %v", missing, err)
	}
}

// TestAPathIsAPath: a database at a path that reads as URI syntax, a # or a
// %, or that is not ASCII, is opened there.
func TestAPathIsAPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "工具 a#b %41")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "trace.db")
	s := open(t, path)
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("no database at %s: %v", path, err)
	}
}
