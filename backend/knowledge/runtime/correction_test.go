package runtime_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"knowledge/runtime"
	"knowledge/semantic"
)

// correct submits a person's correction against the current version.
func correct(t *testing.T, rt *runtime.Runtime, c runtime.Corrected, reason string, ops ...semantic.Op) (runtime.Receipt, error) {
	t.Helper()
	return rt.Correct(ctx, person, c, runtime.ChangeRequest{Run: "kcp", Key: "C-" + reason, Base: current(t, rt), Reason: reason, Ops: ops})
}

// TestEveryKindOfCorrectionGoesByOneContract: corrections of each type take
// effect at once by one contract, and are recorded as such; one taking an
// operation not of its type, made by an agent, saying no why, or correcting
// nothing that is, is refused.
func TestEveryKindOfCorrectionGoesByOneContract(t *testing.T) {
	rt := layered(t)
	for _, c := range []struct {
		c   runtime.Corrected
		why string
		ops []semantic.Op
	}{
		{runtime.Corrected{Type: runtime.CorrectsClassification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N2"}}, "N2 is a merchant",
			[]semantic.Op{semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}}},
		{runtime.Corrected{Type: runtime.CorrectsRelationship, Target: runtime.Ref{Kind: semantic.KindRelation, ID: "R1"}}, "R1 is not about N3",
			[]semantic.Op{semantic.Invalidate{Kind: semantic.KindRelation, ID: "R1", Reason: "not about it"}}},
		{runtime.Corrected{Type: runtime.CorrectsOntology, Target: runtime.Ref{Kind: semantic.KindConcept, ID: "C-merchant"}}, "a merchant is paid by card",
			[]semantic.Op{semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid by card"}}},
		{runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, "N1 checked against the data",
			[]semantic.Op{semantic.VerifyNode{Node: "N1", Verification: semantic.Verified}}},
		{runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}}, "names alike are not one firm",
			[]semantic.Op{semantic.SetRule{ID: "RULE-1", Statement: "a name alike does not make two firms one", Scope: semantic.RuleScope{Domain: "D-pay", Task: "consolidate"}}}},
	} {
		if rc, err := correct(t, rt, c.c, c.why, c.ops...); err != nil || rc.Request.Status != runtime.Committed {
			t.Errorf("a %s correction: %+v, %v", c.c.Type, rc.Request, err)
		}
	}
	records, err := rt.Corrections(ctx, runtime.CorrectionFilter{Run: "kcp"})
	must(t, err)
	if len(records) != 5 {
		t.Fatalf("records %d, want 5", len(records))
	}
	if r := records[0]; r.Type != runtime.CorrectsClassification || r.Actor != person || r.Status != runtime.CorrectionEffective ||
		r.Result <= r.Base || r.Changes[0].Object != "N2" || r.Changes[0].Before == nil || r.Reason != "N2 is a merchant" {
		t.Errorf("the classification's record %+v", r)
	}
	for name, c := range map[string]struct {
		c      runtime.Corrected
		caller semantic.Caller
		why    string
		ops    []semantic.Op
		want   error
	}{
		"merging, as a classification": {runtime.Corrected{Type: runtime.CorrectsClassification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N2"}}, person, "x",
			[]semantic.Op{semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}}}, semantic.ErrInvalid},
		"by an agent": {runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, agents, "x",
			[]semantic.Op{semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted}}, semantic.ErrForbidden},
		"saying no why": {runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, person, "",
			[]semantic.Op{semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted}}, semantic.ErrInvalid},
		"of what is not": {runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N9"}}, person, "x",
			[]semantic.Op{semantic.VerifyNode{Node: "N9", Verification: semantic.Refuted}}, semantic.ErrNotFound},
		"of no type": {runtime.Corrected{Type: "taste", Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, person, "x",
			[]semantic.Op{semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted}}, semantic.ErrInvalid},
	} {
		_, err := rt.Correct(ctx, c.caller, c.c, runtime.ChangeRequest{Key: "bad-" + name, Base: current(t, rt), Reason: c.why, Ops: c.ops})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// TestACorrectionMadeOnAnOldVersionIsAConflict: a correction made against a
// version before a later change of what it corrects is refused, and recorded
// as a conflict.
func TestACorrectionMadeOnAnOldVersionIsAConflict(t *testing.T) {
	rt := layered(t)
	base := current(t, rt)
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"})
	_, err := rt.Correct(ctx, person, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N2"}},
		runtime.ChangeRequest{Run: "kcp", Key: "late", Base: base, Reason: "seen before it was classified",
			Ops: []semantic.Op{semantic.VerifyNode{Node: "N2", Verification: semantic.Refuted}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Fatalf("a correction on an old version: %v", err)
	}
	records, err := rt.Corrections(ctx, runtime.CorrectionFilter{Status: runtime.CorrectionConflicting})
	must(t, err)
	if len(records) != 1 || records[0].Detail == "" {
		t.Errorf("conflicting corrections %+v", records)
	}
}

// TestACorrectionIsTakenBack: a correction taken back by a later one is
// recorded revoked; one taking back no correction in effect is refused.
func TestACorrectionIsTakenBack(t *testing.T) {
	rt := layered(t)
	first, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, "refuted",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	must(t, err)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}, Revokes: first.Request.ID},
		"refuted wrongly", semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified}); err != nil {
		t.Fatal(err)
	}
	records, err := rt.Corrections(ctx, runtime.CorrectionFilter{Status: runtime.CorrectionRevoked})
	must(t, err)
	if len(records) != 1 || records[0].ID != first.Request.ID || records[0].RevokedBy == "" {
		t.Errorf("revoked corrections %+v", records)
	}
	// Taken back in another run, it is revoked in its own run's records too.
	other, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N2"}}, "N2 verified",
		semantic.VerifyNode{Node: "N2", Verification: semantic.Verified})
	must(t, err)
	if _, err := rt.Correct(ctx, person, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N2"}, Revokes: other.Request.ID},
		runtime.ChangeRequest{Run: "kcp-2", Key: "back elsewhere", Base: current(t, rt), Reason: "verified too soon",
			Ops: []semantic.Op{semantic.VerifyNode{Node: "N2", Verification: semantic.Unverified}}}); err != nil {
		t.Fatal(err)
	}
	if records, err := rt.Corrections(ctx, runtime.CorrectionFilter{Run: "kcp", Status: runtime.CorrectionRevoked}); err != nil || len(records) != 2 {
		t.Errorf("revoked corrections of run kcp %+v, %v", records, err)
	}
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}, Revokes: first.Request.ID},
		"again", semantic.VerifyNode{Node: "N1", Verification: semantic.Verified}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("taking back a correction taken back already: %v", err)
	}
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}, Revokes: "CR-none"},
		"x", semantic.VerifyNode{Node: "N1", Verification: semantic.Verified}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("taking back no correction: %v", err)
	}
}

