package runtime_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// TestTheFirstBuildIsToldWhatItNeeds: Knowledge Runtime tells the gate which
// of the first round's tasks have no work kept, what the build organizes,
// and what keeps the layer a run left from being usable; and keeps the build,
// revision after revision, refusing one made on a revision not the latest.
func TestTheFirstBuildIsToldWhatItNeeds(t *testing.T) {
	rt := fixture(t)
	unkept, err := rt.Unkept(ctx, []string{"T1", "T2", "T3"})
	if err != nil || !slices.Equal(unkept, []string{"T3"}) {
		t.Errorf("tasks with no work kept %v, %v", unkept, err)
	}
	scope, err := rt.FirstScope(ctx, []string{"T1", "T2"})
	must(t, err)
	var objects []string
	for _, it := range scope.Items {
		objects = append(objects, string(it.Object))
	}
	if !slices.Equal(objects, []string{"W1/c1", "W1/c2", "W2/c1"}) {
		t.Errorf("the first build organizes %v", objects)
	}
	version, problems, err := rt.Usable(ctx, "build-1", []string{"T1", "T2"})
	must(t, err)
	if version != "" {
		t.Errorf("a run that committed nothing left the layer at %q", version)
	}
	for _, want := range []string{"committed no version", "no concept", "no index", "c1 of work W2"} {
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) }) {
			t.Errorf("an unorganized layer: %v; want %q among them", problems, want)
		}
	}

	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "build-1", Key: "build", Base: current(t, rt), Reason: "the first build", Ops: []semantic.Op{
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
	}})
	must(t, err)
	built := current(t, rt)
	// What another run makes later is not of the layer the build left.
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "later", Key: "later", Base: built, Reason: "an index", Ops: []semantic.Op{
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Belles_cookbook_store", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
	}})
	must(t, err)
	if version, problems, err := rt.Usable(ctx, "build-1", []string{"T1", "T2"}); err != nil || version != fmt.Sprint(built) || len(problems) != 2 ||
		!strings.Contains(problems[0], "no index") || !strings.Contains(problems[1], "W2") {
		t.Errorf("the layer build-1 left, at %q: %v, %v; want it at %d, with no index and W2's candidate left out", version, problems, err, built)
	}
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "build-1", Key: "index", Base: current(t, rt), Reason: "an index of its own", Ops: []semantic.Op{
		semantic.CreateIndex{ID: "X2", Domain: "D-pay", Scope: "payments"},
	}})
	must(t, err)
	if version, problems, err := rt.Usable(ctx, "build-1", []string{"T1"}); err != nil || version != fmt.Sprint(current(t, rt)) || len(problems) != 0 {
		t.Errorf("a usable layer, at %q: %v, %v", version, problems, err)
	}

	// A candidate is organized while a node made of it stands, itself or
	// the node it is merged into.
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "build-1", Key: "invalidate", Base: current(t, rt), Reason: "not so", Ops: []semantic.Op{
		semantic.Invalidate{Kind: semantic.KindNode, ID: "N2", Reason: "not so"},
	}})
	must(t, err)
	if _, problems, err := rt.Usable(ctx, "build-1", []string{"T1"}); err != nil || len(problems) != 1 || !strings.Contains(problems[0], "c2 of work W1") {
		t.Errorf("with the node made of W1's c2 invalidated: %v, %v", problems, err)
	}
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "build-1", Key: "merge", Base: current(t, rt), Reason: "one merchant", Ops: []semantic.Op{
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.MergeNodes{Into: "N1", Nodes: []string{"N4"}},
	}})
	must(t, err)
	if _, problems, err := rt.Usable(ctx, "build-1", []string{"T1"}); err != nil || len(problems) != 0 {
		t.Errorf("with W1's c2 made a node merged into N1: %v, %v", problems, err)
	}
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "build-1", Key: "invalidate merged", Base: current(t, rt), Reason: "not so", Ops: []semantic.Op{
		semantic.Invalidate{Kind: semantic.KindNode, ID: "N4", Reason: "not so"},
	}})
	must(t, err)
	if _, problems, err := rt.Usable(ctx, "build-1", []string{"T1"}); err != nil || len(problems) != 1 || !strings.Contains(problems[0], "c2 of work W1") {
		t.Errorf("with N4, merged into N1, invalidated: %v, %v", problems, err)
	}

	if _, ok, err := rt.LoadBuild(ctx, "E1"); ok || err != nil {
		t.Fatalf("a build never kept: %v, %v", ok, err)
	}
	b := runner.Build{Evaluation: "E1", Tasks: []string{"T1"}, State: runner.BuildWaiting, Revision: 1}
	must(t, rt.SaveBuild(ctx, b))
	if err := rt.SaveBuild(ctx, b); !errors.Is(err, runner.ErrStaleBuild) {
		t.Errorf("the same revision again: %v", err)
	}
	b.State, b.Revision = runner.BuildRunning, 2
	must(t, rt.SaveBuild(ctx, b))
	if kept, ok, err := rt.LoadBuild(ctx, "E1"); err != nil || !ok || kept.State != runner.BuildRunning || kept.Revision != 2 {
		t.Errorf("kept %+v, %v, %v", kept, ok, err)
	}
}

