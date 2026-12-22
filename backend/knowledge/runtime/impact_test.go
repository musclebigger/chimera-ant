package runtime_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/semantic"
)

// What a change affects (#14), through Submit, on a real database.

// layered is withManual organized further:
//
//	E1 (payments, mcc, psp_reference=1) supports N1
//	E2 (payments, merchant, psp_reference=2) supports N2
//	E3 (manual.md, fraud definition, §7) supports N5
//	S1 is drawn from N1 and N2; index X1 organizes N1
//	R1: N1 about N3, which does not propagate
//	R2: N5 defines N2, which propagates
func layered(t *testing.T) *runtime.Runtime {
	t.Helper()
	rt := withManual(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N5", Domain: "D-pay", Kind: semantic.Fact, Statement: "fraud is a share of amount", Sources: []semantic.Source{{Work: "W3", Candidate: "c1"}}},
		semantic.DefineRelationType{ID: "RT-defines", Name: "defines", Definition: "the From defines how the To is counted", Propagates: true},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"},
		semantic.RecordEvidence{ID: "E2", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"},
			Location: "psp_reference=2", Quote: "55139"},
		semantic.RecordEvidence{ID: "E3", Source: semantic.Source{Work: "W3", Candidate: "c1"}, Field: semantic.Field{Source: "manual.md", Name: "fraud definition"}, Quote: "amount"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N1", Stance: semantic.Supports},
		semantic.LinkEvidence{ID: "L2", Evidence: "E2", Node: "N2", Stance: semantic.Supports},
		semantic.LinkEvidence{ID: "L3", Evidence: "E3", Node: "N5", Stance: semantic.Supports},
		semantic.AddNode{ID: "S1", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "the busiest merchant is a gym", DerivedFrom: []string{"N1", "N2"}},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1"}},
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N1", To: "N3"},
		semantic.Relate{ID: "R2", Type: "RT-defines", From: "N5", To: "N2"})
	return rt
}

// rechecks are the open rechecks, by ID.
func rechecks(t *testing.T, rt *runtime.Runtime) map[string]*semantic.Recheck {
	t.Helper()
	open := map[string]*semantic.Recheck{}
	read(t, rt, func(r runtime.Reader) error {
		all, err := r.OpenRechecks()
		for _, x := range all {
			open[x.ID] = x
		}
		return err
	})
	return open
}

func sortedKeys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestACorrectedRecordRechecksWhatRestsOnIt(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	// Only the evidence at the corrected record is to be verified again.
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1 at the corrected record %+v", e)
	}
	if e := evidence(t, rt, "E2"); e.Validity != semantic.Valid {
		t.Errorf("E2 at another record %+v", e)
	}
	// What rests on it, through the dependencies, and not N3, which N1 is
	// merely about.
	open := rechecks(t, rt)
	if got := sortedKeys(open); !slices.Equal(got, []string{"index:X1", "node:N1", "node:S1", "relation:R1"}) {
		t.Fatalf("rechecks %v", got)
	}
	if n1 := open["node:N1"]; !n1.Direct || !strings.Contains(n1.Causes[0], "source payments corrected at psp_reference=1 to sha256:cd34") {
		t.Errorf("N1's recheck %+v", n1)
	}
	if s1 := open["node:S1"]; s1.Direct || !slices.Equal(s1.Paths[0], []string{"evidence E1", "node N1", "node S1"}) {
		t.Errorf("S1's recheck %+v", s1)
	}
	// Being affected does not make it wrong.
	read(t, rt, func(r runtime.Reader) error {
		n, err := r.Node("N1")
		if err == nil && (n.State != semantic.Unclassified || n.Verified() != semantic.Unverified) {
			t.Errorf("N1 rechecked %+v", n)
		}
		return err
	})
}

func TestAChangePropagatesOnlyAlongRelationsThatPropagate(t *testing.T) {
	rt := layered(t)
	// A correction of the manual, a document, at the place the evidence is.
	apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:78", Historical: true, Change: semantic.Corrected,
		Locations: []string{"§7, paragraph 2"}})
	open := rechecks(t, rt)
	if got := sortedKeys(open); !slices.Equal(got, []string{"node:N2", "node:N5", "node:S1", "relation:R2"}) {
		t.Fatalf("rechecks %v", got)
	}
	if n2 := open["node:N2"]; !slices.Equal(n2.Paths[0], []string{"evidence E3", "node N5", "relation R2", "node N2"}) {
		t.Errorf("N2's recheck %+v", n2)
	}
	// A chain of propagating relations going round ends.
	apply(t, rt, agents, semantic.Relate{ID: "R3", Type: "RT-defines", From: "N2", To: "N5"})
	im, err := rt.Impact(ctx, []runtime.Ref{{Kind: semantic.KindEvidence, ID: "E3"}})
	must(t, err)
	var got []string
	for _, a := range im.Affected {
		got = append(got, string(a.Kind)+" "+a.ID)
	}
	if im.Version != current(t, rt) || !slices.Equal(got, []string{"node N5", "relation R2", "relation R3", "node N2", "node S1"}) {
		t.Errorf("impact of E3 at version %d: %v", im.Version, got)
	}
}