// TestARuleKeepsNodesApart: nodes a rule keeps apart are not merged into
// one, in the request that sets it or after, until it is revoked; the
// Semantic Agents may not set, revise or revoke a rule.
func TestARuleKeepsNodesApart(t *testing.T) {
	rt := layered(t)
	rule := semantic.SetRule{ID: "RULE-1", Statement: "N1 and N2 are not one merchant", Scope: semantic.RuleScope{Domain: "D-pay"}, Apart: []string{"N1", "N2"}}
	setRule := func(why string, ops ...semantic.Op) error {
		_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}}, why, ops...)
		return err
	}
	if err := try(t, rt, agents, rule); !errors.Is(err, semantic.ErrForbidden) {
		t.Errorf("a rule set by an agent: %v", err)
	}
	must(t, setRule("apart", rule))
	if err := try(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N1 and N2 merged against RULE-1: %v", err)
	}
	apply(t, rt, agents, semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}})
	if err := try(t, rt, agents, semantic.MergeNodes{Into: "N9", Nodes: []string{"N2"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N2 merged into N9, which N1 is merged into: %v", err)
	}
	must(t, setRule("not yet made", semantic.SetRule{ID: "RULE-1", Statement: rule.Statement, Scope: rule.Scope, Apart: []string{"N1", "N2", "N6"}}))
	if err := try(t, rt, agents, semantic.AddNode{ID: "N6", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N6"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N6, kept apart before it was made, merged into N9 as it is made: %v", err)
	}
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-2"}}, "apart already one",
		semantic.SetRule{ID: "RULE-2", Statement: "x", Apart: []string{"N1", "N9"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("a rule keeping apart nodes one already: %v", err)
	}
	must(t, setRule("one after all", semantic.RevokeRule{ID: "RULE-1", Reason: "they are one after all"}))
	apply(t, rt, agents, semantic.MergeNodes{Into: "N9", Nodes: []string{"N2"}})
	read(t, rt, func(r runtime.Reader) error {
		rules, err := r.Rules()
		if err == nil && len(rules) != 0 {
			t.Errorf("rules in effect %+v", rules)
		}
		r1, err := r.Rule("RULE-1")
		if err == nil && (r1.State != semantic.RuleRevoked || r1.Version != 3) {
			t.Errorf("RULE-1 %+v", r1)
		}
		return err
	})
}

// TestARuleAppliesWithinItsScope: a rule applies in its domain, to its
// concept and task, from its version on, and nowhere else.
func TestARuleAppliesWithinItsScope(t *testing.T) {
	r, err := semantic.NewRule("RULE-1", "x", semantic.RuleScope{Domain: "D-pay", Task: "consolidate", From: 5}, nil, semantic.Stamp{})
	must(t, err)
	for scope, want := range map[semantic.RuleScope]bool{
		{Domain: "D-pay", Task: "consolidate", From: 6}:                        true,
		{Domain: "D-pay", Concept: "C-merchant", Task: "consolidate", From: 5}: true,
		{Domain: "D-geo", Task: "consolidate", From: 6}:                        false,
		{Domain: "D-pay", Task: "classify", From: 6}:                           false,
		{Domain: "D-pay", Task: "consolidate", From: 4}:                        false,
	} {
		if r.Applies(scope) != want {
			t.Errorf("applies to %+v: %v", scope, !want)
		}
	}
}

// TestTheRulesThatApplyAreRead: a Semantic Agent reads the rules in effect
// that apply where it judges, as of the version it reads; it may record that
// evidence conflicts with a rule in effect, as an open item about it, but not
// about a rule revoked.
func TestTheRulesThatApplyAreRead(t *testing.T) {
	rt := layered(t)
	rule := runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}}
	before := current(t, rt)
	_, err := correct(t, rt, rule, "names alike", semantic.SetRule{ID: "RULE-1", Statement: "a name alike does not make two firms one",
		Scope: semantic.RuleScope{Domain: "D-pay", Task: "consolidate"}})
	must(t, err)
	_, err = correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-2"}}, "geo only",
		semantic.SetRule{ID: "RULE-2", Statement: "a country is named by its code", Scope: semantic.RuleScope{Domain: "D-geo"}})
	must(t, err)
	ids := func(v runtime.Version, scope semantic.RuleScope) []string {
		t.Helper()
		rules, err := rt.Rules(ctx, v, scope)
		must(t, err)
		var out []string
		for _, r := range rules {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(runtime.Latest, semantic.RuleScope{Domain: "D-pay", Task: "consolidate"}); len(got) != 1 || got[0] != "RULE-1" {
		t.Errorf("rules consolidating in D-pay %v", got)
	}
	if got := ids(runtime.Latest, semantic.RuleScope{Domain: "D-pay", Task: "classify"}); len(got) != 0 {
		t.Errorf("rules classifying in D-pay %v", got)
	}
	if got := ids(before, semantic.RuleScope{Domain: "D-pay", Task: "consolidate"}); len(got) != 0 {
		t.Errorf("rules before any was set %v", got)
	}
	conflict := func(id string) error {
		return try(t, rt, agents, semantic.RaiseUnresolved{ID: id, Index: "X1", Kind: semantic.SemanticConflict,
			Subjects: []semantic.Subject{{Kind: semantic.KindRule, ID: "RULE-1"}, {Kind: semantic.KindNode, ID: "N1"}},
			Note:     "the data say these two are one firm"})
	}
	must(t, conflict("U-1"))
	_, err = correct(t, rt, rule, "revoked", semantic.RevokeRule{ID: "RULE-1", Reason: "too broad"})
	must(t, err)
	if got := ids(runtime.Latest, semantic.RuleScope{Domain: "D-pay", Task: "consolidate"}); len(got) != 0 {
		t.Errorf("rules after RULE-1 was revoked %v", got)
	}
	if err := conflict("U-2"); !errors.Is(err, semantic.ErrState) {
		t.Errorf("an open item about a revoked rule: %v", err)
	}
}

// TestACorrectionIsHeldToItsTypeAndTarget: a person may make, by a
// correction, every operation its type takes, organizers' ones included; a
// correction says why, through Submit as through Correct; it ends only the
// kinds of objects its type corrects, changes what it names, and takes back
// only a correction of what it corrects.
func TestACorrectionIsHeldToItsTypeAndTarget(t *testing.T) {
	rt := layered(t)
	node := func(id string) runtime.Ref { return runtime.Ref{Kind: semantic.KindNode, ID: id} }
	relation := func(id string) runtime.Ref { return runtime.Ref{Kind: semantic.KindRelation, ID: id} }
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsClassification, Target: node("N8")}, "a fact the Workers found",
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}}); err != nil {
		t.Errorf("a node added by a classification correction: %v", err)
	}
	_, err := rt.Submit(ctx, person, runtime.ChangeRequest{Key: "no-why", Base: current(t, rt),
		Correction: &runtime.Corrected{Type: runtime.CorrectsVerification, Target: node("N1")},
		Ops:        []semantic.Op{semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted}}})
	if !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a correction saying no why, through Submit: %v", err)
	}
	for name, c := range map[string]struct {
		c   runtime.Corrected
		ops []semantic.Op
	}{
		"a relationship correction ending a node": {runtime.Corrected{Type: runtime.CorrectsRelationship, Target: relation("R1")},
			[]semantic.Op{semantic.Invalidate{Kind: semantic.KindNode, ID: "N8", Reason: "x"}}},
		"a correction of R1 changing R2": {runtime.Corrected{Type: runtime.CorrectsRelationship, Target: relation("R1")},
			[]semantic.Op{semantic.Invalidate{Kind: semantic.KindRelation, ID: "R2", Reason: "x"}}},
	} {
		if _, err := correct(t, rt, c.c, "wrong: "+name, c.ops...); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	refuted, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: node("N1")}, "N1 refuted",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	must(t, err)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: node("N2"), Revokes: refuted.Request.ID}, "N2 verified",
		semantic.VerifyNode{Node: "N2", Verification: semantic.Verified}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a correction of N2 taking back one of N1: %v", err)
	}
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: node("N1"), Revokes: refuted.Request.ID}, "N1 refuted too soon",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified}); err != nil {
		t.Errorf("a correction of N1 taking back one of N1: %v", err)
	}
}

