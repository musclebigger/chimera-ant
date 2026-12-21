package runtime_test

import (
	"errors"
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
	problems, err := rt.Usable(ctx, "build-1", []string{"T1", "T2"})
	must(t, err)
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
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
	}})
	must(t, err)
	if problems, err := rt.Usable(ctx, "build-1", []string{"T1", "T2"}); err != nil || len(problems) != 1 || !strings.Contains(problems[0], "W2") {
		t.Errorf("with W2's candidate left out: %v, %v", problems, err)
	}
	if problems, err := rt.Usable(ctx, "build-1", []string{"T1"}); err != nil || len(problems) != 0 {
		t.Errorf("a usable layer: %v, %v", problems, err)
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