func TestAStructuralChangeOrALossTouchesWhatItNames(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Restructured, Fields: []string{"merchant"}})
	if e1, e2 := evidence(t, rt, "E1"), evidence(t, rt, "E2"); e1.Validity != semantic.Valid || e2.Validity != semantic.Pending || !e2.Verifiable() {
		t.Errorf("after merchant was restructured: E1 %+v, E2 %+v", e1, e2)
	}
	// What can no longer be read cannot be verified again.
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Gone, Locations: []string{"psp_reference=1"}})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending || e.Verifiable() {
		t.Errorf("E1 gone %+v", e)
	}
	if got := sortedKeys(rechecks(t, rt)); !slices.Contains(got, "node:N1") || !slices.Contains(got, "node:N2") {
		t.Errorf("rechecks %v", got)
	}
	if err := try(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "v9", Change: "renamed"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("an unknown change: %v", err)
	}
}

func TestARecheckIsResolvedAndOpensAgainOnTheNextChange(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	base := current(t, rt)
	// The Semantic Agents verify N1 again, and say what they found, in one
	// request: the change log keeps both.
	rc, err := submit(t, rt, agents, semantic.VerifyNode{Node: "N1", Verification: semantic.Verified},
		semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds})
	must(t, err)
	if got := summary(rc.Changes); !slices.Equal(got, []string{"node N1 modified", "recheck node:N1 modified"}) {
		t.Errorf("resolving changed %v", got)
	}
	if _, ok := rechecks(t, rt)["node:N1"]; ok {
		t.Error("N1's recheck is still open")
	}
	if err := try(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("resolved twice: %v", err)
	}
	// Another change opens it again, with that change only.
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ef56", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	n1 := rechecks(t, rt)["node:N1"]
	if n1 == nil || len(n1.Causes) != 1 || !strings.Contains(n1.Causes[0], "sha256:ef56") || n1.Outcome != "" {
		t.Fatalf("N1's recheck opened again %+v", n1)
	}
	// What was made against the version before it opened again is not taken
	// for it.
	_, err = rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "stale", Base: base,
		Ops: []semantic.Op{semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.Amended}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("a resolution on the version before: %v", err)
	}
}

// TestTwoCorrectionsOfOneVersionAreTwoCauses: two corrections of different
// records, saying the same version, affect a synthesis twice: a resolution
// made after the first only is not taken.
func TestTwoCorrectionsOfOneVersionAreTwoCauses(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	base := current(t, rt)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	if s1 := rechecks(t, rt)["node:S1"]; s1 == nil || len(s1.Causes) != 2 {
		t.Fatalf("S1's recheck %+v: want both corrections", s1)
	}
	_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "after-first", Base: base,
		Ops: []semantic.Op{semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "S1", Outcome: semantic.StillHolds}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("a resolution made after the first correction only: %v", err)
	}
}

// TestEvidenceRecordedFromWhatIsGoneCannotBeVerified: evidence recorded after
// part of its source was said to be gone, from that part, is to be verified
// again and cannot be; from elsewhere, it is as its version says.
func TestEvidenceRecordedFromWhatIsGoneCannotBeVerified(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Historical: true, Change: semantic.Gone, Fields: []string{"mcc"}})
	apply(t, rt, agents,
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"},
		semantic.RecordEvidence{ID: "E2", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "x"})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending || e.Verifiable() {
		t.Errorf("evidence from a field gone %+v", e)
	}
	if e := evidence(t, rt, "E2"); e.Validity != semantic.Valid || !e.Verifiable() {
		t.Errorf("evidence from a field not gone %+v", e)
	}
}

// TestTheImpactOfASourceIsWhatItsEvidenceSupports: what a change of a data
// source would affect is what an update of it rechecks.
func TestTheImpactOfASourceIsWhatItsEvidenceSupports(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:77", Historical: true})
	im, err := rt.Impact(ctx, []runtime.Ref{{Kind: semantic.KindDataSource, ID: "manual.md"}})
	must(t, err)
	var got []string
	for _, a := range im.Affected {
		got = append(got, string(a.Kind)+" "+a.ID)
	}
	if !slices.Equal(got, []string{"evidence E3", "node N5", "relation R2", "node N2", "node S1"}) {
		t.Errorf("impact of manual.md: %v", got)
	}
}

// TestARecheckReadsAsItWasAtAVersion: a recheck, kept by version, reads as it
// was then.
func TestARecheckReadsAsItWasAtAVersion(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	opened := current(t, rt)
	apply(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds})
	at(t, rt, opened, func(s runtime.Snapshot) error {
		r, err := s.Recheck(semantic.RecheckID(semantic.KindNode, "N1"))
		if err == nil && (r.State != semantic.Open || len(r.Paths) != 1) {
			t.Errorf("N1's recheck at version %d %+v", opened, r)
		}
		return err
	})
}