// TestACorrectionRechecksWhatRestsOnWhatItChanged: what rests on what a
// correction changed is rechecked, in the same version, for the Semantic
// Agents to verify again; the correction waits for none of it.
func TestACorrectionRechecksWhatRestsOnWhatItChanged(t *testing.T) {
	rt := layered(t)
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, "N1 does not hold",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	must(t, err)
	open := rechecks(t, rt)
	for _, id := range []string{"node:S1", "index:X1", "relation:R1"} {
		if open[id] == nil || !strings.Contains(open[id].Causes[0], "N1") {
			t.Errorf("rechecks %v: want %s, resting on N1", sortedKeys(open), id)
		}
	}
}

// TestARuleKeepsNodesApartFromItsVersionOn: a rule applying from a later
// version keeps no nodes apart before it.
func TestARuleKeepsNodesApartFromItsVersionOn(t *testing.T) {
	rt := layered(t)
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-later"}}, "from v100",
		semantic.SetRule{ID: "RULE-later", Statement: "N1 and N2 apart, later", Scope: semantic.RuleScope{From: 100}, Apart: []string{"N1", "N2"}})
	must(t, err)
	if err := try(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}}); err != nil {
		t.Errorf("a merge before the rule applies: %v", err)
	}
}

// TestARuleIsAPersonsCorrection: a rule is set or revoked only by a rule
// correction, once in a request, so that each of its versions is in the
// change log.
func TestARuleIsAPersonsCorrection(t *testing.T) {
	rt := layered(t)
	set := semantic.SetRule{ID: "RULE-1", Statement: "N1 and N2 apart", Apart: []string{"N1", "N2"}}
	if err := try(t, rt, person, set); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a rule set by no correction: %v", err)
	}
	rule := runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}}
	_, err := correct(t, rt, rule, "apart", set)
	must(t, err)
	if _, err := correct(t, rt, rule, "twice", semantic.SetRule{ID: "RULE-1", Statement: "N1 and N2 are apart", Apart: []string{"N1", "N2"}},
		semantic.SetRule{ID: "RULE-1", Statement: "N1 and N2 are not one", Apart: []string{"N1", "N2"}}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a rule revised twice in one request: %v", err)
	}
}