// TestAnEndedBuildLeavesWhatItDidNotOrganizeBesideTheMainLine: on a real
// database, a first build whose attempt organized part of its first round
// and failed holds the round's work back until the Evaluation is ended; then
// what the attempt did not organize waits for a bypass run, what it did stays
// as it is, and however the layer comes along, the build stays ended: the
// second round is not released, and no revision is kept of it again.
func TestAnEndedBuildLeavesWhatItDidNotOrganizeBesideTheMainLine(t *testing.T) {
	rt := fixture(t) // T1's W1 holds c1 and c2; T2's W2, c1
	g := &runner.Gate{Runner: &runner.Runner{}, Builds: rt}
	dispatched, err := g.Dispatched(ctx, "E1", []string{"T1"})
	must(t, err)
	// The first attempt organizes W1's c1, then fails.
	attempt := dispatched
	attempt.State, attempt.Attempt, attempt.Run, attempt.Revision = runner.BuildRunning, 1, "first-build/E1/1", 2
	must(t, rt.SaveBuild(ctx, attempt))
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: attempt.Run, Key: "part", Base: current(t, rt), Reason: "part of the first build", Ops: []semantic.Op{
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
	}})
	must(t, err)
	failed := attempt
	failed.State, failed.Problems, failed.Revision = runner.BuildFailed, []string{"no concept is in effect"}, 3
	must(t, rt.SaveBuild(ctx, failed))
	if w, err := rt.Waiting(ctx); err != nil || w.New != 1 {
		t.Fatalf("waiting while the failed build holds T1: %+v, %v; want W2's c1 alone", w, err)
	}

	ended, err := g.Ended(ctx, "E1")
	if err != nil || ended.State != runner.BuildEnded || ended.Attempt != 1 || !slices.Equal(ended.Problems, failed.Problems) || ended.Revision != 4 {
		t.Fatalf("ending the build: %+v, %v", ended, err)
	}
	if kept, _, err := rt.LoadBuild(ctx, "E1"); err != nil || kept.State != runner.BuildEnded || kept.Run != failed.Run {
		t.Errorf("the build kept: %+v, %v", kept, err)
	}
	run, scope, err := rt.Claim(ctx, 0)
	must(t, err)
	if got := objects(scope); !slices.Equal(got, []string{"W1/c2", "W2/c1"}) {
		t.Fatalf("a bypass run took %v; want what the attempt did not organize, W1's c2, with W2's c1", got)
	}
	// The bypass run organizes them, enough for a layer to be usable.
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Run: run, Key: "bypass", Base: current(t, rt), Reason: "beside the main line", Ops: []semantic.Op{
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
	}})
	must(t, err)
	must(t, settled(rt.Settle(ctx, run, runner.Scope{}, false)))
	if w, err := rt.Waiting(ctx); err != nil || w.New != 0 {
		t.Errorf("waiting once organized: %+v, %v", w, err)
	}
	for name, got := range map[string]func() (runner.Build, error){
		"advanced":    func() (runner.Build, error) { return g.Advance(ctx, "E1") },
		"tried again": func() (runner.Build, error) { return g.Retry(ctx, ended, 0) },
		"ended again": func() (runner.Build, error) { return g.Ended(ctx, "E1") },
	} {
		if b, err := got(); err != nil || b.State != runner.BuildEnded || b.Released() || b.Revision != ended.Revision {
			t.Errorf("the ended build %s: %+v, %v", name, b, err)
		}
	}
	later := ended
	later.State, later.Revision = runner.BuildRunning, ended.Revision+1
	if err := rt.SaveBuild(ctx, later); !errors.Is(err, runner.ErrEnded) {
		t.Errorf("a revision of an ended build: %v", err)
	}
}