// TestOperationsReadAsBeforeWhatTheyDidNotSay: an operation that says
// nothing of what #14 added reads as it did before, so a request recorded
// before replays under its key.
func TestOperationsReadAsBeforeWhatTheyDidNotSay(t *testing.T) {
	for _, c := range []struct {
		op     semantic.Op
		before string
	}{
		{semantic.UpdateSource{Source: "payments", Version: "v2"}, `{"Source":"payments","Version":"v2","Historical":false}`},
		{semantic.DefineRelationType{ID: "RT1", Name: "about", Definition: "x"}, `{"ID":"RT1","Name":"about","Definition":"x"}`},
	} {
		if data, err := json.Marshal(c.op); err != nil || string(data) != c.before {
			t.Errorf("%T reads %s, %v; before it read %s", c.op, data, err, c.before)
		}
	}
}

// TestWhatIsGoneStaysGone: evidence lost with its field stays unverifiable
// when its source is updated again, older versions readable.
func TestWhatIsGoneStaysGone(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Historical: true, Change: semantic.Gone, Fields: []string{"mcc"}})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true})
	if e := evidence(t, rt, "E1"); e.Verifiable() {
		t.Errorf("E1, from a field gone, after another update %+v", e)
	}
	if err := try(t, rt, agents, semantic.ReviewEvidence{Evidence: "E1", Validity: semantic.Valid}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("E1 reviewed as valid: %v", err)
	}
}

// TestEveryImpactIsAChangeOfTheRecheck: the same change said again with less
// readable changes the evidence, and so the recheck: a resolution made
// before it is not taken.
func TestEveryImpactIsAChangeOfTheRecheck(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true})
	base := current(t, rt)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34"})
	_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "before", Base: base,
		Ops: []semantic.Op{semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("a resolution made before the evidence became unreadable: %v", err)
	}
}

// TestTheImpactOfALinkIsWhatItSupports: what ending a link would affect is
// what it is linked to, and what rests on that.
func TestTheImpactOfALinkIsWhatItSupports(t *testing.T) {
	rt := layered(t)
	im, err := rt.Impact(ctx, []runtime.Ref{{Kind: semantic.KindEvidenceLink, ID: "L1"}})
	must(t, err)
	var got []string
	for _, a := range im.Affected {
		got = append(got, string(a.Kind)+" "+a.ID)
	}
	if len(got) == 0 || got[0] != "node N1" || !slices.Contains(got, "node S1") {
		t.Errorf("impact of L1: %v", got)
	}
}

// TestANewlyReportedLossIsAnImpact: evidence already unreadable since an
// update, said afterwards to be gone, reopens what rests on it.
func TestANewlyReportedLossIsAnImpact(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34"})
	apply(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Gone, Fields: []string{"mcc"}})
	if n1 := rechecks(t, rt)["node:N1"]; n1 == nil {
		t.Error("N1's recheck stayed resolved once its evidence was said to be gone")
	}
}

// TestTheSameNotificationAgainChangesNothing: told again what it was told,
// with older versions said to be readable, evidence gone stays as it was, and
// nothing is rechecked.
func TestTheSameNotificationAgainChangesNothing(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Gone, Fields: []string{"mcc"}})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true})
	if rc, err := submit(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true}); err != nil || rc.Request.Status != runtime.NoOp {
		t.Errorf("the same notification again: %+v, %v", rc.Request, err)
	}
}

// TestDatabaseEvidenceWithoutAPlaceIsTouchedByAnyRecord: database evidence
// that says no record, as an aggregate does, is touched by a correction or a
// loss of any record of its source.
func TestDatabaseEvidenceWithoutAPlaceIsTouchedByAnyRecord(t *testing.T) {
	rt := withManual(t)
	aggregate := production.Field{Source: "payments", Type: semantic.Database, Name: "eur_amount", Version: "sha256:ab12"}
	must(t, rt.WriteWork(ctx, worker1, "W4", "T4", []production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "the total amount", Fields: []production.Field{aggregate}}},
		accepted("worker-1", "T4")))
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E4", Source: semantic.Source{Work: "W4", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "eur_amount"}, Quote: "12697297.46"})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=9"}})
	if e := evidence(t, rt, "E4"); e.Validity != semantic.Pending {
		t.Errorf("an aggregate after a record of its source was corrected %+v", e)
	}
	// Recorded after a record was lost, it cannot be verified either.
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Gone, Locations: []string{"psp_reference=8"}})
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E5", Source: semantic.Source{Work: "W4", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "eur_amount"}, Quote: "x"})
	if e := evidence(t, rt, "E5"); e.Verifiable() {
		t.Errorf("an aggregate recorded after a record was lost %+v", e)
	}
}