// TestACorrectionMadeOnAStaleTargetIsAConflict: a correction whose target
// changed after the version it was made on is a conflict, though the request
// changes the target nothing itself.
func TestACorrectionMadeOnAStaleTargetIsAConflict(t *testing.T) {
	rt := layered(t)
	base := current(t, rt)
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})
	_, err := rt.Correct(ctx, person, runtime.Corrected{Type: runtime.CorrectsEvidence, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}},
		runtime.ChangeRequest{Key: "stale-target", Base: base, Reason: "E2 supports N1 too",
			Ops: []semantic.Op{semantic.LinkEvidence{ID: "L9", Evidence: "E2", Node: "N1", Stance: semantic.Supports}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("a correction of N1, reclassified since the base: %v", err)
	}
}

// TestARuleAppliesToMergesFromItsVersionOn: nodes a later rule keeps apart
// may be merged before it applies; once it applies, it refuses merges into
// what they are in, and no others.
func TestARuleAppliesToMergesFromItsVersionOn(t *testing.T) {
	rt := layered(t)
	v := current(t, rt)
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-soon"}}, "from soon",
		semantic.SetRule{ID: "RULE-soon", Statement: "N1 and N2 apart", Scope: semantic.RuleScope{From: int(v) + 3}, Apart: []string{"N1", "N2"}})
	must(t, err)
	apply(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}})
	apply(t, rt, agents, semantic.AddNode{ID: "N7", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "y", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}})
	apply(t, rt, agents, semantic.MergeNodes{Into: "N7", Nodes: []string{"N8"}})
	if err := try(t, rt, agents, semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "z", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.MergeNodes{Into: "N1", Nodes: []string{"N9"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("a merge into N1, which N2 is in against RULE-soon, now applying: %v", err)
	}
}

// TestEveryOperationOfACorrectionNamesItsTarget: a correction of N1 does
// nothing that names none of it, as verifying N2 alongside.
func TestEveryOperationOfACorrectionNamesItsTarget(t *testing.T) {
	rt := layered(t)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, "N1 and N2",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted}, semantic.VerifyNode{Node: "N2", Verification: semantic.Refuted}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a correction of N1 verifying N2 too: %v", err)
	}
}

