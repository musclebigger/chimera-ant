package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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
	if !slices.ContainsFunc(out.Changes, func(c runner.Change) bool { return c.Object == "N2" && c.Kind == "corrected:node.modified" }) {
		t.Errorf("changes %+v: want N2 modified, told as a correction", out.Changes)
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

// causes returns the causes of the item for the task on the object; nil
// for none.
func causes(items []runner.Item, object, task string) []string {
	for _, i := range items {
		if string(i.Object) == object && i.Task == task {
			return i.Causes
		}
	}
	return nil
}

// TestAnOutcomeSaysWhatTheStateOfWhatTheRunTouchedCallsFor: of what the run
// touched, a node left unclassified where its domain has a concept, the
// nodes no index organizes, together by domain, the relations across two
// concepts, together by the index organizing the node they come from, and
// the objects open items are about, a merged one followed, but rules; and
// the items left open of it. What it did not touch calls for nothing.
func TestAnOutcomeSaysWhatTheStateOfWhatTheRunTouchedCallsFor(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.DefineConcept{ID: "C-fact", Domain: "D-pay", Name: "count", Definition: "a counted fact"},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.ClassifyNode{Node: "N2", Concept: "C-fact"},
		semantic.RaiseUnresolved{ID: "U0", Index: "X1", Kind: semantic.WeakEvidence,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N5"}}, Note: "left open before the run"})
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}}, "two things",
		semantic.SetRule{ID: "RULE-1", Statement: "N1 and N2 are two things", Scope: semantic.RuleScope{Domain: "D-pay"}, Apart: []string{"N1", "N2"}})
	must(t, err)
	since := version(t, rt)
	inRun(t, rt, "run-1",
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "a count", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N7", Domain: "D-geo", Kind: semantic.Fact, Statement: "a place", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments, again", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.MergeNodes{Into: "N2", Nodes: []string{"N9"}},
		semantic.Relate{ID: "R3", Type: "RT-about", From: "N1", To: "N2"},
		semantic.Relate{ID: "R4", Type: "RT-about", From: "N1", To: "N2"},
		semantic.Relate{ID: "R5", Type: "RT-about", From: "N1", To: "N5"}, // to a node of no concept
		semantic.Relate{ID: "R6", Type: "RT-about", From: "N2", To: "N1"}, // from a node no index organizes
		semantic.CreateIndex{ID: "X2", Domain: "D-pay", Scope: "counts"},
		semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N8"}},
		semantic.RaiseUnresolved{ID: "U1", Index: "X1", Kind: semantic.DuplicateCandidates,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N9"}, {Kind: semantic.KindRule, ID: "RULE-1"}}, Note: "N9 and N1 may be one"})
	inRun(t, rt, "run-1", semantic.Invalidate{Kind: semantic.KindRelation, ID: "R4", Reason: "not so"},
		semantic.Invalidate{Kind: semantic.KindIndex, ID: "X2", Reason: "not needed"})
	out := outcome(t, rt, "run-1", since)

	if !has(out.Signals, "N8", "classify", "signal:unclassified:N8") || causes(out.Signals, "N7", "classify") != nil {
		t.Errorf("N8 is to be classified, N7, of a domain with no concept, not: %+v", out.Signals)
	}
	if got := causes(out.Signals, "D-pay", "abstract"); !slices.Equal(got, []string{"signal:unindexed:N8"}) {
		t.Errorf("D-pay's unindexed nodes %v, want N8 (N9 is merged; X2, which organized N8, is invalidated)", got)
	}
	if got := causes(out.Signals, "D-geo", "abstract"); !slices.Equal(got, []string{"signal:unindexed:N7"}) {
		t.Errorf("D-geo's unindexed nodes %v, want N7", got)
	}
	if got := causes(out.Signals, "X1", "abstract"); !slices.Equal(got, []string{"signal:cross-concept:R3"}) {
		t.Errorf("relations across concepts under X1 %v, want R3 (R4 is invalidated, R5 goes to a node of no concept)", got)
	}
	if causes(out.Signals, "N2", "abstract") != nil {
		t.Errorf("R6, from a node no index organizes, raises %+v: that node is told of as unindexed", out.Signals)
	}
	if !has(out.Signals, "N2", "consolidate", "unresolved:U1") || slices.ContainsFunc(out.Signals, func(i runner.Item) bool { return i.Object == "RULE-1" || i.Object == "N9" }) {
		t.Errorf("U1 calls for N2, which N9 was merged into, and leaves its rule alone: %+v", out.Signals)
	}
	for _, untouched := range []string{"N3", "N5", "S1"} {
		if slices.ContainsFunc(out.Signals, func(i runner.Item) bool { return string(i.Object) == untouched }) {
			t.Errorf("%s, which the run did not touch, raises %+v", untouched, out.Signals)
		}
	}
	var open []string
	for _, u := range out.Unresolved {
		open = append(open, u.ID)
	}
	if !slices.Equal(open, []string{"U1"}) {
		t.Errorf("left open %v, want U1 alone: U0 is not of what the run touched", open)
	}
	// Touching what U0 is about makes it of what the run touched.
	since = version(t, rt)
	inRun(t, rt, "run-1", semantic.ClassifyNode{Node: "N5", Concept: "C-fact"})
	if out := outcome(t, rt, "run-1", since); !slices.ContainsFunc(out.Unresolved, func(u runner.Unresolved) bool { return u.ID == "U0" }) ||
		!has(out.Signals, "N5", "verify", "unresolved:U0") {
		t.Errorf("once N5 was classified, unresolved %+v, signals %+v: want U0, and N5 verified", out.Unresolved, out.Signals)
	}
}

// TestARunThatChangedNothingIsGivenNothing: whatever the layer leaves open,
// a run that made no change is given nothing more, and leaves nothing open.
func TestARunThatChangedNothingIsGivenNothing(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents, semantic.RaiseUnresolved{ID: "U0", Index: "X1", Kind: semantic.WeakEvidence,
		Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N5"}}, Note: "left open"})
	out := outcome(t, rt, "run-1", version(t, rt))
	if len(out.Changes)+len(out.Impacts)+len(out.Signals)+len(out.Unresolved) != 0 {
		t.Errorf("a run that changed nothing: %+v", out)
	}
}

// TestNodesLeftUnclassifiedCallForNothingWithoutConcepts: with no concept to
// classify into, unclassified nodes are no signal.
func TestNodesLeftUnclassifiedCallForNothingWithoutConcepts(t *testing.T) {
	rt := fixture(t)
	since := version(t, rt)
	inRun(t, rt, "run-1", semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}})
	out := outcome(t, rt, "run-1", since)
	if causes(out.Signals, "N1", "classify") != nil {
		t.Errorf("signals %+v: nothing to classify into", out.Signals)
	}
	if !has(out.Signals, "D-pay", "abstract", "signal:unindexed:N1") {
		t.Errorf("signals %+v: N1 is organized by no index", out.Signals)
	}
}