// TestALocalChangeNamesWhereItIs: a correction names its records or places,
// a restructuring its fields.
func TestALocalChangeNamesWhereItIs(t *testing.T) {
	rt := layered(t)
	for _, op := range []semantic.UpdateSource{
		{Source: "payments", Version: "v9", Change: semantic.Corrected},
		{Source: "payments", Version: "v9", Change: semantic.Restructured},
		{Source: "payments", Version: "v9", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}, Fields: []string{"mcc"}},
		{Source: "payments", Version: "v9", Change: semantic.Restructured, Fields: []string{"mcc"}, Locations: []string{"psp_reference=1"}},
	} {
		if err := try(t, rt, person, op); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s naming %v and %v: %v", op.Change, op.Locations, op.Fields, err)
		}
	}
}

// TestTwoCorrectionsTouchingOneAggregateAreTwoImpacts: two records corrected
// in one version, each touching an aggregate, recheck what rests on it twice:
// a verification after the first is not taken for the second.
func TestTwoCorrectionsTouchingOneAggregateAreTwoImpacts(t *testing.T) {
	rt := withManual(t)
	aggregate := production.Field{Source: "payments", Type: semantic.Database, Name: "eur_amount", Version: "sha256:ab12"}
	must(t, rt.WriteWork(ctx, worker1, "W4", "T4", []production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "the total amount", Fields: []production.Field{aggregate}}},
		accepted("worker-1", "T4")))
	apply(t, rt, agents,
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Fact, Statement: "the total amount", Sources: []semantic.Source{{Work: "W4", Candidate: "c1"}}},
		semantic.RecordEvidence{ID: "E4", Source: semantic.Source{Work: "W4", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "eur_amount"}, Quote: "12697297.46"},
		semantic.LinkEvidence{ID: "L4", Evidence: "E4", Node: "N4", Stance: semantic.Supports})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=8"}})
	apply(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N4", Outcome: semantic.StillHolds})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=9"}})
	if n4 := rechecks(t, rt)["node:N4"]; n4 == nil {
		t.Error("N4's recheck stayed resolved after a second record of its aggregate was corrected")
	}
}

// TestOlderVersionsUnreadableTellOnAllTheirEvidence: told older versions can
// no longer be read, evidence read from them cannot be verified again, even
// where the change did not touch it.
func TestOlderVersionsUnreadableTellOnAllTheirEvidence(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	if e := evidence(t, rt, "E2"); e.Validity != semantic.Valid || e.Verifiable() {
		t.Errorf("E2, read from an older version no longer readable, not touched %+v", e)
	}
}

// TestAReviewedLossStaysReviewed: lost evidence found inapplicable stays so
// when a notification already taken in is told again.
func TestAReviewedLossStaysReviewed(t *testing.T) {
	rt := layered(t)
	update := semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true}
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Gone, Fields: []string{"mcc"}})
	apply(t, rt, person, update)
	apply(t, rt, agents, semantic.ReviewEvidence{Evidence: "E1", Validity: semantic.Inapplicable},
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted},
		semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.Invalid})
	if rc, err := submit(t, rt, person, update); err != nil || rc.Request.Status != runtime.NoOp {
		t.Errorf("the update told again: %+v, %v", rc.Request, err)
	}
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Inapplicable {
		t.Errorf("E1 after the loss was told again %+v", e)
	}
}

// TestANewCorrectionLeavesTouchedEvidenceToBeVerified: evidence verified again
// after a correction is to be verified again after another touching it, of
// the same version.
func TestANewCorrectionLeavesTouchedEvidenceToBeVerified(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, agents, semantic.ReviewEvidence{Evidence: "E1", Validity: semantic.Valid})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Corrected,
		Locations: []string{"psp_reference=1", "psp_reference=3"}})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1 after another correction touching it %+v", e)
	}
}

// TestASourceBackAtAVersionIsTakenIn: a source updated to a version, another,
// and back is back at the first.
func TestASourceBackAtAVersionIsTakenIn(t *testing.T) {
	rt := layered(t)
	for _, v := range []string{"sha256:78", "sha256:79", "sha256:78"} {
		apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: v, Historical: true})
	}
	if e := evidence(t, rt, "E3"); e.SourceNow != "sha256:78" || e.Validity != semantic.Pending {
		t.Errorf("E3 once its source is back at 78 %+v", e)
	}
}

// TestChangesAreToldApartByWhatTheyName: a place named with a comma in it is
// not the two places it reads like.
func TestChangesAreToldApartByWhatTheyName(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1, psp_reference=3"}})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1", "psp_reference=3"}})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1 after a correction of its record %+v", e)
	}
}

// TestLostEvidenceDoesNotHoldAgainWithItsVersion: evidence whose field is
// gone does not hold again because its source is back at the version it was
// read from.
func TestLostEvidenceDoesNotHoldAgainWithItsVersion(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Gone, Fields: []string{"mcc"}})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12"})
	if e := evidence(t, rt, "E1"); e.Validity == semantic.Valid {
		t.Errorf("E1, from a field gone, with its source back at its version %+v", e)
	}
}