// TestARuleKeepsNodesApartWithinItsScope: a rule keeps nodes apart where it
// applies, and refuses no merge elsewhere: a rule of another domain, or of
// another task than consolidating, refuses none.
func TestARuleKeepsNodesApartWithinItsScope(t *testing.T) {
	rt := layered(t)
	for id, scope := range map[string]semantic.RuleScope{"RULE-geo": {Domain: "D-geo"}, "RULE-classify": {Task: "classify"}} {
		_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: id}}, "scoped "+id,
			semantic.SetRule{ID: id, Statement: "N1 and N2 apart, there", Scope: scope, Apart: []string{"N1", "N2"}})
		must(t, err)
	}
	if err := try(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}}); err != nil {
		t.Errorf("a merge in D-pay, by rules of D-geo and of classifying: %v", err)
	}
}

// TestACorrectionNamesItsTargetByKindToo: a correction of rule N1 does not
// verify node N1, of the same ID.
func TestACorrectionNamesItsTargetByKindToo(t *testing.T) {
	rt := layered(t)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindRule, ID: "N1"}}, "the rule N1",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a correction of rule N1 verifying node N1: %v", err)
	}
}

// TestEveryPersonsChangeIsInTheHistory: a person's request made without
// the contract of corrections is in their history too, of no type; a
// correction taken back by a request that found it undone already is taken
// back, and is not taken back again.
func TestEveryPersonsChangeIsInTheHistory(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.VerifyNode{Node: "N2", Verification: semantic.Verified})
	all, err := rt.Corrections(ctx, runtime.CorrectionFilter{})
	must(t, err)
	if !slices.ContainsFunc(all, func(r runtime.CorrectionRecord) bool { return r.Type == "" && r.Status == runtime.CorrectionEffective }) {
		t.Errorf("history %+v: want the request made without the contract, of no type", all)
	}

	n1 := runtime.Ref{Kind: semantic.KindNode, ID: "N1"}
	refuted, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1}, "N1 refuted",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	must(t, err)
	apply(t, rt, agents, semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified})
	back := runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1, Revokes: refuted.Request.ID}
	if _, err := correct(t, rt, back, "refuted wrongly", semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified}); err != nil {
		t.Fatal(err)
	}
	revoked, err := rt.Corrections(ctx, runtime.CorrectionFilter{Status: runtime.CorrectionRevoked})
	must(t, err)
	if len(revoked) != 1 || revoked[0].ID != refuted.Request.ID {
		t.Errorf("revoked %+v: want N1's refutation, taken back by a request changing nothing", revoked)
	}
	if _, err := correct(t, rt, back, "again", semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("taking it back again: %v", err)
	}
}