// TestImpactsAreWhatIsStillToDo: a recheck resolved later in the layer is
// not to be verified; a node merged into one merged later is followed to the
// node in effect; a concept calls for the nodes of its own domain.
func TestImpactsAreWhatIsStillToDo(t *testing.T) {
	rt := layered(t)
	since := version(t, rt)
	inRun(t, rt, "run-1", semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	var resolve []semantic.Op
	for _, r := range rechecks(t, rt) {
		resolve = append(resolve, semantic.ResolveRecheck{Kind: r.Kind, Object: r.Object, Outcome: semantic.StillHolds})
	}
	resolved := inRun(t, rt, "run-1", resolve...)
	inRun(t, rt, "run-1", semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	inRun(t, rt, "run-1", semantic.MergeNodes{Into: "N2", Nodes: []string{"N1"}})
	place := inRun(t, rt, "run-1",
		semantic.AddNode{ID: "N7", Domain: "D-geo", Kind: semantic.Fact, Statement: "a place", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.DefineConcept{ID: "C-place", Domain: "D-geo", Name: "place", Definition: "where it is"})
	out := outcome(t, rt, "run-1", since)

	if slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return i.Task == "verify" }) {
		t.Errorf("rechecks resolved in the layer are to be verified: %+v", out.Impacts)
	}
	// Opened again: to be verified, caused by what opened it, not by what resolved it.
	reopened := inRun(t, rt, "run-1", semantic.UpdateSource{Source: "payments", Version: "sha256:ef56", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	again := outcome(t, rt, "run-1", since)
	for _, i := range again.Impacts {
		if i.Task == "verify" && (slices.ContainsFunc(i.Causes, func(c string) bool { return slices.Contains(resolved, c) }) || !slices.ContainsFunc(i.Causes, func(c string) bool { return slices.Contains(reopened, c) })) {
			t.Errorf("verifying %s caused by %v: want what opened it again, %v, not what resolved it, %v", i.Object, i.Causes, reopened, resolved)
		}
	}
	if causes(out.Impacts, "N1", "relate") != nil || len(causes(out.Impacts, "N2", "relate")) == 0 {
		t.Errorf("N3 was merged into N1, then N1 into N2: N2's relations are to be looked at, not N1's: %+v", out.Impacts)
	}
	// Merged into a node invalidated since: no relations to look at.
	fell := version(t, rt)
	inRun(t, rt, "run-1", semantic.MergeNodes{Into: "N7", Nodes: []string{"N5"}})
	inRun(t, rt, "run-1", semantic.Invalidate{Kind: semantic.KindNode, ID: "N7", Reason: "not so"})
	if out := outcome(t, rt, "run-1", fell); slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return i.Task == "relate" }) {
		t.Errorf("N5 was merged into N7, invalidated since: %+v", out.Impacts)
	}
	if !slices.ContainsFunc(place, func(c string) bool { return has(out.Impacts, "N7", "classify", c) }) {
		t.Errorf("N7, of D-geo, is not to be classified once C-place took effect: %+v", out.Impacts)
	}
	for _, other := range []string{"N5", "S1"} { // of D-pay
		if slices.ContainsFunc(place, func(c string) bool { return has(out.Impacts, other, "classify", c) }) {
			t.Errorf("%s, of another domain, is to be classified into C-place: %+v", other, out.Impacts)
		}
	}
}

// TestWhatNoLongerHoldsCallsForNothing: a recheck of a node merged since,
// and a concept deprecated since it took effect, call for nothing.
func TestWhatNoLongerHoldsCallsForNothing(t *testing.T) {
	rt := layered(t)
	since := version(t, rt)
	inRun(t, rt, "run-1", semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	if r := rechecks(t, rt)["node:N2"]; r == nil {
		t.Fatalf("no recheck of N2: %v", sortedKeys(rechecks(t, rt)))
	}
	inRun(t, rt, "run-1", semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}})
	gym := inRun(t, rt, "run-1", semantic.DefineConcept{ID: "C-gym", Domain: "D-pay", Name: "gym", Definition: "a fitness club"})
	inRun(t, rt, "run-1", semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-gym", Reason: "not needed"})
	out := outcome(t, rt, "run-1", since)
	if causes(out.Impacts, "N2", "verify") != nil {
		t.Errorf("N2, merged since, is to be verified: %+v", out.Impacts)
	}
	if slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return slices.Contains(i.Causes, gym[0]) }) {
		t.Errorf("C-gym, deprecated, calls for %+v", out.Impacts)
	}
}

