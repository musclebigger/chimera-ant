package runtime_test

import (
	"errors"
	"slices"
	"testing"

	"knowledge/runner"
	"knowledge/semantic"
)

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
	scope, err := rt.Claim(ctx, "bypass/1", 2)
	must(t, err)
	if got := objects(scope); !slices.Equal(got, []string{"W1/c1", "W1/c2"}) {
		t.Errorf("bypass/1 took %v", got)
	}
	if _, err := rt.Claim(ctx, "bypass/2", 0); !errors.Is(err, runner.ErrBacklogHeld) {
		t.Errorf("claiming a held backlog: %v", err)
	}
	if err := rt.Settle(ctx, "bypass/2", runner.Scope{}, false); !errors.Is(err, semantic.ErrState) {
		t.Errorf("settling by a run not holding it: %v", err)
	}
	if w, _ := rt.Waiting(ctx); w.New != 1 || w.Running != "bypass/1" || w.Runs != 1 {
		t.Errorf("while bypass/1 goes on %+v", w)
	}
	must(t, rt.Settle(ctx, "bypass/1", runner.Scope{Items: []runner.Item{{Object: "W1/c2"}}}, false))
	if w, _ := rt.Waiting(ctx); w.New != 2 || w.Running != "" || w.Last.IsZero() {
		t.Errorf("after bypass/1 left W1/c2 %+v", w)
	}
	apply(t, rt, agents, semantic.CreateDomain{ID: "D-geo", Name: "geography"},
		semantic.AddNode{ID: "N3", Domain: "D-geo", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}})
	scope, err = rt.Claim(ctx, "bypass/2", 0)
	must(t, err)
	if got := objects(scope); !slices.Equal(got, []string{"W1/c2"}) {
		t.Errorf("bypass/2 took %v; W2/c1 was made a node of", got)
	}
	must(t, rt.Settle(ctx, "bypass/2", runner.Scope{}, true))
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
	scope, err := rt.Claim(ctx, "bypass/1", 0)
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
	must(t, rt.Settle(ctx, "bypass/1", runner.Scope{}, false))
	if w, _ := rt.Waiting(ctx); w.Changes != 0 {
		t.Errorf("after bypass/1 took them up %+v", w)
	}
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ef56", Historical: true, Change: semantic.Restructured, Fields: []string{"merchant"}})
	again, err := rt.Claim(ctx, "bypass/2", 0)
	must(t, err)
	if !slices.ContainsFunc(again.Items, func(it runner.Item) bool { return it.Object == "N2" && slices.Contains(it.Causes, "recheck:node:N2") }) {
		t.Errorf("after the source changed again, bypass/2 took %+v; want N2's recheck again", again.Items)
	}
}
