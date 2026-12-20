package runner

import (
	"errors"
	"slices"
	"testing"
	"time"
)

var (
	t0     = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	budget = Budget{Layers: 5, Rounds: 100, Duration: time.Hour, Stall: 2}
)

func item(object string, causes ...string) Item {
	return Item{Object: ObjectID(object), Causes: causes}
}

func todo(object, task string, causes ...string) Item {
	return Item{Object: ObjectID(object), Task: task, Causes: causes}
}

func chg(id, object, digest string) Change {
	return Change{ID: id, Object: ObjectID(object), Kind: "classified", Digest: digest}
}

func scope(items ...Item) Scope { return Scope{Items: items} }

// sameItems reports whether got and want are the same tasks, with the same
// causes, in the same order.
func sameItems(got, want []Item) bool {
	return slices.EqualFunc(got, want, func(a, b Item) bool {
		return a.Object == b.Object && a.Task == b.Task && slices.Equal(a.Causes, b.Causes)
	})
}

func newRun(t *testing.T, first Scope) *Run {
	t.Helper()
	r, err := NewRun("r1", "", first, "v1", budget, t0)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func idle(t *testing.T, r *Run, out Outcome, at time.Duration) *Scope {
	t.Helper()
	next, err := r.OnIdle(out, Usage{}, t0.Add(at))
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestRunCompletesWhenNothingIsLeft(t *testing.T) {
	r := newRun(t, scope(item("n1", "new")))
	if next := idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}}, time.Minute); next != nil {
		t.Fatalf("next = %+v, want the run over", next)
	}
	e := r.Exit()
	if r.State() != Completed || e.State != Completed || e.Version != "v2" || e.Reason != "" {
		t.Fatalf("state %s, exit %+v", r.State(), e)
	}
	l := r.Layers()
	if len(l) != 1 || !l[0].Closed || l[0].Outcome.Version != "v2" {
		t.Fatalf("layers %+v", l)
	}
	if d := l[0].Decision; d.Continue || d.NewChanges != 1 || d.Note == "" {
		t.Errorf("decision %+v", d)
	}
}

func TestRunWaitsOnWhatIsLeftOpen(t *testing.T) {
	r := newRun(t, scope(item("n1", "new")))
	open := []Unresolved{{ID: "u1", Note: "no evidence for the alias"}}
	idle(t, r, Outcome{Version: "v2", Unresolved: open}, time.Minute)
	if e := r.Exit(); r.State() != Waiting || !slices.Equal(e.Unresolved, open) {
		t.Fatalf("state %s, exit %+v", r.State(), e)
	}
}

func TestRunGoesOnWithWhatIsCalledFor(t *testing.T) {
	r := newRun(t, scope(item("n1", "new"), item("n2", "new")))
	next := idle(t, r, Outcome{Version: "v2",
		Changes: []Change{chg("c1", "concept:refund", "a")},
		// n1 for the same cause was given to a layer already; n1 affected by
		// another change is new; n3 is called for twice.
		Impacts:   []Item{item("n1", "new"), todo("n1", "classify", "c1"), todo("n3", "classify", "c1"), todo("n3", "classify", "c1")},
		Signals:   []Item{todo("index:payments", "abstract", "signal:cross-domain:r7")},
		Proposals: []Item{todo("n2", "consolidate", "proposal:p1")},
	}, time.Minute)
	want := []Item{todo("n1", "classify", "c1"), todo("n3", "classify", "c1"),
		todo("index:payments", "abstract", "signal:cross-domain:r7"), todo("n2", "consolidate", "proposal:p1")}
	if next == nil || next.Whole || !sameItems(next.Items, want) {
		t.Fatalf("next = %+v, want %+v", next, want)
	}
	l := r.Layers()
	if len(l) != 2 || l[1].Number != 2 || l[1].Since != "v2" || l[1].Closed || r.since() != "v2" {
		t.Fatalf("layers %+v", l)
	}
	if d := l[0].Decision; !d.Continue || d.Items != 6 || d.Merged != 1 || d.AlreadyOrganized != 1 || d.NewChanges != 1 {
		t.Errorf("decision %+v: want 6 items called for, the second n3 merged, n1 for its first cause left out", d)
	}
	// What a layer was given is not given again.
	if next := idle(t, r, Outcome{Version: "v3", Changes: []Change{chg("c2", "n3", "b")}, Proposals: want}, 2*time.Minute); next != nil {
		t.Fatalf("next = %+v, want the run over", next)
	}
	if r.State() != Completed {
		t.Fatalf("state %s", r.State())
	}
}

