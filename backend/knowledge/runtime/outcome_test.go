package runtime_test

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// inRun submits ops as a change request of run, which must take effect, and
// returns the IDs of the changes it made, as Outcome names them.
func inRun(t *testing.T, rt *runtime.Runtime, run string, ops ...semantic.Op) []string {
	t.Helper()
	rc, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: run, Key: fmt.Sprintf("K%d", keys.Add(1)), Base: current(t, rt), Ops: ops})
	must(t, err)
	if rc.Request.Status != runtime.Committed {
		t.Fatalf("%v: %s", ops, rc.Request.Status)
	}
	return changeIDs(rc.Changes)
}

func changeIDs(cs []runtime.Change) []string {
	var out []string
	for _, c := range cs {
		out = append(out, "change:"+strconv.FormatInt(c.ID, 10))
	}
	return out
}

func version(t *testing.T, rt *runtime.Runtime) string {
	t.Helper()
	v, err := rt.Version(ctx)
	must(t, err)
	return v
}

func outcome(t *testing.T, rt *runtime.Runtime, run, since string) runner.Outcome {
	t.Helper()
	out, err := rt.Outcome(ctx, run, since)
	must(t, err)
	return out
}

// has reports whether items hold the task on the object, caused by cause.
func has(items []runner.Item, object, task, cause string) bool {
	return slices.ContainsFunc(items, func(i runner.Item) bool {
		return string(i.Object) == object && i.Task == task && slices.Contains(i.Causes, cause)
	})
}

// TestTheVersionIsTheLatestCommitted: the version is the latest a request
// committed, in decimal.
func TestTheVersionIsTheLatestCommitted(t *testing.T) {
	rt := layered(t)
	if got, want := version(t, rt), strconv.FormatInt(int64(current(t, rt)), 10); got != want {
		t.Errorf("version %q, want %q", got, want)
	}
	inRun(t, rt, "run-1", semantic.CreateDomain{ID: "D-x", Name: "x"})
	if got, want := version(t, rt), strconv.FormatInt(int64(current(t, rt)), 10); got != want {
		t.Errorf("after a commit, version %q, want %q", got, want)
	}
}

// TestAnOutcomeHoldsTheRunsChangesAndPeoplesCorrections: the changes after
// the version are the run's and people's corrections, not another run's;
// each named by its ID, of its kind, with its digest; and the outcome is at
// the latest version.
func TestAnOutcomeHoldsTheRunsChangesAndPeoplesCorrections(t *testing.T) {
	rt := layered(t)
	since := version(t, rt)
	mine := inRun(t, rt, "run-1", semantic.CreateDomain{ID: "D-x", Name: "x"})
	inRun(t, rt, "run-2", semantic.CreateDomain{ID: "D-y", Name: "y"})
	rc, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsClassification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N2"}},
		"N2 is about a merchant", semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"})
	must(t, err)
	corrected := changeIDs(rc.Changes)

	out := outcome(t, rt, "run-1", since)
	var got []string
	for _, c := range out.Changes {
		got = append(got, c.ID)
		if c.Digest == "" || !strings.Contains(c.Kind, ".") {
			t.Errorf("change %+v: want its kind as <object>.<change> and its digest", c)
		}
	}
	if want := slices.Concat(mine, corrected); !slices.Equal(got, want) {
		t.Errorf("changes %v, want the run's and the correction's %v, not run-2's", got, want)
	}
	if c := out.Changes[0]; c.Object != "D-x" || c.Kind != "domain.created" {
		t.Errorf("first change %+v: want D-x created", c)
	}
	if out.Version != version(t, rt) {
		t.Errorf("outcome at %s, want the latest %s", out.Version, version(t, rt))
	}
	if again := outcome(t, rt, "run-1", out.Version); len(again.Changes) != 0 {
		t.Errorf("since the latest, changes %+v", again.Changes)
	}
	if out.Widen || len(out.Proposals) != 0 {
		t.Errorf("widen %v, proposals %+v: nothing calls for them yet", out.Widen, out.Proposals)
	}
}