// TestAChangeReachesThroughAMergedSynthesis: a synthesis drawn from an
// affected node, since merged into another, and that other are affected.
func TestAChangeReachesThroughAMergedSynthesis(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "S2", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "the busiest merchant is a gym, again", DerivedFrom: []string{"N1", "N2"}},
		semantic.MergeNodes{Into: "S1", Nodes: []string{"S2"}})
	im, err := rt.Impact(ctx, []runtime.Ref{{Kind: semantic.KindEvidence, ID: "E1"}})
	must(t, err)
	var got []string
	for _, a := range im.Affected {
		got = append(got, string(a.Kind)+" "+a.ID)
	}
	if !slices.Contains(got, "node S2") || !slices.Contains(got, "node S1") {
		t.Errorf("impact of E1: %v", got)
	}
}

// TestEvidenceRecordedAfterACorrectionOfItsVersionIsToBeVerified: evidence
// recorded after its record was corrected, the source keeping its version,
// is to be verified again.
func TestEvidenceRecordedAfterACorrectionOfItsVersionIsToBeVerified(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("evidence recorded after its record was corrected %+v", e)
	}
}

// TestEveryImpactKeepsItsPath: two changes told alike, one touching E1 and
// the other E2, affect S1 along both.
func TestEveryImpactKeepsItsPath(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1", "y, psp_reference=2"}})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=1, y", "psp_reference=2"}})
	s1 := rechecks(t, rt)["node:S1"]
	if s1 == nil || s1.Causes[0] != s1.Causes[len(s1.Causes)-1] {
		t.Fatalf("S1's recheck %+v: want two impacts told alike", s1)
	}
	if want := [][]string{{"evidence E1", "node N1", "node S1"}, {"evidence E2", "node N2", "node S1"}}; !reflect.DeepEqual(s1.Paths, want) {
		t.Errorf("S1's paths %v, want %v", s1.Paths, want)
	}
}

// TestAnUpdateOfTheSameVersionKeepsACorrectionToBeVerified: a correction of
// a record, the source keeping its version, is not undone by the source
// being said, again, to be of that version.
func TestAnUpdateOfTheSameVersionKeepsACorrectionToBeVerified(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Historical: true})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1, its record corrected, with its source said again to be of its version %+v", e)
	}
}

// TestACorrectionOutlastsTheSourceMoving: evidence read from a version since
// corrected where it was read stays to be verified, the source moving to
// another version and back; evidence recorded then from there starts so.
func TestACorrectionOutlastsTheSourceMoving(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34"})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12"})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1, its record corrected, its source back at its version %+v", e)
	}
	if e := evidence(t, rt, "E2"); e.Validity != semantic.Valid {
		t.Errorf("E2, its record not corrected, its source back at its version %+v", e)
	}
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E9", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"})
	if e := evidence(t, rt, "E9"); e.Validity != semantic.Pending {
		t.Errorf("evidence recorded from a record corrected in its version %+v", e)
	}
}

// TestAReviewBeforeASecondCorrectionIsNotTaken: evidence verified against a
// version before a second correction touching it is not found valid by it.
func TestAReviewBeforeASecondCorrectionIsNotTaken(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	base := current(t, rt)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1", "psp_reference=3"}})
	_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "review-E1", Base: base,
		Ops: []semantic.Op{semantic.ReviewEvidence{Evidence: "E1", Validity: semantic.Valid}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("a review made before the second correction: %v", err)
	}
}

// TestLinkingEvidenceToBeVerifiedRechecks: what evidence to be verified again
// is linked to, after the change that touched it, is rechecked.
func TestLinkingEvidenceToBeVerifiedRechecks(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, agents, semantic.LinkEvidence{ID: "L9", Evidence: "E1", Node: "N3", Stance: semantic.Supports})
	n3 := rechecks(t, rt)["node:N3"]
	if n3 == nil || !reflect.DeepEqual(n3.Paths, [][]string{{"evidence E1", "node N3"}}) || !n3.Direct {
		t.Errorf("N3, linked to E1 to be verified again: %+v", n3)
	}
	apply(t, rt, agents, semantic.LinkEvidence{ID: "L8", Evidence: "E2", Node: "N3", Stance: semantic.Supports})
	if n3 := rechecks(t, rt)["node:N3"]; len(n3.Causes) != 1 {
		t.Errorf("N3, linked to E2 too, which holds: %+v", n3)
	}
}

// TestACorrectionAsksAgainForEvidenceOfAnOlderVersion: evidence of an older
// version, verified again since, is to be verified again when a correction of
// the version its source is of touches it.
func TestACorrectionAsksAgainForEvidenceOfAnOlderVersion(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true})
	apply(t, rt, agents, semantic.ReviewEvidence{Evidence: "E1", Validity: semantic.Valid})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1, of an older version, its record corrected since %+v", e)
	}
}

