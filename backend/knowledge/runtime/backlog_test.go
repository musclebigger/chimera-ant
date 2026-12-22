package runtime_test

import (
	"errors"
	"slices"
	"testing"

	"knowledge/production"
	"knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// settled is the error of settling, whatever it processed.
func settled(_ int, err error) error { return err }

func objects(s runner.Scope) []string {
	var out []string
	for _, it := range s.Items {
		out = append(out, string(it.Object))
	}
	return out
}

// TestTheBacklogTellsWhatWaits: candidates no node was made of wait, until
// a bypass run takes them up; a run holds the backlog alone, takes a batch
// at most, and settling, what it left waits again and the rest is processed.
func TestTheBacklogTellsWhatWaits(t *testing.T) {
	rt := fixture(t)
	w, err := rt.Waiting(ctx)
	if err != nil || w.New != 3 || w.Changes != 0 || w.Running != "" {
		t.Fatalf("waiting %+v, %v", w, err)
	}
	run, scope, err := rt.Claim(ctx, 2)
	must(t, err)
	if got := objects(scope); run != "bypass/1" || !slices.Equal(got, []string{"W1/c1", "W1/c2"}) {
		t.Errorf("%s took %v; want bypass/1", run, got)
	}
	if _, _, err := rt.Claim(ctx, 0); !errors.Is(err, runner.ErrBacklogHeld) {
		t.Errorf("claiming a held backlog: %v", err)
	}
	if _, err := rt.Settle(ctx, "", runner.Scope{}, false); !errors.Is(err, semantic.ErrState) {
		t.Errorf("settling by no run: %v", err)
	}
	if _, err := rt.Settle(ctx, "bypass/2", runner.Scope{}, false); !errors.Is(err, semantic.ErrState) {
		t.Errorf("settling by a run not holding it: %v", err)
	}
	if w, _ := rt.Waiting(ctx); w.New != 1 || w.Running != "bypass/1" || w.Runs != 1 {
		t.Errorf("while bypass/1 goes on %+v", w)
	}
	if n, err := rt.Settle(ctx, "bypass/1", runner.Scope{Items: []runner.Item{{Object: "W1/c2"}}}, false); err != nil || n != 1 {
		t.Errorf("bypass/1, leaving W1/c2, processed %d, %v; want W1/c1", n, err)
	}
	if w, _ := rt.Waiting(ctx); w.New != 2 || w.Running != "" || w.Last.IsZero() {
		t.Errorf("after bypass/1 left W1/c2 %+v", w)
	}
	apply(t, rt, agents, semantic.CreateDomain{ID: "D-geo", Name: "geography"},
		semantic.AddNode{ID: "N3", Domain: "D-geo", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}})
	run, scope, err = rt.Claim(ctx, 0)
	must(t, err)
	if got := objects(scope); run != "bypass/2" || !slices.Equal(got, []string{"W1/c2"}) {
		t.Errorf("%s took %v; want bypass/2, W2/c1 made a node of", run, got)
	}
	must(t, settled(rt.Settle(ctx, "bypass/2", runner.Scope{}, true)))
	if w, _ := rt.Waiting(ctx); w.New != 1 {
		t.Errorf("after bypass/2 failed %+v", w)
	}
}

// TestChangesWaitUntilARunTookThemUp: an open recheck waits, with no new
// node at all, until a bypass run took it up; it does not wait again, open
// as it may stay, until it changes again.
func TestChangesWaitUntilARunTookThemUp(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Restructured, Fields: []string{"merchant"}})
	w, err := rt.Waiting(ctx)
	if err != nil || w.Changes == 0 {
		t.Fatalf("waiting after a source changed %+v, %v", w, err)
	}
	changes := w.Changes
	run, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	verify := 0
	for _, it := range scope.Items {
		if it.Task == "verify" {
			verify++
		}
	}
	if verify != changes {
		t.Errorf("bypass/1 took %+v; want %d to verify", scope.Items, changes)
	}
	must(t, settled(rt.Settle(ctx, run, runner.Scope{}, false)))
	if w, _ := rt.Waiting(ctx); w.Changes != 0 {
		t.Errorf("after bypass/1 took them up %+v", w)
	}
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ef56", Historical: true, Change: semantic.Restructured, Fields: []string{"merchant"}})
	_, again, err := rt.Claim(ctx, 0)
	must(t, err)
	if !slices.ContainsFunc(again.Items, func(it runner.Item) bool { return it.Object == "N2" && slices.Contains(it.Causes, "recheck:node:N2") }) {
		t.Errorf("after the source changed again, bypass/2 took %+v; want N2's recheck again", again.Items)
	}
}