// TestADomainWhoseConceptsAreDeprecatedHasNothingToClassifyInto: a node of a
// domain with no concept in use is no signal to classify.
func TestADomainWhoseConceptsAreDeprecatedHasNothingToClassifyInto(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-place", Domain: "D-geo", Name: "place", Definition: "where"})
	apply(t, rt, agents, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-place", Reason: "not needed"})
	since := version(t, rt)
	inRun(t, rt, "run-1", semantic.AddNode{ID: "N7", Domain: "D-geo", Kind: semantic.Fact, Statement: "a place", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}})
	if out := outcome(t, rt, "run-1", since); causes(out.Signals, "N7", "classify") != nil {
		t.Errorf("N7 is to be classified into a deprecated concept: %+v", out.Signals)
	}
}

// TestCandidatesLeftUnmadeAreGivenAgain: a layer that made no node of the
// candidates it was given leaves them to the next, once.
func TestCandidatesLeftUnmadeAreGivenAgain(t *testing.T) {
	rt := fixture(t)
	space := &scripted{rt: rt, t: t, steps: [][]semantic.Op{{
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
	}, {
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
	}}}
	rn := &runner.Runner{Knowledge: rt, Space: space, Budget: runner.Budget{Layers: 5, Rounds: 20, Duration: time.Minute, Stall: 2}}
	_, err := rn.Start(ctx, "run-1", runner.Scope{Items: []runner.Item{{Object: "W1/c1", Causes: []string{"new"}}, {Object: "W1/c2", Causes: []string{"new"}},
		{Object: "W1/c9", Causes: []string{"new"}}}}) // W1 has no c9: no candidate
	must(t, err)
	if len(space.given) < 2 {
		t.Fatalf("given %d layers: the candidates left are not given again", len(space.given))
	}
	if slices.ContainsFunc(space.given[1].Items, func(i runner.Item) bool { return i.Object == "W1/c9" }) {
		t.Errorf("W1/c9, no candidate of W1, is given again: %+v", space.given[1].Items)
	}
	for _, c := range []string{"W1/c1", "W1/c2"} {
		if !has(space.given[1].Items, c, "", "signal:unorganized:"+c) {
			t.Errorf("layer 2 was given %+v, want %s again", space.given[1].Items, c)
		}
	}
	for _, l := range space.given[2:] {
		if slices.ContainsFunc(l.Items, func(i runner.Item) bool { return i.Object == "W1/c1" || i.Object == "W1/c2" }) {
			t.Errorf("a later layer was given a candidate again: %+v", l.Items)
		}
	}
	// W1/c2, given twice and made no node of, is told of once.
	n := 0
	for _, i := range outcome(t, rt, "run-1", "0").Signals {
		if i.Object == "W1/c2" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("W1/c2 is told of %d times", n)
	}
}