func TestRunGivesATaskOnce(t *testing.T) {
	r := newRun(t, scope(item("n1", "new"), item("n2", "new")))
	// Two agents propose relating n2, and a change affects it for the same
	// task: one task, with all three causes.
	next := idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c1", "n1", "a")},
		Impacts:   []Item{todo("n2", "relate", "c1")},
		Proposals: []Item{todo("n2", "relate", "proposal:P1"), todo("n2", "relate", "proposal:P2"), todo("n2", "abstract", "proposal:P2")},
	}, time.Minute)
	want := []Item{todo("n2", "relate", "c1", "proposal:P1", "proposal:P2"), todo("n2", "abstract", "proposal:P2")}
	if next == nil || !sameItems(next.Items, want) {
		t.Fatalf("next = %+v, want %+v", next, want)
	}
	if d := r.Layers()[0].Decision; d.Merged != 2 || d.AlreadyOrganized != 0 {
		t.Errorf("decision %+v: want two merged", d)
	}
}

func TestRunGivesATaskAgainOnlyWhenItsInputChanged(t *testing.T) {
	r := newRun(t, scope(todo("n1", "classify", "c0")))
	next := idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c1", "n1", "a")},
		// Proposed again, and affected again by the change it was given for:
		// its input did not change.
		Proposals: []Item{todo("n1", "classify", "proposal:P3")},
		Impacts:   []Item{todo("n1", "classify", "c0"), todo("n2", "relate", "c1")},
	}, time.Minute)
	if next == nil || !sameItems(next.Items, []Item{todo("n2", "relate", "c1")}) {
		t.Fatalf("next = %+v: n1 was given again with its input unchanged", next)
	}
	if d := r.Layers()[0].Decision; d.AlreadyOrganized != 2 {
		t.Errorf("decision %+v: want n1 left out twice", d)
	}
	// A new change affects n1, and a new signal calls for it: it is given
	// again, for the new causes only.
	next = idle(t, r, Outcome{Version: "v3", Changes: []Change{chg("c5", "concept:refund", "b")},
		Impacts:   []Item{todo("n1", "classify", "c0", "c5")},
		Signals:   []Item{todo("n1", "classify", "signal:unclassified:n1")},
		Proposals: []Item{todo("n2", "relate", "proposal:P4")},
	}, 2*time.Minute)
	if next == nil || !sameItems(next.Items, []Item{todo("n1", "classify", "c5", "signal:unclassified:n1")}) {
		t.Fatalf("next = %+v: want n1 again for its new causes, and n2, proposed again, left out", next)
	}
}

func TestNewRunGivesEachTaskOnce(t *testing.T) {
	r := newRun(t, scope(todo("n1", "classify", "c1"), todo("n2", "relate", "c1"), todo("n1", "classify", "c2", "c1")))
	if got := r.Layers()[0].Scope.Items; !sameItems(got, []Item{todo("n1", "classify", "c1", "c2"), todo("n2", "relate", "c1")}) {
		t.Fatalf("the first layer was given %+v", got)
	}
}

func TestRunKeepsEverySourceOfATaskGivenAgain(t *testing.T) {
	r := newRun(t, scope(todo("n1", "classify", "c0")))
	// A new change gives n1 again; an agent proposing it in the same layer is
	// one of its sources too.
	next := idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c5", "concept:refund", "a")},
		Proposals: []Item{todo("n1", "classify", "proposal:P9")},
		Impacts:   []Item{todo("n1", "classify", "c5")},
	}, time.Minute)
	if next == nil || !sameItems(next.Items, []Item{todo("n1", "classify", "c5", "proposal:P9")}) {
		t.Fatalf("next = %+v, want n1 with both its new sources", next)
	}
	if d := r.Layers()[0].Decision; d.Merged != 1 || d.AlreadyOrganized != 0 {
		t.Errorf("decision %+v", d)
	}
}