// TestTheBacklogNamesCandidatesApart: candidates are taken up and left by
// the names the first build gives them, told apart whatever their work's
// and their own IDs hold.
func TestTheBacklogNamesCandidatesApart(t *testing.T) {
	rt := fixture(t)
	must(t, rt.WriteWork(ctx, worker1, "a/b", "T3", []production.Candidate{
		{ID: "c", Kind: semantic.Entity, Statement: "one", Fields: []production.Field{field("merchant")}},
	}, accepted("worker-1", "T3")))
	must(t, rt.WriteWork(ctx, worker1, "a", "T4", []production.Candidate{
		{ID: "b/c", Kind: semantic.Entity, Statement: "another", Fields: []production.Field{field("merchant")}},
	}, accepted("worker-1", "T4")))
	ab := string(runtime.CandidateObject(semantic.Source{Work: "a/b", Candidate: "c"}))
	a := string(runtime.CandidateObject(semantic.Source{Work: "a", Candidate: "b/c"}))
	run, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	if got := objects(scope); !slices.Contains(got, ab) || !slices.Contains(got, a) || len(got) != 5 {
		t.Errorf("bypass/1 took %v; want %s and %s among five", got, ab, a)
	}
	must(t, settled(rt.Settle(ctx, run, runner.Scope{Items: []runner.Item{{Object: runner.ObjectID(a)}}}, false)))
	_, scope, err = rt.Claim(ctx, 0)
	must(t, err)
	if got := objects(scope); !slices.Equal(got, []string{a}) {
		t.Errorf("bypass/2 took %v; want only %s, left", got, a)
	}
}

// TestWhatARunLeftWaits: each run is given an ID of its own as it claims
// the backlog; what a run left that it did not take, a task it found to do
// on the way, waits, and the next run takes it up.
func TestWhatARunLeftWaits(t *testing.T) {
	rt := fixture(t)
	run, _, err := rt.Claim(ctx, 1)
	must(t, err)
	classify := runner.Item{Object: "N1", Task: "classify", Causes: []string{"signal:unclassified"}}
	must(t, settled(rt.Settle(ctx, run, runner.Scope{Items: []runner.Item{classify}}, false)))
	if w, _ := rt.Waiting(ctx); w.New != 2 || w.Changes != 1 {
		t.Errorf("after %s left N1 to classify %+v", run, w)
	}
	next, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	if next == run || !slices.ContainsFunc(scope.Items, func(it runner.Item) bool {
		return it.Object == "N1" && it.Task == "classify" && slices.Equal(it.Causes, classify.Causes)
	}) {
		t.Errorf("%s took %+v; want an ID of its own, and N1 to classify for the cause it was left with", next, scope.Items)
	}
	held, err := rt.Held(ctx, next)
	if err != nil || len(held.Items) != len(scope.Items) {
		t.Errorf("%s holds %+v, %v; want what it took, %+v", next, held.Items, err, scope.Items)
	}
	// Left again for another cause, it is to be done for both.
	again := runner.Item{Object: "N1", Task: "classify", Causes: []string{"signal:cross-domain"}}
	must(t, settled(rt.Settle(ctx, next, runner.Scope{Items: []runner.Item{again}}, false)))
	next, scope, err = rt.Claim(ctx, 0)
	must(t, err)
	if !slices.ContainsFunc(scope.Items, func(it runner.Item) bool {
		return it.Object == "N1" && slices.Equal(it.Causes, []string{"signal:unclassified", "signal:cross-domain"})
	}) {
		t.Errorf("%s took %+v; want N1 to classify for both causes it was left with", next, scope.Items)
	}
	must(t, settled(rt.Settle(ctx, next, runner.Scope{}, false)))
	if w, _ := rt.Waiting(ctx); w.New != 0 || w.Changes != 0 {
		t.Errorf("after %s took all up %+v", next, w)
	}
}

// TestWhatAFailedRunTookWaitsWhateverItMade: a candidate a failed run took
// waits again, though the run made a node of it before it failed.
func TestWhatAFailedRunTookWaitsWhateverItMade(t *testing.T) {
	rt := fixture(t)
	run, _, err := rt.Claim(ctx, 1)
	must(t, err)
	apply(t, rt, agents, semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}})
	must(t, settled(rt.Settle(ctx, run, runner.Scope{}, true)))
	_, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	if got := objects(scope); !slices.Contains(got, "W1/c1") {
		t.Errorf("after %s failed, took %v; want W1/c1 again", run, got)
	}
}

// TestAWholeLayerLeftWaits: a run that left the whole layer to verify
// leaves it waiting, and the next run is given it.
func TestAWholeLayerLeftWaits(t *testing.T) {
	rt := fixture(t)
	run, _, err := rt.Claim(ctx, 0)
	must(t, err)
	must(t, settled(rt.Settle(ctx, run, runner.Scope{Whole: true}, false)))
	if w, _ := rt.Waiting(ctx); w.Changes != 1 {
		t.Errorf("after %s left the whole layer %+v", run, w)
	}
	next, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	if !scope.Whole {
		t.Errorf("%s was given %+v; want the whole layer", next, scope)
	}
	if held, err := rt.Held(ctx, next); err != nil || !held.Whole {
		t.Errorf("%s holds %+v, %v; want the whole layer", next, held, err)
	}
	must(t, settled(rt.Settle(ctx, next, runner.Scope{}, false)))
	if w, _ := rt.Waiting(ctx); w.Changes != 0 {
		t.Errorf("after %s verified the whole layer %+v", next, w)
	}
}