// TestWhatComesToDependOnARecheckedObjectIsRechecked: a synthesis drawn
// from, a relation of, a node merged into or an index organizing an object
// waiting to be verified again, after the change that affected it, waits too;
// one resting on an object that does not wait, does not.
func TestWhatComesToDependOnARecheckedObjectIsRechecked(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, agents,
		semantic.AddNode{ID: "S9", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "gyms are busy", DerivedFrom: []string{"N1", "N5"}},
		semantic.AddNode{ID: "S8", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "the merchant is busy", DerivedFrom: []string{"N2", "N5"}},
		semantic.Relate{ID: "R9", Type: "RT-defines", From: "N1", To: "N3"},
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.CreateIndex{ID: "X9", Domain: "D-pay", Scope: "codes"},
		semantic.SetIndexNodes{Index: "X9", Nodes: []string{"N1"}})
	apply(t, rt, agents, semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}})
	open := rechecks(t, rt)
	for id, want := range map[string][]string{
		"node:S9":     {"node N1", "node S9"},
		"relation:R9": {"node N1", "relation R9"},
		"node:N3":     {"node N1", "relation R9", "node N3"},
		"index:X9":    {"node N1", "index X9"},
		"node:N9":     {"node N1", "node N9"},
	} {
		if r := open[id]; r == nil || !slices.ContainsFunc(r.Paths, func(p []string) bool { return slices.Equal(p, want) }) {
			t.Errorf("%s: %+v, want along %v", id, r, want)
		}
	}
	if r := open["relation:R9"]; len(r.Causes) != 1 {
		t.Errorf("R9, depending on N1 only, as it waited before: %+v", r)
	}
	if r := open["node:S8"]; r != nil {
		t.Errorf("S8, drawn from N2 and N5, which do not wait: %+v", r)
	}
}

// TestAnUpdateIsTheSameWithOrWithoutItsName: a source said to be updated,
// and then said to be of the same version with no change named, was told the
// same change once.
func TestAnUpdateIsTheSameWithOrWithoutItsName(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Updated})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34"})
	if e := evidence(t, rt, "E1"); e.SourceChanges != 1 {
		t.Errorf("E1, told one update twice %+v", e)
	}
}

// TestAChangeOfTheOntologyAffectsWhatRestsOnIt: what a change of a relation
// type or a domain would affect is what rests on it.
func TestAChangeOfTheOntologyAffectsWhatRestsOnIt(t *testing.T) {
	rt := layered(t)
	for _, c := range []struct {
		from runtime.Ref
		want string
	}{
		{runtime.Ref{Kind: semantic.KindRelationType, ID: "RT-about"}, "relation R1"},
		{runtime.Ref{Kind: semantic.KindDomain, ID: "D-pay"}, "node N1"},
	} {
		im, err := rt.Impact(ctx, []runtime.Ref{c.from})
		must(t, err)
		var got []string
		for _, a := range im.Affected {
			got = append(got, string(a.Kind)+" "+a.ID)
		}
		if !slices.Contains(got, c.want) {
			t.Errorf("impact of %v: %v, want %s", c.from, got, c.want)
		}
	}
}

// TestAnUpdateBackToAVersionSeenIsNewForEvidenceNotTouchedSince: evidence
// verified at a version, its source since moved by a correction elsewhere,
// is to be verified again when its source is updated back to that version.
func TestAnUpdateBackToAVersionSeenIsNewForEvidenceNotTouchedSince(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true})
	apply(t, rt, agents, semantic.ReviewEvidence{Evidence: "E1", Validity: semantic.Valid})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ef56", Historical: true, Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Valid || e.SourceNow != "sha256:ef56" {
		t.Errorf("E1, not touched by the correction, its source moved %+v", e)
	}
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1, its source updated back to a version it was verified at %+v", e)
	}
}

// TestAChangeOfADomainReachesThroughItsMergedNodes: a node of a domain and
// a concept, merged into a node of another domain, carries a change of either
// to it.
func TestAChangeOfADomainReachesThroughItsMergedNodes(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.CreateDomain{ID: "D-risk", Name: "risk"},
		semantic.AddNode{ID: "N7", Domain: "D-risk", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.ClassifyNode{Node: "N8", Concept: "C-merchant"},
		semantic.MergeNodes{Into: "N7", Nodes: []string{"N8"}})
	for _, from := range []runtime.Ref{{Kind: semantic.KindDomain, ID: "D-pay"}, {Kind: semantic.KindConcept, ID: "C-merchant"}} {
		im, err := rt.Impact(ctx, []runtime.Ref{from})
		must(t, err)
		var got []string
		for _, a := range im.Affected {
			got = append(got, string(a.Kind)+" "+a.ID)
		}
		if !slices.Contains(got, "node N8") || !slices.Contains(got, "node N7") {
			t.Errorf("impact of %v: %v", from, got)
		}
	}
}

// TestANewUpdateAsksAgainForEvidenceAChangeMovedPast: evidence not touched by
// a correction that moved its source is to be verified again when the source
// is newly said to be updated to that version, since an update may have
// changed anything in it.
func TestANewUpdateAsksAgainForEvidenceAChangeMovedPast(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true, Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Valid {
		t.Fatalf("E1, not touched by the correction %+v", e)
	}
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Historical: true})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending {
		t.Errorf("E1, its source newly said to be updated %+v", e)
	}
	if open := rechecks(t, rt); open["node:N1"] == nil {
		t.Error("N1 not rechecked for the update")
	}
}