// TestARevocationTakesTheCorrectionBack: a request taking back a correction
// leaves what it corrected otherwise than the correction left it; one
// leaving it so is refused.
func TestARevocationTakesTheCorrectionBack(t *testing.T) {
	rt := layered(t)
	n1 := runtime.Ref{Kind: semantic.KindNode, ID: "N1"}
	refuted, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1}, "N1 refuted",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	must(t, err)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1, Revokes: refuted.Request.ID}, "refuted again",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a revocation leaving N1 refuted: %v", err)
	}
}

// TestACorrectionRechecksWhatItChangedUnnamed: what a correction changed
// without naming it, as an index the merge it makes leaves organizing the
// node merged into, is rechecked too.
func TestACorrectionRechecksWhatItChangedUnnamed(t *testing.T) {
	rt := layered(t)
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsConsolidation, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N2"}}, "one merchant",
		semantic.MergeNodes{Into: "N2", Nodes: []string{"N1"}})
	must(t, err)
	if open := rechecks(t, rt); open["index:X1"] == nil {
		t.Errorf("rechecks %v: want X1, which the merge left organizing N2", sortedKeys(open))
	}
}

// TestARuleSaidAgainIsAsItWas: a rule revised and revised back has the
// digest it had.
func TestARuleSaidAgainIsAsItWas(t *testing.T) {
	rt := layered(t)
	rule := runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}}
	say := func(why, statement string) runtime.Receipt {
		t.Helper()
		rc, err := correct(t, rt, rule, why, semantic.SetRule{ID: "RULE-1", Statement: statement, Apart: []string{"N1", "N2"}})
		must(t, err)
		return rc
	}
	first := say("a", "apart")
	say("b", "kept apart")
	back := say("c", "apart")
	if first.Changes[0].Digest() != back.Changes[0].Digest() {
		t.Error("RULE-1 said again as it was has another digest")
	}
}