// TestAnItemTheRunLeftOpenKeepsItWaiting: an item a run raised in one layer
// and left in the next is left open by the run, which ends waiting on it.
func TestAnItemTheRunLeftOpenKeepsItWaiting(t *testing.T) {
	rt := fixture(t)
	space := &scripted{rt: rt, t: t, steps: [][]semantic.Op{{
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}},
		semantic.RaiseUnresolved{ID: "U1", Index: "X1", Kind: semantic.WeakEvidence,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N2"}}, Note: "one source only"},
	}}} // the second layer, given N2 to verify, does nothing
	rn := &runner.Runner{Knowledge: rt, Space: space, Budget: runner.Budget{Layers: 5, Rounds: 20, Duration: time.Minute, Stall: 2}}
	run, err := rn.Start(ctx, "run-1", runner.Scope{Items: []runner.Item{{Object: "W1/c1", Causes: []string{"new"}}, {Object: "W1/c2", Causes: []string{"new"}}}})
	must(t, err)
	if len(space.given) != 2 || !has(space.given[1].Items, "N2", "verify", "unresolved:U1") {
		t.Fatalf("given %+v: want N2 to verify in layer 2", space.given)
	}
	if run.State() != runner.Waiting || !slices.ContainsFunc(run.Exit().Unresolved, func(u runner.Unresolved) bool { return u.ID == "U1" }) {
		t.Errorf("state %s, exit %+v: want waiting on U1, which the run raised and left", run.State(), run.Exit())
	}
}