// TestOnlyWhatIsInEffectIsRechecked: a change reaching a node merged into an
// invalidated one rechecks neither: the merged node is in effect only through
// the canonical, which is no longer.
func TestOnlyWhatIsInEffectIsRechecked(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N7", Domain: "D-pay", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "the code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.LinkEvidence{ID: "L8", Evidence: "E1", Node: "N8", Stance: semantic.Supports},
		semantic.MergeNodes{Into: "N7", Nodes: []string{"N8"}})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N7", Reason: "not a fact"})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	open := rechecks(t, rt)
	if open["node:N1"] == nil {
		t.Fatal("N1 not rechecked")
	}
	for _, id := range []string{"node:N7", "node:N8"} {
		if r := open[id]; r != nil {
			t.Errorf("%s rechecked: %+v", id, r)
		}
	}
}

// TestARecheckRetiresWithItsObject: an object waiting to be verified again
// that is merged into another, or invalidated, is no longer waited for; its
// recheck stays, retired.
func TestARecheckRetiresWithItsObject(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, agents,
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindRelation, ID: "R1", Reason: "not about it"})
	open := rechecks(t, rt)
	for _, id := range []string{"node:N1", "relation:R1"} {
		if r := open[id]; r != nil {
			t.Errorf("%s still waits: %+v", id, r)
		}
	}
	if open["node:N9"] == nil {
		t.Error("N9, N1 merged into it, does not wait")
	}
	read(t, rt, func(r runtime.Reader) error {
		n1, err := r.Recheck("node:N1")
		if err == nil && n1.State != semantic.Retired {
			t.Errorf("N1's recheck %+v", n1)
		}
		return err
	})
}

// TestAnObjectInvalidatedIsResolvedInvalid: invalidating an object waiting to
// be verified again, then resolving its recheck as invalid, in one request,
// records why it is retired; a merged node, verified as its canonical, and an
// invalidated object said to still hold, are refused.
func TestAnObjectInvalidatedIsResolvedInvalid(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	apply(t, rt, person,
		semantic.Invalidate{Kind: semantic.KindRelation, ID: "R1", Reason: "the code is not about it"},
		semantic.ResolveRecheck{Kind: semantic.KindRelation, Object: "R1", Outcome: semantic.Invalid})
	read(t, rt, func(r runtime.Reader) error {
		r1, err := r.Recheck("relation:R1")
		if err == nil && (r1.State != semantic.Resolved || r1.Outcome != semantic.Invalid) {
			t.Errorf("R1's recheck %+v", r1)
		}
		return err
	})
	apply(t, rt, agents,
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}})
	if err := try(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.Invalid}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("a merged node resolved: %v", err)
	}
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindIndex, ID: "X1", Reason: "not needed"})
	if err := try(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindIndex, Object: "X1", Outcome: semantic.StillHolds}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("an invalidated index said to still hold: %v", err)
	}
}

// TestInvalidIsForWhatNoLongerHolds: a recheck is resolved as invalid once
// its object no longer holds, refuted or invalidated, and only so.
func TestInvalidIsForWhatNoLongerHolds(t *testing.T) {
	rt := layered(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	if err := try(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.Invalid}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N1, holding, resolved as invalid: %v", err)
	}
	apply(t, rt, agents, semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	if err := try(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N1, refuted, said to still hold: %v", err)
	}
	apply(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.Invalid})
}

// TestARecheckReopenedAsItWasIsChanged: a recheck resolved and opened again
// as it was, in one request, is a change: a resolution made before it is not
// taken.
func TestARecheckReopenedAsItWasIsChanged(t *testing.T) {
	rt := layered(t)
	correction := semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}}
	apply(t, rt, person, correction)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34", Change: semantic.Corrected, Locations: []string{"psp_reference=2"}})
	base := current(t, rt)
	apply(t, rt, person, semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds}, correction)
	_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "stale", Base: base,
		Ops: []semantic.Op{semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("a resolution made before N1 was opened again: %v", err)
	}
}

// TestAChangeGoesThroughAMergedNodeWhoseCanonicalIsGone: what rests on a node
// merged into one since invalidated is rechecked still.
func TestAChangeGoesThroughAMergedNodeWhoseCanonicalIsGone(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{}})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N9", Reason: "not a fact"})
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:ab12", Change: semantic.Corrected, Locations: []string{"psp_reference=1"}})
	if open := rechecks(t, rt); open["relation:R1"] == nil || open["node:S1"] == nil {
		t.Errorf("rechecks %v: want R1 and S1, resting on N1", sortedKeys(open))
	}
}