func TestNewerOrdersTheRecordsOfARun(t *testing.T) {
	rec := func(gen int64, rev int) RunRecord { return RunRecord{ID: "r1", Generation: gen, Revision: rev} }
	for _, c := range []struct {
		rec, kept RunRecord
		newer     bool
	}{
		{rec(1, 2), rec(1, 1), true},
		{rec(1, 1), rec(1, 1), false},
		{rec(1, 1), rec(1, 2), false},
		{rec(2, 1), rec(1, 9), true},
		{rec(1, 9), rec(2, 1), false},
	} {
		if got := c.rec.Newer(c.kept); got != c.newer {
			t.Errorf("%d/%d newer than %d/%d: %v", c.rec.Generation, c.rec.Revision, c.kept.Generation, c.kept.Revision, got)
		}
	}
	// Each record a run gives to keep is newer than the one before, and a run
	// taken up from its record goes on from there.
	r := newRun(t, scope(item("n1", "new")))
	first := r.toKeep()
	second := r.toKeep()
	again, err := RestoreRun(second)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Newer(first) || !again.toKeep().Newer(second) {
		t.Error("records given to keep are not newer one after another")
	}
}

func TestRunOrganizesWhatACorrectionAffects(t *testing.T) {
	r := newRun(t, scope(item("n1", "new")))
	// A person corrected n4's concept while the run went on: the correction
	// is among the layer's changes, and what it affects goes to the next layer.
	correction := Change{ID: "c7", Object: "n4", Kind: "corrected", Digest: "concept:chargeback"}
	next := idle(t, r, Outcome{Version: "v2", Changes: []Change{correction}, Impacts: []Item{todo("n4", "classify", "c7"), todo("n5", "relate", "c7")}}, time.Minute)
	if next == nil || !sameItems(next.Items, []Item{todo("n4", "classify", "c7"), todo("n5", "relate", "c7")}) {
		t.Fatalf("next = %+v", next)
	}
}

func TestRunWidensWhenAsked(t *testing.T) {
	r := newRun(t, scope(item("n1", "new")))
	next := idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c1", "ontology", "a")}, Widen: true}, time.Minute)
	if next == nil || !next.Whole {
		t.Fatalf("next = %+v, want all of the semantic layer", next)
	}
}

func TestRunIsForcedWithoutProgress(t *testing.T) {
	r := newRun(t, scope(item("n1", "new")))
	// A merge and its undoing, over and over: new causes keep calling for
	// n1, but the changes are the ones made before.
	merge, undo := chg("c1", "n1", "merged"), chg("c2", "n1", "apart")
	idle(t, r, Outcome{Version: "v2", Changes: []Change{merge}, Impacts: []Item{item("n1", "c1")}}, time.Minute)
	idle(t, r, Outcome{Version: "v3", Changes: []Change{undo}, Impacts: []Item{item("n1", "c2")}}, 2*time.Minute)
	if r.State() != Running {
		t.Fatalf("state %s after two layers of progress", r.State())
	}
	idle(t, r, Outcome{Version: "v4", Changes: []Change{chg("c3", "n1", "merged")}, Impacts: []Item{item("n1", "c3")}}, 3*time.Minute)
	if r.State() != Running {
		t.Fatalf("state %s after one layer without progress", r.State())
	}
	next := idle(t, r, Outcome{Version: "v5", Changes: []Change{chg("c4", "n1", "apart")}, Impacts: []Item{item("n1", "c4")}}, 4*time.Minute)
	e := r.Exit()
	if next != nil || r.State() != Forced || e.Reason != NoProgress || e.Version != "v5" {
		t.Fatalf("next %+v, state %s, exit %+v", next, r.State(), e)
	}
	if !sameItems(e.Remaining.Items, []Item{item("n1", "c4")}) {
		t.Errorf("remaining %+v: want what was left to organize", e.Remaining)
	}
	if d := r.Layers()[3].Decision; d.Continue || d.RepeatedChanges != 1 || d.NewChanges != 0 {
		t.Errorf("decision %+v", d)
	}
}