// TestAnOutcomeSaysWhatTheChangesCallFor: a recheck a change opens is to be
// verified again; a concept taking effect calls for the unclassified nodes
// to be classified; nodes merged call for the relations of the node they are
// merged into to be looked at again. Each is caused by its change.
func TestAnOutcomeSaysWhatTheChangesCallFor(t *testing.T) {
	rt := layered(t)
	since := version(t, rt)
	rechecked := inRun(t, rt, "run-1", semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	concept := inRun(t, rt, "run-1", semantic.DefineConcept{ID: "C-gym", Domain: "D-pay", Name: "gym", Definition: "a fitness club"})
	merged := inRun(t, rt, "run-1", semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	// Made and merged by one request: logged as made, merged already.
	madeMerged := inRun(t, rt, "run-1",
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments, again", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.MergeNodes{Into: "N2", Nodes: []string{"N9"}})

	out := outcome(t, rt, "run-1", since)
	open := rechecks(t, rt)
	if len(open) == 0 {
		t.Fatal("the source update opened no recheck")
	}
	for _, id := range sortedKeys(open) {
		r := open[id]
		if !slices.ContainsFunc(out.Impacts, func(i runner.Item) bool {
			return string(i.Object) == r.Object && i.Task == "verify" && len(i.Causes) == 1 && slices.Contains(rechecked, i.Causes[0])
		}) {
			t.Errorf("recheck %s of %s is not to be verified, caused by its change: %+v", id, r.Object, out.Impacts)
		}
	}
	for _, n := range []string{"N1", "N2", "N5", "S1"} { // unclassified, in effect
		if !has(out.Impacts, n, "classify", concept[0]) {
			t.Errorf("%s is not to be classified once C-gym took effect: %+v", n, out.Impacts)
		}
	}
	if has(out.Impacts, "N3", "classify", concept[0]) {
		t.Errorf("N3, merged, is to be classified: %+v", out.Impacts)
	}
	if !slices.ContainsFunc(merged, func(c string) bool { return has(out.Impacts, "N1", "relate", c) }) {
		t.Errorf("N1's relations are not to be looked at again once N3 was merged into it: %+v", out.Impacts)
	}
	if !slices.ContainsFunc(madeMerged, func(c string) bool { return has(out.Impacts, "N2", "relate", c) }) {
		t.Errorf("N2's relations are not to be looked at again once N9, made by the same request, was merged into it: %+v", out.Impacts)
	}
	if slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return i.Task == "relate" && i.Object != "N1" && i.Object != "N2" }) {
		t.Errorf("relations to look at again of nodes nothing was merged into: %+v", out.Impacts)
	}
}

// TestAnOutcomeSaysWhatTheStateOfTheLayerCallsFor: nodes left unclassified
// while concepts exist, nodes no index organizes, relations between nodes of
// two concepts, and the objects open items are about, but rules, each named
// by the state raising it.
func TestAnOutcomeSaysWhatTheStateOfTheLayerCallsFor(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.DefineConcept{ID: "C-fact", Domain: "D-pay", Name: "count", Definition: "a counted fact"},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.ClassifyNode{Node: "N2", Concept: "C-fact"},
		semantic.Relate{ID: "R3", Type: "RT-about", From: "N2", To: "N1"},
		// No longer in effect, and so calling for nothing: a node merged, an
		// index and a relation invalidated.
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments, again", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.MergeNodes{Into: "N2", Nodes: []string{"N9"}},
		semantic.CreateIndex{ID: "X2", Domain: "D-pay", Scope: "counts"},
		semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N2"}},
		semantic.Relate{ID: "R4", Type: "RT-about", From: "N1", To: "N2"})
	apply(t, rt, agents,
		semantic.Invalidate{Kind: semantic.KindIndex, ID: "X2", Reason: "not needed"},
		semantic.Invalidate{Kind: semantic.KindRelation, ID: "R4", Reason: "not so"})
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}}, "two merchants",
		semantic.SetRule{ID: "RULE-1", Statement: "N1 and N2 are two things", Scope: semantic.RuleScope{Domain: "D-pay"}, Apart: []string{"N1", "N2"}})
	must(t, err)
	apply(t, rt, agents,
		semantic.RaiseUnresolved{ID: "U1", Index: "X1", Kind: semantic.DuplicateCandidates,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}, {Kind: semantic.KindRule, ID: "RULE-1"}}, Note: "N1 and N3 may be one"})
	out := outcome(t, rt, "run-1", version(t, rt))

	if !has(out.Signals, "index:unclassified", "classify", "signal:unclassified:N3,N5,S1") {
		t.Errorf("unclassified N3, N5, S1: %+v", out.Signals)
	}
	if !has(out.Signals, "index:unindexed", "abstract", "signal:unindexed:N2,N3,N5,S1") {
		t.Errorf("unindexed: %+v", out.Signals)
	}
	if !has(out.Signals, "R3", "abstract", "signal:cross-concept:R3") || has(out.Signals, "R1", "abstract", "signal:cross-concept:R1") ||
		has(out.Signals, "R4", "abstract", "signal:cross-concept:R4") {
		t.Errorf("R3 is across two concepts, R1 within one, R4 invalidated: %+v", out.Signals)
	}
	if !has(out.Signals, "N1", "consolidate", "unresolved:U1") || slices.ContainsFunc(out.Signals, func(i runner.Item) bool { return i.Object == "RULE-1" }) {
		t.Errorf("U1 calls for N1 to be consolidated, and leaves its rule alone: %+v", out.Signals)
	}
	if !slices.ContainsFunc(out.Unresolved, func(u runner.Unresolved) bool { return u.ID == "U1" && u.Note == "N1 and N3 may be one" }) {
		t.Errorf("unresolved %+v: want U1", out.Unresolved)
	}
}

// TestNodesLeftUnclassifiedCallForNothingWithoutConcepts: with no concept to
// classify into, unclassified nodes are no signal.
func TestNodesLeftUnclassifiedCallForNothingWithoutConcepts(t *testing.T) {
	rt := fixture(t)
	apply(t, rt, agents, semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}})
	out := outcome(t, rt, "run-1", version(t, rt))
	if slices.ContainsFunc(out.Signals, func(i runner.Item) bool { return i.Object == "index:unclassified" }) {
		t.Errorf("signals %+v: nothing to classify into", out.Signals)
	}
	if !has(out.Signals, "index:unindexed", "abstract", "signal:unindexed:N1") {
		t.Errorf("signals %+v: N1 is organized by no index", out.Signals)
	}
}

// TestAnOutcomeSinceNoSuchVersionIsRefused: a version written otherwise
// than Version writes it, or not committed yet, is refused.
func TestAnOutcomeSinceNoSuchVersionIsRefused(t *testing.T) {
	rt := layered(t)
	for _, since := range []string{"", "v1", "-1", "01", "1.0"} {
		if _, err := rt.Outcome(ctx, "run-1", since); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("since %q: %v", since, err)
		}
	}
	if _, err := rt.Outcome(ctx, "", version(t, rt)); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("of no run: %v", err)
	}
	ahead := strconv.FormatInt(int64(current(t, rt))+1, 10)
	if _, err := rt.Outcome(ctx, "run-1", ahead); !errors.Is(err, runtime.ErrNoVersion) {
		t.Errorf("since %s, not committed: %v", ahead, err)
	}
}
