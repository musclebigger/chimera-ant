package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
)

// Evidence and its links (#5), through Submit, on a real database.

// manual is the manual of the task package, a document, which work W3 rests
// on: a document's field is told by where it is.
func manual() production.Field {
	return production.Field{Source: "manual.md", Type: semantic.Document, Name: "fraud definition", Locator: "§7, paragraph 2", Version: "sha256:77"}
}

// withManual is the fixture with worker-1's work W3, on the manual: the
// definition of fraud.
func withManual(t *testing.T) *runtime.Runtime {
	t.Helper()
	rt := fixture(t)
	must(t, rt.WriteWork(ctx, worker1, "W3", "T3", []production.Candidate{
		{ID: "c1", Kind: semantic.Fact, Statement: "fraud is the share of fraudulent amount", Fields: []production.Field{manual()}},
	}, accepted("worker-1", "T3")))
	organized(t, rt)
	return rt
}

func links(t *testing.T, rt *runtime.Runtime, f func(runtime.Reader) ([]*semantic.EvidenceLink, error)) []string {
	t.Helper()
	var got []*semantic.EvidenceLink
	read(t, rt, func(r runtime.Reader) (err error) {
		got, err = f(r)
		return err
	})
	var out []string
	for _, l := range got {
		target := l.Node + l.Relation
		out = append(out, l.ID+" "+string(l.Stance)+" "+target)
	}
	return out
}

func evidence(t *testing.T, rt *runtime.Runtime, id string) *semantic.Evidence {
	t.Helper()
	var e *semantic.Evidence
	read(t, rt, func(r runtime.Reader) (err error) {
		e, err = r.Evidence(id)
		return err
	})
	return e
}

func TestOneEvidenceSupportsOneNodeAndContradictsAnother(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Claim, Statement: "fraud is counted by payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N5", Domain: "D-pay", Kind: semantic.Fact, Statement: "fraud is a share of amount", Sources: []semantic.Source{{Work: "W3", Candidate: "c1"}}},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W3", Candidate: "c1"}, Field: semantic.Field{Source: "manual.md", Name: "fraud definition"},
			Quote: "the fraudulent amount over the total amount"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N5", Stance: semantic.Supports, Degree: semantic.Strong},
		semantic.LinkEvidence{ID: "L2", Evidence: "E1", Node: "N4", Stance: semantic.Contradicts})
	// One piece of evidence, from the manual, at the place the work records.
	e := evidence(t, rt, "E1")
	if e.Type != semantic.Document || e.Location != "§7, paragraph 2" || e.SourceVersion != "sha256:77" || e.Validity != semantic.Valid {
		t.Errorf("E1 %+v", e)
	}
	if got := links(t, rt, func(r runtime.Reader) ([]*semantic.EvidenceLink, error) { return r.LinksFrom("E1") }); !slices.Equal(got, []string{"L1 supports N5", "L2 contradicts N4"}) {
		t.Errorf("what E1 is evidence of: %v", got)
	}
	if got := links(t, rt, func(r runtime.Reader) ([]*semantic.EvidenceLink, error) { return r.LinksOf(semantic.KindNode, "N4") }); !slices.Equal(got, []string{"L2 contradicts N4"}) {
		t.Errorf("the evidence of N4: %v", got)
	}
	// The same evidence is linked to an object once, whatever its stance.
	if err := try(t, rt, agents, semantic.LinkEvidence{ID: "L3", Evidence: "E1", Node: "N4", Stance: semantic.Supports}); !errors.Is(err, semantic.ErrExists) {
		t.Errorf("E1 linked to N4 twice: %v", err)
	}
	// Once the link ends, it may be made again.
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindEvidenceLink, ID: "L2", Reason: "read the manual again"})
	apply(t, rt, agents, semantic.LinkEvidence{ID: "L3", Evidence: "E1", Node: "N4", Stance: semantic.Supports, Degree: semantic.Weak})
}

func TestEvidenceIsToldByTheTypeOfItsSource(t *testing.T) {
	rt := fixture(t)
	// A document's field without a place is refused; a database's is not.
	noPlace := manual()
	noPlace.Locator = ""
	if err := rt.WriteWork(ctx, worker1, "W9", "T9", []production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "x", Fields: []production.Field{noPlace}}},
		accepted("worker-1", "T9")); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a document's field without a place: %v", err)
	}
	noType := field("amount")
	noType.Type = ""
	if err := rt.WriteWork(ctx, worker1, "W9", "T9", []production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "x", Fields: []production.Field{noType}}},
		accepted("worker-1", "T9")); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a field of no type of source: %v", err)
	}
	api := production.Field{Source: "rates", Type: semantic.API, Name: "eur.rate", Locator: "GET /rates?day=2023-12-01", Version: "2023-12-01"}
	must(t, rt.WriteWork(ctx, worker1, "W9", "T9", []production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "the rate", Fields: []production.Field{api}}},
		accepted("worker-1", "T9")))
	organized(t, rt)
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W9", Candidate: "c1"}, Field: semantic.Field{Source: "rates", Name: "eur.rate"}, Hash: "sha256:01"})
	if e := evidence(t, rt, "E1"); e.Type != semantic.API || e.Location != api.Locator {
		t.Errorf("evidence from an API %+v", e)
	}
}