// TestARevocationChangesBackWhatTheCorrectionChanged: a revocation changes
// back something the correction changed: reclassifying a node refuted takes
// back no refutation; a link of evidence a correction made is taken back by
// invalidating the link, which names not the evidence it corrected.
func TestARevocationChangesBackWhatTheCorrectionChanged(t *testing.T) {
	rt := layered(t)
	n1 := runtime.Ref{Kind: semantic.KindNode, ID: "N1"}
	refuted, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1}, "N1 refuted",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	must(t, err)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsClassification, Target: n1, Revokes: refuted.Request.ID}, "classified instead",
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a classification taking back N1's refutation: %v", err)
	}

	e2 := runtime.Ref{Kind: semantic.KindEvidence, ID: "E2"}
	linked, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsEvidence, Target: e2}, "E2 supports N3",
		semantic.LinkEvidence{ID: "L9", Evidence: "E2", Node: "N3", Stance: semantic.Supports})
	must(t, err)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsEvidence, Target: e2, Revokes: linked.Request.ID}, "E2 does not support N3",
		semantic.Invalidate{Kind: semantic.KindEvidenceLink, ID: "L9", Reason: "not about N3"}); err != nil {
		t.Errorf("L9, made by the correction of E2, invalidated to take it back: %v", err)
	}
}

// TestARevocationRestoresWhatTheCorrectionRemoved: a correction that made
// a verified node unverified, leaving its verification out, is taken back by
// verifying it again.
func TestARevocationRestoresWhatTheCorrectionRemoved(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents, semantic.VerifyNode{Node: "N1", Verification: semantic.Verified})
	n1 := runtime.Ref{Kind: semantic.KindNode, ID: "N1"}
	unverified, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1}, "not verified yet",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified})
	must(t, err)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1, Revokes: unverified.Request.ID}, "verified after all",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Verified}); err != nil {
		t.Errorf("N1 verified again, taking back its unverification: %v", err)
	}
}

// TestARuleOfAConceptKeepsItsMembersApartAnywhere: a rule keeping apart
// members of a concept refuses their merge into a node of no concept made
// for it.
func TestARuleOfAConceptKeepsItsMembersApartAnywhere(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}, semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"})
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-m"}}, "two merchants",
		semantic.SetRule{ID: "RULE-m", Statement: "N1 and N2 are two merchants", Scope: semantic.RuleScope{Concept: "C-merchant"}, Apart: []string{"N1", "N2"}})
	must(t, err)
	if err := try(t, rt, agents, semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Entity, Statement: "one", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1", "N2"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N1 and N2 merged into N9, of no concept: %v", err)
	}
}

// TestARuleKeepsNodesApartDownTheirMerges: a rule applying to a node one of
// them is merged into refuses their merge into a node it does not apply to,
// made for it.
func TestARuleKeepsNodesApartDownTheirMerges(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "K", Domain: "D-pay", Kind: semantic.Entity, Statement: "k", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.ClassifyNode{Node: "K", Concept: "C-merchant"},
		semantic.MergeNodes{Into: "K", Nodes: []string{"N1"}})
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-k"}}, "two merchants",
		semantic.SetRule{ID: "RULE-k", Statement: "N1 and N2 are two merchants", Scope: semantic.RuleScope{Concept: "C-merchant"}, Apart: []string{"N1", "N2"}})
	must(t, err)
	if err := try(t, rt, agents, semantic.MergeNodes{Into: "K", Nodes: []string{"N2"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N2 merged into K, a merchant: %v", err)
	}
	if err := try(t, rt, agents, semantic.AddNode{ID: "L", Domain: "D-pay", Kind: semantic.Entity, Statement: "l", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "L", Nodes: []string{"K", "N2"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("K and N2 merged into L, of no concept: %v", err)
	}
}

// TestARevocationIsNotARecheckReopened: a correction that only reopened the
// recheck of what another corrected, linking more evidence, takes nothing
// back.
func TestARevocationIsNotARecheckReopened(t *testing.T) {
	rt := layered(t)
	n3 := runtime.Ref{Kind: semantic.KindNode, ID: "N3"}
	linked, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsEvidence, Target: n3}, "E2 supports N3",
		semantic.LinkEvidence{ID: "L9", Evidence: "E2", Node: "N3", Stance: semantic.Supports})
	must(t, err)
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsEvidence, Target: n3, Revokes: linked.Request.ID}, "more evidence",
		semantic.LinkEvidence{ID: "L10", Evidence: "E1", Node: "N3", Stance: semantic.Supports}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("another link to N3 taking back L9: %v", err)
	}
}