// TestAMergeMadeInErrorIsUndone: a node merged by mistake is taken back out
// of its canonical node, as it was, its sources, evidence and relations kept;
// the canonical node, and the node, are rechecked.
func TestAMergeMadeInErrorIsUndone(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "the merchant code is 7997", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}})
	apply(t, rt, person, semantic.UnmergeNode{Node: "N1"})
	read(t, rt, func(r runtime.Reader) error {
		n1, err := r.Node("N1")
		if err != nil {
			return err
		}
		if n1.State != semantic.Unclassified || n1.MergedInto != "" || len(n1.Sources) != 1 {
			t.Errorf("N1 taken back %+v", n1)
		}
		links, err := r.LinksOf(semantic.KindNode, "N1")
		if err == nil && (len(links) != 1 || !links[0].Live()) {
			t.Errorf("N1's evidence %+v", links)
		}
		return err
	})
	open := rechecks(t, rt)
	for _, id := range []string{"node:N9", "node:N1", "relation:R1"} {
		if open[id] == nil {
			t.Errorf("rechecks %v: want %s", sortedKeys(open), id)
		}
	}
	if err := try(t, rt, person, semantic.UnmergeNode{Node: "N1"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("a node not merged taken back: %v", err)
	}
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})
	apply(t, rt, agents, semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}})
	apply(t, rt, person, semantic.UnmergeNode{Node: "N1"})
	read(t, rt, func(r runtime.Reader) error {
		n1, err := r.Node("N1")
		if err == nil && (n1.State != semantic.Classified || n1.Concept != "C-merchant") {
			t.Errorf("N1, classified when merged, taken back %+v", n1)
		}
		return err
	})
}

// TestAMergeUndoneRechecksWhatRestsOnTheCanonicalNode: taking a node back
// out of the node it was merged into takes away what that one rested on:
// what rests on it, and on the node it is merged into in turn, is rechecked.
// A node whose concept was deprecated or invalidated while it was merged is
// not taken back under it.
func TestAMergeUndoneRechecksWhatRestsOnTheCanonicalNode(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna, one merchant", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}},
		semantic.AddNode{ID: "S9", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "the merchant is busy", DerivedFrom: []string{"N9", "N2"}},
		semantic.AddNode{ID: "N10", Domain: "D-pay", Kind: semantic.Entity, Statement: "the merchant", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.AddNode{ID: "S10", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "the merchant is a gym", DerivedFrom: []string{"N10", "N2"}},
		semantic.MergeNodes{Into: "N10", Nodes: []string{"N9"}})
	apply(t, rt, person, semantic.UnmergeNode{Node: "N1"})
	open := rechecks(t, rt)
	for _, id := range []string{"node:N10", "node:S10"} {
		if open[id] == nil {
			t.Errorf("rechecks %v: want %s, resting on what N1 was taken out of", sortedKeys(open), id)
		}
	}
	if n1 := open["node:N1"]; n1 == nil || !n1.Direct {
		t.Errorf("N1's recheck %+v: want it affected directly", n1)
	}
	if r1 := open["relation:R1"]; r1 == nil || !r1.Direct || !slices.Equal(r1.Paths[0], []string{"node N1", "relation R1"}) {
		t.Errorf("R1's recheck %+v: want it affected directly, through N1 alone", r1)
	}

	apply(t, rt, agents, semantic.DefineConcept{ID: "C-gym", Domain: "D-pay", Name: "gym", Definition: "a gym"},
		semantic.ClassifyNode{Node: "N1", Concept: "C-gym"}, semantic.MergeNodes{Into: "N10", Nodes: []string{"N1"}})
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-gym", Reason: "too narrow"})
	if err := try(t, rt, person, semantic.UnmergeNode{Node: "N1"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N1 taken back under C-gym, deprecated: %v", err)
	}
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindConcept, ID: "C-gym", Reason: "no such concept"})
	if err := try(t, rt, person, semantic.UnmergeNode{Node: "N1"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N1 taken back under C-gym, invalidated: %v", err)
	}
}

// TestAMergeUndoneOnAConceptRevisedSinceIsAConflict: a node taken back is
// classified again under its concept; one revised after the version the
// request was made on is a conflict, as a classification under it would be.
func TestAMergeUndoneOnAConceptRevisedSinceIsAConflict(t *testing.T) {
	rt := layered(t)
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna, one merchant", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.MergeNodes{Into: "N9", Nodes: []string{"N1"}})
	// Nothing rests on N9 that a revision of C-merchant would recheck.
	apply(t, rt, agents, semantic.SetIndexNodes{Index: "X1", Nodes: []string{}}, semantic.Invalidate{Kind: semantic.KindRelation, ID: "R1", Reason: "x"},
		semantic.Invalidate{Kind: semantic.KindNode, ID: "S1", Reason: "x"})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N9", Reason: "not one merchant"})
	base := current(t, rt)
	apply(t, rt, person, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid by card"})
	_, err := rt.Submit(ctx, person, runtime.ChangeRequest{Key: "unmerge-stale", Base: base, Ops: []semantic.Op{semantic.UnmergeNode{Node: "N1"}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("N1 taken back under C-merchant, revised since the base: %v", err)
	}
}