func TestEvidenceDoesNotMakeAClaimHold(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Claim, Statement: "fraud is counted by payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "55139"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N4", Stance: semantic.Supports, Degree: semantic.Strong})
	node := func() *semantic.Node {
		var n *semantic.Node
		read(t, rt, func(r runtime.Reader) (err error) {
			n, err = r.Node("N4")
			return err
		})
		return n
	}
	if n := node(); n.Kind != semantic.Claim || n.Verified() != semantic.Unverified {
		t.Errorf("a claim with evidence: %+v", n)
	}
	// The Semantic Agents verify it, and a person corrects them.
	apply(t, rt, agents, semantic.VerifyNode{Node: "N4", Verification: semantic.Refuted})
	apply(t, rt, person, semantic.VerifyNode{Node: "N4", Verification: semantic.Unverified})
	if n := node(); n.Kind != semantic.Claim || n.Verified() != semantic.Unverified {
		t.Errorf("the claim corrected: %+v", n)
	}
	rc, err := submit(t, rt, agents, semantic.VerifyNode{Node: "N4", Verification: semantic.Unverified})
	if err != nil || rc.Request.Status != runtime.NoOp {
		t.Errorf("verified as it is: %+v, %v", rc.Request, err)
	}
	// Verified and back to unverified in one request is as it was.
	rc, err = submit(t, rt, agents, semantic.VerifyNode{Node: "N4", Verification: semantic.Verified},
		semantic.VerifyNode{Node: "N4", Verification: semantic.Unverified})
	if err != nil || rc.Request.Status != runtime.NoOp {
		t.Errorf("verified and back: %+v, %v", rc.Request, err)
	}

}