// TestARecheckLeftIsToldByWhatItIs: a recheck a run left waits again, told
// by its object and task, whatever causes the run left it with.
func TestARecheckLeftIsToldByWhatItIs(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Restructured, Fields: []string{"merchant"}})
	run, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	var left runner.Scope
	for _, it := range scope.Items {
		if it.Task == "verify" {
			left.Items = append(left.Items, runner.Item{Object: it.Object, Task: it.Task, Causes: []string{"a cause seen later"}})
		}
	}
	if n, err := rt.Settle(ctx, run, left, false); err != nil || n != len(scope.Items)-len(left.Items) {
		t.Errorf("%s, leaving its rechecks, processed %d, %v; want only the rest", run, n, err)
	}
	if w, _ := rt.Waiting(ctx); w.Changes != len(left.Items) {
		t.Errorf("after %s left its rechecks %+v; want them waiting", run, w)
	}
}

// TestABypassRunIsNamedApartFromRunsKept: a bypass run is given an ID no run
// kept has, whoever started that run.
func TestABypassRunIsNamedApartFromRunsKept(t *testing.T) {
	rt := fixture(t)
	gen, err := rt.Begin(ctx, "bypass/1")
	must(t, err)
	must(t, rt.SaveRun(ctx, runner.RunRecord{ID: "bypass/1", Generation: gen, Revision: 1, State: runner.Completed}))
	run, _, err := rt.Claim(ctx, 0)
	must(t, err)
	if run == "bypass/1" {
		t.Errorf("the bypass run named %s, a run kept", run)
	}
}

// TestAFirstRoundsCandidatesWaitForItsBuild: the candidates of the tasks a
// first build waits for are its own to organize, not the backlog's, until
// it released the second round.
func TestAFirstRoundsCandidatesWaitForItsBuild(t *testing.T) {
	rt := fixture(t)
	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E1", Tasks: []string{"T1"}, State: runner.BuildRunning, Revision: 1}))
	if w, _ := rt.Waiting(ctx); w.New != 1 {
		t.Errorf("with E1's first build going on %+v; want only W2's candidate waiting", w)
	}
	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E1", Tasks: []string{"T1"}, State: runner.BuildReady, Revision: 2}))
	if w, _ := rt.Waiting(ctx); w.New != 3 {
		t.Errorf("with E1's first build ready %+v; want all three waiting", w)
	}
}

// TestARecheckAFailedRunTookWaitsWhateverItResolved: a recheck a failed
// run took waits again, though the run resolved it before it failed.
func TestARecheckAFailedRunTookWaitsWhateverItResolved(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Restructured, Fields: []string{"merchant"}})
	run, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	if !slices.ContainsFunc(scope.Items, func(it runner.Item) bool { return it.Object == "N2" && it.Task == "verify" }) {
		t.Fatalf("%s took %+v; want N2 to verify", run, scope.Items)
	}
	apply(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N2", Outcome: semantic.StillHolds})
	must(t, settled(rt.Settle(ctx, run, runner.Scope{}, true)))
	_, again, err := rt.Claim(ctx, 0)
	must(t, err)
	if !slices.ContainsFunc(again.Items, func(it runner.Item) bool { return it.Object == "N2" && it.Task == "verify" }) {
		t.Errorf("after %s failed, took %+v; want N2 to verify again", run, again.Items)
	}
}

// TestATaskLeftWhileItWaitsKeepsItsCauses: a task a run finds and leaves as
// it already waits, not taken by the run, is to be done for the causes it
// waited for and those it is left with now.
func TestATaskLeftWhileItWaitsKeepsItsCauses(t *testing.T) {
	rt := fixture(t)
	run, _, err := rt.Claim(ctx, 1)
	must(t, err)
	must(t, settled(rt.Settle(ctx, run, runner.Scope{Items: []runner.Item{{Object: "N1", Task: "classify", Causes: []string{"signal:unclassified"}}}}, false)))
	run, scope, err := rt.Claim(ctx, 1) // a candidate, not N1
	must(t, err)
	if slices.ContainsFunc(scope.Items, func(it runner.Item) bool { return it.Object == "N1" }) {
		t.Fatalf("%s took %+v; want N1 left waiting", run, scope.Items)
	}
	must(t, settled(rt.Settle(ctx, run, runner.Scope{Items: []runner.Item{{Object: "N1", Task: "classify", Causes: []string{"signal:cross-domain"}}}}, false)))
	_, scope, err = rt.Claim(ctx, 0)
	must(t, err)
	if !slices.ContainsFunc(scope.Items, func(it runner.Item) bool {
		return it.Object == "N1" && slices.Equal(it.Causes, []string{"signal:unclassified", "signal:cross-domain"})
	}) {
		t.Errorf("took %+v; want N1 to classify for both causes", scope.Items)
	}
}