// TestWhatOthersDidIsNotTheRuns: an item left open on an index before the
// run is not the run's for its putting a node in that index; a recheck it
// opened that another run resolved is not to be verified; and what people
// corrected meanwhile is given to the run, but leaves it waiting on nothing.
func TestWhatOthersDidIsNotTheRuns(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.DefineConcept{ID: "C-fact", Domain: "D-pay", Name: "count", Definition: "a counted fact"},
		semantic.RaiseUnresolved{ID: "U0", Index: "X1", Kind: semantic.WeakEvidence,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N5"}}, Note: "left open before the run"})
	since := version(t, rt)
	inRun(t, rt, "run-1",
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "a count", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N8"}},
		semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	var resolve []semantic.Op
	for _, r := range rechecks(t, rt) {
		resolve = append(resolve, semantic.ResolveRecheck{Kind: r.Kind, Object: r.Object, Outcome: semantic.StillHolds})
	}
	inRun(t, rt, "bypass/1", resolve...)
	out := outcome(t, rt, "run-1", since)
	if len(out.Unresolved) != 0 || causes(out.Signals, "N5", "verify") != nil {
		t.Errorf("unresolved %+v, signals %+v: U0 was open on X1 before the run put N8 in it", out.Unresolved, out.Signals)
	}
	if slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return i.Task == "verify" }) {
		t.Errorf("rechecks bypass/1 resolved are to be verified: %+v", out.Impacts)
	}
	// Resolved by the run, opened again by another: not the run's to verify.
	before := version(t, rt)
	inRun(t, rt, "run-1", semantic.UpdateSource{Source: "payments", Version: "sha256:ef56", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	var resolveMine []semantic.Op
	for _, r := range rechecks(t, rt) {
		resolveMine = append(resolveMine, semantic.ResolveRecheck{Kind: r.Kind, Object: r.Object, Outcome: semantic.StillHolds})
	}
	inRun(t, rt, "run-1", resolveMine...)
	inRun(t, rt, "bypass/2", semantic.UpdateSource{Source: "payments", Version: "sha256:ab90", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	if out := outcome(t, rt, "run-1", before); slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return i.Task == "verify" }) {
		t.Errorf("rechecks the run resolved and bypass/2 opened again are the run's to verify: %+v", out.Impacts)
	}
	// Opened by the run, resolved and opened again by another: still open,
	// as the run left it, so still the run's to verify.
	before = version(t, rt)
	inRun(t, rt, "run-1", semantic.UpdateSource{Source: "payments", Version: "sha256:cd78", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	var resolveTheirs []semantic.Op
	for _, r := range rechecks(t, rt) {
		resolveTheirs = append(resolveTheirs, semantic.ResolveRecheck{Kind: r.Kind, Object: r.Object, Outcome: semantic.StillHolds})
	}
	inRun(t, rt, "bypass/3", resolveTheirs...)
	inRun(t, rt, "bypass/3", semantic.UpdateSource{Source: "payments", Version: "sha256:ef90", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	if out := outcome(t, rt, "run-1", before); !slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return i.Task == "verify" }) {
		t.Errorf("rechecks the run opened, open still, are not the run's to verify: %+v", out.Impacts)
	}

	since = version(t, rt)
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsClassification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N5"}},
		"N5 is a count", semantic.ClassifyNode{Node: "N5", Concept: "C-fact"})
	must(t, err)
	out = outcome(t, rt, "run-1", since)
	if !has(out.Signals, "N5", "verify", "unresolved:U0") {
		t.Errorf("signals %+v: what the correction of N5 calls for is the run's to do", out.Signals)
	}
	if len(out.Unresolved) != 0 {
		t.Errorf("unresolved %+v: a correction does not make U0 the run's", out.Unresolved)
	}
}

// TestWhatIsNotTheRunsStaysSoUnderItsName: a correction filed under the
// run's ID, and an item about an index the run only put a node in, are not
// the run's.
func TestWhatIsNotTheRunsStaysSoUnderItsName(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.DefineConcept{ID: "C-fact", Domain: "D-pay", Name: "count", Definition: "a counted fact"},
		semantic.RaiseUnresolved{ID: "U0", Index: "X1", Kind: semantic.WeakEvidence,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N5"}}, Note: "about N5"},
		semantic.RaiseUnresolved{ID: "U1", Index: "X1", Kind: semantic.OtherUnresolved,
			Subjects: []semantic.Subject{{Kind: semantic.KindIndex, ID: "X1"}}, Note: "about X1 itself"})
	since := version(t, rt)
	_, err := rt.Correct(ctx, person, runtime.Corrected{Type: runtime.CorrectsClassification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N5"}},
		runtime.ChangeRequest{Run: "run-1", Key: "C-under-the-run", Base: current(t, rt), Reason: "N5 is a count", Ops: []semantic.Op{semantic.ClassifyNode{Node: "N5", Concept: "C-fact"}}})
	must(t, err)
	inRun(t, rt, "run-1",
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "a count", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N8"}})
	out := outcome(t, rt, "run-1", since)
	if len(out.Unresolved) != 0 {
		t.Errorf("unresolved %+v: neither the correction filed under the run nor putting N8 in X1 makes U0 or U1 the run's", out.Unresolved)
	}
	if causes(out.Signals, "X1", "abstract") != nil {
		t.Errorf("signals %+v: putting a node in X1 raises what is open about X1", out.Signals)
	}
	if !has(out.Signals, "N5", "verify", "unresolved:U0") {
		t.Errorf("signals %+v: what the correction of N5 calls for is still the run's to do", out.Signals)
	}
	// What the run changes of X1 itself makes what is open about X1 the
	// run's, not what is open about N5 there.
	inRun(t, rt, "run-1", semantic.ScopeIndex{Index: "X1", Scope: "merchants and their counts"})
	out = outcome(t, rt, "run-1", since)
	var ids []string
	for _, u := range out.Unresolved {
		ids = append(ids, u.ID)
	}
	if !slices.Equal(ids, []string{"U1"}) {
		t.Errorf("unresolved %v, want [U1]: rescoping X1 makes U1 the run's, not U0 about N5", ids)
	}
}

// TestNodesTakenOutOfEveryIndexAreSignalled: a node the run takes out of an
// index, or whose index it invalidates, and that no index organizes then, is
// to be abstracted; one still organized is not.
func TestNodesTakenOutOfEveryIndexAreSignalled(t *testing.T) {
	for name, tc := range map[string]struct {
		op   semantic.Op
		want []string
	}{
		"taken out":   {semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N2"}}, []string{"signal:unindexed:N1"}},
		"invalidated": {semantic.Invalidate{Kind: semantic.KindIndex, ID: "X1", Reason: "not needed"}, []string{"signal:unindexed:N1", "signal:unindexed:N2"}},
	} {
		t.Run(name, func(t *testing.T) {
			rt := layered(t)
			apply(t, rt, agents, semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}})
			since := version(t, rt)
			inRun(t, rt, "run-1", tc.op)
			out := outcome(t, rt, "run-1", since)
			if len(out.Signals) != 1 || !slices.Equal(causes(out.Signals, "D-pay", "abstract"), tc.want) {
				t.Errorf("signals %+v, want D-pay to abstract for %v alone", out.Signals, tc.want)
			}
			if len(out.Unresolved) != 0 {
				t.Errorf("unresolved %+v", out.Unresolved)
			}
		})
		// The run only put N2 in X1; what another run takes out after is not
		// the run's.
		t.Run(name+" by another", func(t *testing.T) {
			rt := layered(t)
			since := version(t, rt)
			inRun(t, rt, "run-1", semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}})
			inRun(t, rt, "bypass/1", tc.op)
			if out := outcome(t, rt, "run-1", since); len(out.Signals) != 0 {
				t.Errorf("signals %+v: bypass/1 took the nodes out of X1, not run-1", out.Signals)
			}
		})
	}
	// The run took N1 out of X1 while X2 still had it; another took it out
	// of X2 after. The run took it out, and it is in none: it is the run's to
	// place.
	rt := layered(t)
	apply(t, rt, agents, semantic.CreateIndex{ID: "X2", Domain: "D-pay", Scope: "gyms"}, semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N1"}})
	since := version(t, rt)
	inRun(t, rt, "run-1", semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N2"}})
	inRun(t, rt, "bypass/1", semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N2"}})
	if out := outcome(t, rt, "run-1", since); !slices.Equal(causes(out.Signals, "D-pay", "abstract"), []string{"signal:unindexed:N1"}) {
		t.Errorf("signals %+v: N1, which run-1 took out of X1, is in no index", out.Signals)
	}
}

// TestAMergeUndoneCallsForNothing: nodes merged and unmerged in one layer
// are no merge.
func TestAMergeUndoneCallsForNothing(t *testing.T) {
	rt := layered(t)
	since := version(t, rt)
	inRun(t, rt, "run-1", semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	inRun(t, rt, "run-1", semantic.UnmergeNode{Node: "N3"})
	if out := outcome(t, rt, "run-1", since); slices.ContainsFunc(out.Impacts, func(i runner.Item) bool { return i.Task == "relate" }) {
		t.Errorf("a merge undone calls for %+v", out.Impacts)
	}
}

// TestAResumedRunIsGivenWhatItLeftUnmade: a run forced to stop leaves its
// candidates, with what they were given again for; the run resuming it is
// given them, and, having seen why, not again.
func TestAResumedRunIsGivenWhatItLeftUnmade(t *testing.T) {
	rt := fixture(t)
	space := &scripted{rt: rt, t: t}
	first := &runner.Runner{Knowledge: rt, Space: space, Budget: runner.Budget{Layers: 1, Rounds: 20, Duration: time.Minute, Stall: 2}}
	run, err := first.Start(ctx, "run-1", runner.Scope{Items: []runner.Item{{Object: "W1/c1", Causes: []string{"new"}}}})
	must(t, err)
	if run.State() != runner.Forced || !slices.ContainsFunc(run.Exit().Remaining.Items, func(i runner.Item) bool { return i.Object == "W1/c1" }) {
		t.Fatalf("state %s, exit %+v: want forced, leaving W1/c1", run.State(), run.Exit())
	}
	space.given = nil
	again := &runner.Runner{Knowledge: rt, Space: space, Budget: runner.Budget{Layers: 5, Rounds: 20, Duration: time.Minute, Stall: 2}}
	if _, err := again.Resume(ctx, "run-2", "run-1"); err != nil {
		t.Fatal(err)
	}
	if len(space.given) != 1 || !has(space.given[0].Items, "W1/c1", "", "signal:unorganized:W1/c1") {
		t.Errorf("the resumed run was given %+v: want W1/c1, as run-1 left it, once", space.given)
	}
}

// TestACandidateWhoseNodeFellIsGivenAgain: a candidate made a node that was
// invalidated since is made no node that stands, and is given again.
func TestACandidateWhoseNodeFellIsGivenAgain(t *testing.T) {
	rt := fixture(t)
	space := &scripted{rt: rt, t: t, steps: [][]semantic.Op{{
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.Invalidate{Kind: semantic.KindNode, ID: "N1", Reason: "not so"},
	}}}
	rn := &runner.Runner{Knowledge: rt, Space: space, Budget: runner.Budget{Layers: 5, Rounds: 20, Duration: time.Minute, Stall: 2}}
	_, err := rn.Start(ctx, "run-1", runner.Scope{Items: []runner.Item{{Object: "W1/c1", Causes: []string{"new"}}}})
	must(t, err)
	if len(space.given) < 2 || !has(space.given[1].Items, "W1/c1", "", "signal:unorganized:W1/c1") {
		t.Errorf("given %+v: W1/c1, whose node fell, is not given again", space.given)
	}
}

// TestARunRecordNotOfThisRuntimeIsRefused: a run whose record says it began
// at what is no semantic version of this runtime has no outcome.
func TestARunRecordNotOfThisRuntimeIsRefused(t *testing.T) {
	rt := fixture(t)
	g, err := rt.Begin(ctx, "run-x")
	must(t, err)
	must(t, rt.SaveRun(ctx, runner.RunRecord{ID: "run-x", Generation: g, Revision: 1, State: runner.Running,
		Layers: []runner.Layer{{Number: 1, Since: "v0"}}}))
	if _, err := rt.Outcome(ctx, "run-x", version(t, rt)); err == nil || !strings.Contains(err.Error(), "began at") {
		t.Errorf("outcome of a run begun at v0: %v", err)
	}
}

// scripted is a semantic space whose layers do what its steps say, as run's
// change requests.
type scripted struct {
	rt    *runtime.Runtime
	t     *testing.T
	steps [][]semantic.Op
	given []runner.Scope
}

func (s *scripted) Organize(ctx context.Context, run string, first runner.Scope, _ runner.Limits, idle func(context.Context, runner.Usage) (*runner.Scope, error)) (runner.Usage, error) {
	used := runner.Usage{}
	for scope := &first; scope != nil; {
		s.given = append(s.given, *scope)
		if layer := len(s.given) - 1; layer < len(s.steps) && len(s.steps[layer]) > 0 {
			if _, err := s.rt.Submit(ctx, agents, runtime.ChangeRequest{Run: run, Key: fmt.Sprintf("K%d", keys.Add(1)), Base: current(s.t, s.rt), Ops: s.steps[layer]}); err != nil {
				return used, err
			}
		}
		used.Rounds++
		var err error
		if scope, err = idle(ctx, used); err != nil {
			return used, err
		}
	}
	return used, nil
}

// TestAnOutcomeHoldsWhatTheRunsRequestsProposed: what the run's requests that
// took effect in the layer proposed, each caused by its request; not what an
// earlier layer's, a request that changed nothing, another run's or a
// rejected one's did.
func TestAnOutcomeHoldsWhatTheRunsRequestsProposed(t *testing.T) {
	rt := layered(t)
	propose := func(run string, p runtime.Proposal, ops ...semantic.Op) (*runtime.Request, error) {
		rc, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: run, Key: fmt.Sprintf("K%d", keys.Add(1)), Base: current(t, rt),
			Ops: ops, Proposals: []runtime.Proposal{p}})
		return rc.Request, err
	}
	_, err := propose("run-1", runtime.Proposal{Object: "N1", Task: "relate"}, semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact,
		Statement: "a count", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.DefineConcept{ID: "C-count", Domain: "D-pay", Name: "count", Definition: "a counted fact"})
	must(t, err)
	since := version(t, rt)
	mine, err := propose("run-1", runtime.Proposal{Object: "N2", Task: "consolidate", Reason: "N2 and N8 count the same"},
		semantic.ClassifyNode{Node: "N8", Concept: "C-count"})
	must(t, err)
	_, err = propose("run-1", runtime.Proposal{Object: "N3", Task: "abstract"}, semantic.ClassifyNode{Node: "N8", Concept: "C-count"})
	must(t, err)
	_, err = propose("bypass/1", runtime.Proposal{Object: "N5", Task: "relate"}, semantic.VerifyNode{Node: "N5", Verification: semantic.Verified})
	must(t, err)
	if _, err := propose("run-1", runtime.Proposal{Object: "S1", Task: "relate"}, semantic.ClassifyNode{Node: "N8", Concept: "C-none"}); err == nil {
		t.Fatal("a classification into no concept took effect")
	}
	out := outcome(t, rt, "run-1", since)
	want := []runner.Item{{Object: "N2", Task: "consolidate", Causes: []string{"proposal:" + mine.ID}}}
	if fmt.Sprint(out.Proposals) != fmt.Sprint(want) {
		t.Errorf("proposals %+v, want %+v", out.Proposals, want)
	}
}

// TestAProposalNamesAnObjectAndATask: a request proposing no object, or a
// task there is none of, is refused, and nothing of it takes effect.
func TestAProposalNamesAnObjectAndATask(t *testing.T) {
	rt := layered(t)
	before := current(t, rt)
	for _, p := range []runtime.Proposal{{Task: "relate"}, {Object: "N1"}, {Object: "N1", Task: "tidy"}} {
		_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "run-1", Key: fmt.Sprintf("K%d", keys.Add(1)), Base: before,
			Ops: []semantic.Op{semantic.VerifyNode{Node: "N1", Verification: semantic.Verified}}, Proposals: []runtime.Proposal{p}})
		if !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("proposal %+v: %v, want it refused as invalid", p, err)
		}
	}
	if current(t, rt) != before {
		t.Error("a request with a proposal refused took effect")
	}
}

// TestKnowledgeRunnerRunsOnTheOutcome: Knowledge Runner, reading each layer
// from Knowledge Runtime, gives the next layer what the first called for,
// each task once, the impact and the signal on a node one task, and ends
// once it is done, with nothing left open.
func TestKnowledgeRunnerRunsOnTheOutcome(t *testing.T) {
	rt := fixture(t)
	space := &scripted{rt: rt, t: t, steps: [][]semantic.Op{{
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
	}, {
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}},
	}}}
	rn := &runner.Runner{Knowledge: rt, Space: space, Budget: runner.Budget{Layers: 5, Rounds: 20, Duration: time.Minute, Stall: 2}}
	run, err := rn.Start(ctx, "run-1", runner.Scope{Items: []runner.Item{{Object: "W1/c1", Causes: []string{"new"}}, {Object: "W1/c2", Causes: []string{"new"}}}})
	must(t, err)
	if run.State() != runner.Completed || len(space.given) != 2 {
		t.Fatalf("state %s after %d layers, exit %+v; want completed after two", run.State(), len(space.given), run.Exit())
	}
	second := space.given[1]
	for _, n := range []string{"N1", "N2"} {
		got := causes(second.Items, n, "classify")
		fromChange := slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "change:") })
		if len(got) != 2 || !slices.Contains(got, "signal:unclassified:"+n) || !fromChange {
			t.Errorf("%s's classification in layer 2 caused by %v: want the concept's change and the signal, one task", n, got)
		}
	}
	if got := causes(second.Items, "D-pay", "abstract"); !slices.Equal(got, []string{"signal:unindexed:N1", "signal:unindexed:N2"}) {
		t.Errorf("layer 2 abstracts D-pay for %v, want N1 and N2", got)
	}
	if len(second.Items) != 3 {
		t.Errorf("layer 2 was given %+v, want three tasks", second.Items)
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