func TestAnUpdatedSourceLeavesItsEvidenceToBeVerifiedAgain(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, agents,
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"},
		semantic.RecordEvidence{ID: "E2", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "55139"},
		semantic.RecordEvidence{ID: "E3", Source: semantic.Source{Work: "W3", Candidate: "c1"}, Field: semantic.Field{Source: "manual.md", Name: "fraud definition"}, Quote: "amount"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N1", Stance: semantic.Supports},
		semantic.VerifyNode{Node: "N1", Verification: semantic.Verified})
	// The payments are updated; the versions before can no longer be read.
	rc, err := submit(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34"})
	must(t, err)
	if got := summary(rc.Changes); !slices.Equal(got, []string{"data_source payments created", "evidence E1 modified", "evidence E2 modified", "recheck node:N1 created"}) {
		t.Errorf("the update changed %v", got)
	}
	for _, id := range []string{"E1", "E2"} {
		e := evidence(t, rt, id)
		if e.Validity != semantic.Pending || e.Access != semantic.Unavailable || e.SourceNow != "sha256:cd34" || e.SourceVersion != "sha256:ab12" || e.Verifiable() {
			t.Errorf("%s after the update %+v", id, e)
		}
	}
	if e := evidence(t, rt, "E3"); e.Validity != semantic.Valid || e.SourceNow != "" {
		t.Errorf("evidence from another source %+v", e)
	}
	// What the evidence is of is not judged wrong for it.
	read(t, rt, func(r runtime.Reader) error {
		n, err := r.Node("N1")
		if err == nil && n.Verified() != semantic.Verified {
			t.Errorf("N1 after its source was updated: %+v", n)
		}
		return err
	})
	// The version it was read from is gone: it cannot be verified again,
	// and says so; it may still be found no longer to hold.
	err = try(t, rt, agents, semantic.ReviewEvidence{Evidence: "E1", Validity: semantic.Valid})
	if !errors.Is(err, semantic.ErrState) || !strings.Contains(err.Error(), "cannot be verified again") {
		t.Errorf("E1 verified again without its version: %v", err)
	}
	apply(t, rt, agents, semantic.ReviewEvidence{Evidence: "E2", Validity: semantic.Inapplicable})
	// The manual is updated, and its version before can still be read: its
	// evidence is verified again, and holds.
	apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:78", Historical: true})
	if e := evidence(t, rt, "E3"); e.Validity != semantic.Pending || !e.Verifiable() {
		t.Errorf("E3 after the manual was updated %+v", e)
	}
	apply(t, rt, agents, semantic.ReviewEvidence{Evidence: "E3", Validity: semantic.Valid})
	if e := evidence(t, rt, "E3"); e.Validity != semantic.Valid || e.SourceVersion != "sha256:77" {
		t.Errorf("E3 verified again %+v: want valid, still of the version it was read from", e)
	}
	// Evidence that holds is not reviewed, and the same update again changes
	// nothing.
	if err := try(t, rt, agents, semantic.ReviewEvidence{Evidence: "E3", Validity: semantic.Inapplicable}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("valid evidence reviewed: %v", err)
	}
	if rc, err := submit(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34"}); err != nil || rc.Request.Status != runtime.NoOp {
		t.Errorf("the same update again: %+v, %v", rc.Request, err)
	}
}

func TestARelationTracesToItsEvidenceAndItsEnds(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, agents,
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N1"},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "Crossfit_Hanna"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Relation: "R1", Stance: semantic.Supports})
	tr, err := rt.TraceRelation(ctx, "R1")
	must(t, err)
	if len(tr.Evidence) != 1 || tr.Evidence[0].Link.ID != "L1" || tr.Evidence[0].Field.Locator != "psp_reference=1" || tr.Evidence[0].Field.Version != "sha256:ab12" {
		t.Errorf("R1's evidence %+v", tr.Evidence)
	}
	if tr.From.Node.ID != "N2" || len(tr.From.Sources) != 1 || tr.To.Sources[0].Candidate.ID != "c1" {
		t.Errorf("R1's ends %+v, %+v", tr.From, tr.To)
	}
	// As it was before the relation was made.
	before, err := rt.TraceRelationAt(ctx, current(t, rt)-1, "R1")
	if !runtime.IsNotFound(err) {
		t.Errorf("R1 before it was made: %+v, %v", before, err)
	}
}

// TestEvidenceRecordedAfterItsSourceWasUpdatedIsToBeVerified: evidence read
// from a version its source was said, before, to have left is to be verified
// again from the start.
func TestEvidenceRecordedAfterItsSourceWasUpdatedIsToBeVerified(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, person, semantic.UpdateSource{Source: "payments", Version: "sha256:cd34"})
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"})
	if e := evidence(t, rt, "E1"); e.Validity != semantic.Pending || e.Access != semantic.Unavailable || e.SourceNow != "sha256:cd34" {
		t.Errorf("evidence recorded after its source was updated %+v", e)
	}
	// Evidence of the version the source is now is valid.
	apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:77"})
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E3", Source: semantic.Source{Work: "W3", Candidate: "c1"}, Field: semantic.Field{Source: "manual.md", Name: "fraud definition"}, Quote: "amount"})
	if e := evidence(t, rt, "E3"); e.Validity != semantic.Valid || e.SourceNow != "" {
		t.Errorf("evidence of the source's version %+v", e)
	}
}

// TestASourceUpdateIsAgainstWhatTheSourceWasLast: evidence follows its
// source from the version it was last said to be, not only from the version
// it was read from.
func TestASourceUpdateIsAgainstWhatTheSourceWasLast(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E3", Source: semantic.Source{Work: "W3", Candidate: "c1"}, Field: semantic.Field{Source: "manual.md", Name: "fraud definition"}, Quote: "amount"})
	apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:78", Historical: true})
	apply(t, rt, agents, semantic.ReviewEvidence{Evidence: "E3", Validity: semantic.Valid})
	// The same update again is no change: what was verified stays so.
	if rc, err := submit(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:78", Historical: true}); err != nil || rc.Request.Status != runtime.NoOp {
		t.Errorf("the same update again: %+v, %v", rc.Request, err)
	}
	if e := evidence(t, rt, "E3"); e.Validity != semantic.Valid {
		t.Errorf("E3 after the same update again %+v", e)
	}
	// A new version leaves it to be verified again; the version it was read
	// from coming back makes it hold again.
	apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:79"})
	if e := evidence(t, rt, "E3"); e.Validity != semantic.Pending || e.Access != semantic.Unavailable {
		t.Errorf("E3 after another version %+v", e)
	}
	apply(t, rt, person, semantic.UpdateSource{Source: "manual.md", Version: "sha256:77"})
	if e := evidence(t, rt, "E3"); e.Validity != semantic.Valid || e.Access != semantic.Available || e.SourceNow != "" {
		t.Errorf("E3 once its source is back at the version it was read from %+v", e)
	}
}