// TestACandidateIsNamedApartFromEveryOther: a candidate named as an object
// of a run's scope is told apart from every other, whatever its work's and
// its own IDs hold.
func TestACandidateIsNamedApartFromEveryOther(t *testing.T) {
	if got := runtime.CandidateObject(semantic.Source{Work: "W1", Candidate: "c1"}); got != "W1/c1" {
		t.Errorf("W1's c1 named %q", got)
	}
	a := runtime.CandidateObject(semantic.Source{Work: "a/b", Candidate: "c"})
	b := runtime.CandidateObject(semantic.Source{Work: "a", Candidate: "b/c"})
	if a == b {
		t.Errorf("a/b's c and a's b/c both named %q", a)
	}
}

// TestATaskIsOfOneFirstRound: a task the first round of one Evaluation
// dispatched is of no other's: work is kept by task, so another's build would
// take it for its own. A build waits for the tasks it was first kept with,
// revision after revision, or, while it waits, for fewer, those dropped,
// which stay its own; it starts with none dropped.
func TestATaskIsOfOneFirstRound(t *testing.T) {
	rt := fixture(t)
	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E1", Tasks: []string{"T1", "T2"}, State: runner.BuildWaiting, Revision: 1}))
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E2", Tasks: []string{"T2", "T3"}, State: runner.BuildWaiting, Revision: 1}); !errors.Is(err, runner.ErrTaskTaken) {
		t.Errorf("E2 dispatching T2, E1's: %v", err)
	}
	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E2", Tasks: []string{"T3"}, State: runner.BuildWaiting, Revision: 1}))
	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E1", Tasks: []string{"T1", "T2"}, State: runner.BuildRunning, Revision: 2}))
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E2", Tasks: []string{"T2", "T3"}, State: runner.BuildRunning, Revision: 2}); !errors.Is(err, runner.ErrOtherTasks) {
		t.Errorf("E2's build taking T2, E1's, in a later revision: %v", err)
	}

	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E3", Tasks: []string{"T4", "T5"}, State: runner.BuildWaiting, Revision: 1}))
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E3", Tasks: []string{"T4", "T6"}, State: runner.BuildWaiting, Revision: 2}); !errors.Is(err, runner.ErrOtherTasks) {
		t.Errorf("E3 trading T5 for T6: %v", err)
	}
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E3", Tasks: []string{"T4"}, State: runner.BuildWaiting, Revision: 2}); !errors.Is(err, runner.ErrOtherTasks) {
		t.Errorf("E3 waiting for T4 alone, T5 neither waited for nor dropped: %v", err)
	}
	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E3", Tasks: []string{"T4"}, Dropped: []string{"T5"}, State: runner.BuildWaiting, Revision: 2}))
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E4", Tasks: []string{"T5"}, State: runner.BuildWaiting, Revision: 1}); !errors.Is(err, runner.ErrTaskTaken) {
		t.Errorf("E4 dispatching T5, which E3 dispatched and dropped: %v", err)
	}
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E3", Tasks: []string{"T4"}, State: runner.BuildWaiting, Revision: 3}); !errors.Is(err, runner.ErrOtherTasks) {
		t.Errorf("E3 forgetting T5 was dropped: %v", err)
	}
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E5", Tasks: []string{"T7"}, Dropped: []string{"T8"}, State: runner.BuildWaiting, Revision: 1}); !errors.Is(err, runner.ErrOtherTasks) {
		t.Errorf("a first round starting with a task dropped: %v", err)
	}
	must(t, rt.SaveBuild(ctx, runner.Build{Evaluation: "E3", Tasks: []string{"T4"}, Dropped: []string{"T5"}, State: runner.BuildRunning, Revision: 3}))
	if err := rt.SaveBuild(ctx, runner.Build{Evaluation: "E3", Tasks: nil, Dropped: []string{"T4", "T5"}, State: runner.BuildRunning, Revision: 4}); !errors.Is(err, runner.ErrOtherTasks) {
		t.Errorf("dropping a task of a build that started: %v", err)
	}
}