func TestRunIsForcedAtItsLimits(t *testing.T) {
	t.Run("layers", func(t *testing.T) {
		r, err := NewRun("r1", "", scope(item("n0", "new")), "v1", Budget{Layers: 2, Rounds: 10, Duration: time.Hour, Stall: 5}, t0)
		if err != nil {
			t.Fatal(err)
		}
		idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c1", "n0", "a")}, Impacts: []Item{item("n1", "c1")}}, time.Minute)
		idle(t, r, Outcome{Version: "v3", Changes: []Change{chg("c2", "n1", "a")}, Impacts: []Item{item("n2", "c2")}}, 2*time.Minute)
		e := r.Exit()
		if r.State() != Forced || e.Reason != OutOfLayers || !sameItems(e.Remaining.Items, []Item{item("n2", "c2")}) {
			t.Fatalf("state %s, exit %+v", r.State(), e)
		}
	})
	t.Run("time", func(t *testing.T) {
		r := newRun(t, scope(item("n0", "new")))
		idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c1", "n0", "a")}, Impacts: []Item{item("n1", "c1")}}, budget.Duration)
		if e := r.Exit(); r.State() != Forced || e.Reason != OutOfTime {
			t.Fatalf("state %s, exit %+v", r.State(), e)
		}
	})
	t.Run("tokens", func(t *testing.T) {
		b := budget
		b.Tokens = 50000
		r, err := NewRun("r1", "", scope(item("n0", "new")), "v1", b, t0)
		if err != nil {
			t.Fatal(err)
		}
		out := Outcome{Version: "v2", Changes: []Change{chg("c1", "n0", "a")}, Impacts: []Item{item("n1", "c1")}}
		if next, _ := r.OnIdle(out, Usage{Rounds: 4, Tokens: 49999}, t0.Add(time.Minute)); next == nil {
			t.Fatalf("stopped below the limit: %+v", r.Exit())
		}
		out = Outcome{Version: "v3", Changes: []Change{chg("c2", "n1", "a")}, Impacts: []Item{item("n2", "c2")}}
		r.OnIdle(out, Usage{Rounds: 9, Tokens: 50000}, t0.Add(2*time.Minute))
		e := r.Exit()
		if r.State() != Forced || e.Reason != OutOfTokens || e.Used != (Usage{Rounds: 9, Tokens: 50000}) {
			t.Fatalf("state %s, exit %+v", r.State(), e)
		}
		if l := r.Layers(); l[0].Used.Tokens != 49999 || l[1].Used.Tokens != 50000 {
			t.Errorf("the layers' usage %+v, %+v", l[0].Used, l[1].Used)
		}
	})
	t.Run("no token limit", func(t *testing.T) {
		r := newRun(t, scope(item("n0", "new")))
		r.OnIdle(Outcome{Version: "v2", Changes: []Change{chg("c1", "n0", "a")}, Impacts: []Item{item("n1", "c1")}}, Usage{Tokens: 1 << 40}, t0.Add(time.Minute))
		if r.State() != Running {
			t.Fatalf("a budget without a token limit stopped for tokens: %+v", r.Exit())
		}
	})
	t.Run("a run with nothing left ends normally at its limit", func(t *testing.T) {
		r := newRun(t, scope(item("n0", "new")))
		idle(t, r, Outcome{Version: "v2"}, budget.Duration)
		if r.State() != Completed {
			t.Fatalf("state %s", r.State())
		}
	})
}

func TestRunIsInterrupted(t *testing.T) {
	r := newRun(t, scope(item("n1", "new"), item("n2", "new")))
	out := Outcome{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}, Impacts: []Item{item("n2", "new"), item("n3", "c1")},
		Proposals: []Item{todo("n2", "relate", "p1")}, Unresolved: []Unresolved{{ID: "u1"}}}
	if err := r.Interrupt(out, Usage{Rounds: 40, Tokens: 9000}, OutOfRounds, "40 rounds", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	e := r.Exit()
	if r.State() != Forced || e.Reason != OutOfRounds || e.Detail != "40 rounds" || e.Version != "v2" || len(e.Unresolved) != 1 || e.Used.Rounds != 40 {
		t.Fatalf("state %s, exit %+v", r.State(), e)
	}
	// What the layer was given and what it called for, each once.
	want := []Item{item("n1", "new"), item("n2", "new"), item("n3", "c1"), todo("n2", "relate", "p1")}
	if !sameItems(e.Remaining.Items, want) {
		t.Errorf("remaining %+v, want %+v", e.Remaining.Items, want)
	}
	if l := r.Layers()[0]; !l.Closed || l.Decision.Note != "40 rounds" {
		t.Errorf("interrupted layer %+v", l)
	}
}