// TestGroundingChecksEachNodeOnce: a synthesis drawn from the two before it,
// many deep, is grounded without going through its nodes again and again.
func TestGroundingChecksEachNodeOnce(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	prev, last := "N1", "N2"
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("S%d", i)
		apply(t, rt, agents, semantic.AddNode{ID: id, Domain: "D-pay", Kind: semantic.Synthesis, Statement: "x", DerivedFrom: []string{prev, last}})
		prev, last = last, id
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := rt.Submit(c, agents, runtime.ChangeRequest{Key: "deep", Base: current(t, rt),
		Ops: []semantic.Op{semantic.Relate{ID: "R1", Type: "RT-about", From: last, To: "N1"}}}); err != nil {
		t.Fatalf("a relation to a deep synthesis: %v", err)
	}
	// Tracing it goes through each node once too, now and at a version.
	tr, err := rt.TraceRelation(c, "R1")
	if err != nil || tr.From.Node.ID != last || len(tr.From.DerivedFrom) != 2 {
		t.Errorf("R1 traced: %v", err)
	}
	if _, err := rt.TraceRelationAt(c, runtime.Latest, "R1"); err != nil {
		t.Errorf("R1 traced at the latest version: %v", err)
	}
}

// counting is a store that counts the nodes its transactions read.
type counting struct {
	runtime.Store
	nodes int
}

func (s *counting) Update(ctx context.Context, f func(runtime.Tx) error) error {
	return s.Store.Update(ctx, func(tx runtime.Tx) error { return f(&countingTx{Tx: tx, s: s}) })
}

type countingTx struct {
	runtime.Tx
	s *counting
}

func (t *countingTx) Node(id string) (*semantic.Node, error) {
	t.s.nodes++
	return t.Tx.Node(id)
}

// TestASynthesisChecksItsSharedNodesOnce: a synthesis drawn from every node
// of a chain grounds each node of the chain once.
func TestASynthesisChecksItsSharedNodesOnce(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := &counting{Store: db}
	rt := runtime.New(s)
	t.Cleanup(func() { rt.Close() })
	must(t, rt.WriteWork(ctx, worker1, "W1", "T1", []production.Candidate{
		{ID: "c1", Kind: semantic.Entity, Statement: "x", Fields: []production.Field{field("merchant")}},
		{ID: "c2", Kind: semantic.Fact, Statement: "y", Fields: []production.Field{field("merchant")}},
	}, accepted("worker-1", "T1")))
	apply(t, rt, agents, semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "y", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}})
	chain := []string{"N1", "N2"}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("S%d", i)
		apply(t, rt, agents, semantic.AddNode{ID: id, Domain: "D-pay", Kind: semantic.Synthesis, Statement: "x", DerivedFrom: chain[len(chain)-2:]})
		chain = append(chain, id)
	}
	s.nodes = 0
	apply(t, rt, agents, semantic.AddNode{ID: "S-all", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "x", DerivedFrom: chain})
	// Each node of the chain read once to draw from it and once to ground it.
	if s.nodes > 2*len(chain)+2 {
		t.Errorf("%d nodes read for a synthesis of %d", s.nodes, len(chain))
	}
}

// TestEvidenceInUseIsNotInvalidated: evidence, a node or a relation that live
// links refer to is not invalidated until the links are.
func TestEvidenceInUseIsNotInvalidated(t *testing.T) {
	rt := withManual(t)
	apply(t, rt, agents,
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N1"},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "x"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N2", Stance: semantic.Supports},
		semantic.LinkEvidence{ID: "L2", Evidence: "E1", Relation: "R1", Stance: semantic.Contradicts})
	inv := func(kind semantic.ObjectKind, id string) semantic.Op {
		return semantic.Invalidate{Kind: kind, ID: id, Reason: "wrong"}
	}
	for _, c := range []struct {
		op   semantic.Op
		left string
	}{
		{inv(semantic.KindEvidence, "E1"), "evidence_link L1"},
		{inv(semantic.KindRelation, "R1"), "evidence_link L2"},
	} {
		if err := try(t, rt, person, c.op); !errors.Is(err, semantic.ErrState) || !strings.Contains(err.Error(), c.left) {
			t.Errorf("%+v: %v, want refused for %s", c.op, err, c.left)
		}
	}
	apply(t, rt, person, inv(semantic.KindEvidenceLink, "L1"), inv(semantic.KindEvidenceLink, "L2"),
		inv(semantic.KindEvidence, "E1"), inv(semantic.KindRelation, "R1"))
}