// TestARevocationIsJudgedByWhatTheCorrectionItselfChanged: what a merge
// changed without naming it, an index it left organizing the node merged
// into, changed since by another, takes nothing of the merge back.
func TestARevocationIsJudgedByWhatTheCorrectionItselfChanged(t *testing.T) {
	rt := layered(t)
	n2 := runtime.Ref{Kind: semantic.KindNode, ID: "N2"}
	merged, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsConsolidation, Target: n2}, "one merchant",
		semantic.MergeNodes{Into: "N2", Nodes: []string{"N1"}})
	must(t, err)
	apply(t, rt, agents, semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N2", "N5"}})
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsConsolidation, Target: n2, Revokes: merged.Request.ID}, "related instead",
		semantic.Relate{ID: "R9", Type: "RT-about", From: "N2", To: "N3"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a relation taking back the merge of N1 into N2, which stands: %v", err)
	}
}

// TestACorrectionIsRecordedOnceAtItsVersion: a correction changing nothing
// is recorded at the version it was taken at; one invalidating a relation
// that carried a change rechecks what it carried once.
func TestACorrectionIsRecordedOnceAtItsVersion(t *testing.T) {
	rt := layered(t)
	n1 := runtime.Ref{Kind: semantic.KindNode, ID: "N1"}
	if _, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: n1}, "already unverified",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified}); err != nil {
		t.Fatal(err)
	}
	records, err := rt.Corrections(ctx, runtime.CorrectionFilter{Status: runtime.CorrectionUnchanged})
	must(t, err)
	if len(records) != 1 || records[0].Result != current(t, rt) {
		t.Errorf("an unchanged correction %+v: want it at version %d", records, current(t, rt))
	}
	_, err = correct(t, rt, runtime.Corrected{Type: runtime.CorrectsRelationship, Target: runtime.Ref{Kind: semantic.KindRelation, ID: "R2"}}, "N5 defines nothing of N2",
		semantic.Invalidate{Kind: semantic.KindRelation, ID: "R2", Reason: "not so"})
	must(t, err)
	if n2 := rechecks(t, rt)["node:N2"]; n2 == nil || n2.Impacts != 1 || len(n2.Causes) != 1 {
		t.Errorf("N2's recheck %+v: want it opened once, by the correction", n2)
	}
}

// TestCorrectionContractsAreTheOnesCheckedAndCopies: the contracts given out
// are the ones a correction is checked against, and changing what was given
// changes nothing of them.
func TestCorrectionContractsAreTheOnesCheckedAndCopies(t *testing.T) {
	contracts := runtime.CorrectionContracts()
	if len(contracts) != 8 {
		t.Fatalf("the contracts of %d types of correction", len(contracts))
	}
	classification := contracts[runtime.CorrectsClassification]
	if !slices.Equal(classification.Verbs, []string{"classify node", "add node", "invalidate"}) ||
		!slices.Equal(classification.Invalidates, []semantic.ObjectKind{semantic.KindNode}) {
		t.Errorf("a classification correction may %+v", classification)
	}
	classification.Verbs[0], classification.Invalidates[0] = "merge nodes", semantic.KindRelation
	again := runtime.CorrectionContracts()[runtime.CorrectsClassification]
	if again.Verbs[0] != "classify node" || again.Invalidates[0] != semantic.KindNode {
		t.Errorf("changing what was given changed the contract: %+v", again)
	}
	if rule := contracts[runtime.CorrectsRule]; len(rule.Invalidates) != 0 {
		t.Errorf("a rule correction may invalidate %v", rule.Invalidates)
	}
}