func TestRunRefusesWhatItsStateDoesNotAllow(t *testing.T) {
	r := newRun(t, scope(item("n1", "new")))
	if err := r.Interrupt(Outcome{}, Usage{}, NoProgress, "", t0); err == nil {
		t.Error("a run was interrupted for lack of progress, which only layers can show")
	}
	idle(t, r, Outcome{Version: "v2"}, time.Minute)
	if _, err := r.OnIdle(Outcome{}, Usage{}, t0); !errors.Is(err, ErrNotRunning) {
		t.Errorf("OnIdle on an ended run: %v", err)
	}
	if err := r.Interrupt(Outcome{}, Usage{}, Failed, "", t0); !errors.Is(err, ErrNotRunning) {
		t.Errorf("Interrupt on an ended run: %v", err)
	}
	if e := r.Exit(); e.State != Completed {
		t.Errorf("the exit changed: %+v", e)
	}
}

func TestNewRunChecksItsInput(t *testing.T) {
	for name, try := range map[string]func() (*Run, error){
		"no ID":         func() (*Run, error) { return NewRun("", "", scope(item("n1", "new")), "v1", budget, t0) },
		"after itself":  func() (*Run, error) { return NewRun("r1", "r1", scope(item("n1", "new")), "v1", budget, t0) },
		"nothing to do": func() (*Run, error) { return NewRun("r1", "", Scope{}, "v1", budget, t0) },
		"no layer limit": func() (*Run, error) {
			return NewRun("r1", "", scope(item("n1", "new")), "v1", Budget{Rounds: 1, Duration: 1, Stall: 1}, t0)
		},
		"negative tokens": func() (*Run, error) {
			return NewRun("r1", "", scope(item("n1", "new")), "v1", Budget{Layers: 1, Rounds: 1, Duration: 1, Stall: 1, Tokens: -1}, t0)
		},
	} {
		if _, err := try(); err == nil {
			t.Errorf("%s: a run started", name)
		}
	}
	r, err := NewRun("r1", "", Scope{Whole: true}, "", budget, t0)
	if err != nil {
		t.Fatal(err)
	}
	idle(t, r, Outcome{}, time.Minute)
	if e := r.Exit(); e.Version != "" || r.State() != Completed {
		t.Errorf("a run over an empty semantic layer: state %s, exit %+v", r.State(), e)
	}
}

func TestRunIsTakenUpFromItsRecord(t *testing.T) {
	r, err := NewRun("r2", "r1", scope(item("n1", "new")), "v1", budget, t0)
	if err != nil {
		t.Fatal(err)
	}
	idle(t, r, Outcome{Version: "v2", Changes: []Change{chg("c1", "n1", "a")}, Impacts: []Item{item("n2", "c1")}}, time.Minute)
	again, err := RestoreRun(r.Record())
	if err != nil {
		t.Fatal(err)
	}
	if again.ID() != "r2" || again.Previous() != "r1" || again.State() != Running || again.since() != "v2" || len(again.Layers()) != 2 {
		t.Fatalf("restored %+v", again.Record())
	}
	// It remembers what was organized and what was changed: n1 for its
	// first cause is not given again, and the same change makes no progress.
	next := idle(t, again, Outcome{Version: "v3", Changes: []Change{chg("c9", "n1", "a")},
		Impacts: []Item{item("n1", "new"), item("n2", "c1"), item("n4", "c9")}}, 2*time.Minute)
	if next == nil || !sameItems(next.Items, []Item{item("n4", "c9")}) {
		t.Fatalf("next %+v", next)
	}
	if again.Record().Stalled != 1 {
		t.Errorf("stalled %d: the repeated change counted as progress", again.Record().Stalled)
	}

	for name, rec := range map[string]RunRecord{
		"no ID":          {Budget: budget, State: Running, Layers: []Layer{{}}},
		"no layer":       {ID: "r", Budget: budget, State: Running},
		"closed running": {ID: "r", Budget: budget, State: Running, Layers: []Layer{{Closed: true}}},
		"exit disagrees": {ID: "r", Budget: budget, State: Completed, Layers: []Layer{{Closed: true}}, Exit: Exit{State: Waiting}},
		"unknown state":  {ID: "r", Budget: budget, State: "paused", Layers: []Layer{{}}},
		"bad budget":     {ID: "r", State: Running, Layers: []Layer{{}}},
	} {
		if _, err := RestoreRun(rec); err == nil {
			t.Errorf("%s: restored", name)
		}
	}
}
