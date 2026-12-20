package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
)

// The Semantic Change Log, through Submit, on a real database.

func requests(t *testing.T, rt *runtime.Runtime, f runtime.RequestFilter) []*runtime.Request {
	t.Helper()
	var all []*runtime.Request
	read(t, rt, func(r runtime.Reader) (err error) {
		all, err = r.Requests(f)
		return err
	})
	return all
}

func changes(t *testing.T, rt *runtime.Runtime, f runtime.ChangeFilter) []runtime.Change {
	t.Helper()
	var all []runtime.Change
	read(t, rt, func(r runtime.Reader) (err error) {
		all, err = r.Changes(f)
		return err
	})
	return all
}

// summary is what changed, as kind, object and type of change.
func summary(changes []runtime.Change) []string {
	var s []string
	for _, c := range changes {
		s = append(s, string(c.Kind)+" "+c.Object+" "+string(c.Type))
	}
	return s
}

func state(t *testing.T, raw json.RawMessage) semantic.State {
	t.Helper()
	var o struct{ State semantic.State }
	must(t, json.Unmarshal(raw, &o))
	return o.State
}

func TestACommittedRequestIsAVersionWithWhatActuallyChanged(t *testing.T) {
	rt := fixture(t)
	if v := current(t, rt); v != runtime.InitialVersion {
		t.Fatalf("version %d before any commit", v)
	}
	rc, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "run-1", Key: "classify-1", Base: runtime.InitialVersion,
		Reason: "Crossfit_Hanna is a merchant", Evidence: []string{"merchants.merchant = Crossfit_Hanna"},
		Ops: []semantic.Op{
			semantic.CreateDomain{ID: "D-pay", Name: "payments"},
			semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
			semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
			semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		}})
	must(t, err)
	req := rc.Request
	if req.Status != runtime.Committed || req.Version != 1 || req.Kind != runtime.Organization || req.Caller != agents || req.Run != "run-1" ||
		req.Reason == "" || len(req.Evidence) != 1 || len(req.Ops) != 4 || req.Ops[3].Verb != "classify node" {
		t.Errorf("request %+v", req)
	}
	// A node created and classified in one commit is one change: created,
	// as the commit left it.
	if got := summary(rc.Changes); !slices.Equal(got, []string{"domain D-pay created", "concept C-merchant created", "node N1 created"}) {
		t.Errorf("changes %v", got)
	}
	for _, c := range rc.Changes {
		if c.ID == 0 || c.Version != 1 || c.Request != req.ID || c.Before != nil {
			t.Errorf("change %+v", c)
		}
	}
	if state(t, rc.Changes[2].After) != semantic.Classified {
		t.Errorf("N1 after the commit: %s", rc.Changes[2].After)
	}
	if v := current(t, rt); v != 1 {
		t.Errorf("version %d after the commit", v)
	}

	// Each change is the object before and after, as Knowledge Runtime
	// keeps it, whatever the request says of it.
	must(t, try(t, rt, agents,
		semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N3"}}))
	rc, err = submit(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	must(t, err)
	if got := summary(rc.Changes); !slices.Equal(got, []string{"node N3 merged", "index X1 modified"}) {
		t.Errorf("the merge changed %v", got)
	}
	x := rc.Changes[1]
	var before, after semantic.Index
	must(t, json.Unmarshal(x.Before, &before))
	must(t, json.Unmarshal(x.After, &after))
	if !slices.Equal(before.Nodes, []string{"N1", "N3"}) || !slices.Equal(after.Nodes, []string{"N1"}) {
		t.Errorf("X1 before %v, after %v", before.Nodes, after.Nodes)
	}
	rc, err = submit(t, rt, person, semantic.Invalidate{Kind: semantic.KindIndex, ID: "X1", Reason: "not needed"})
	must(t, err)
	if got := summary(rc.Changes); !slices.Equal(got, []string{"index X1 invalidated"}) || rc.Request.Version != 4 {
		t.Errorf("the invalidation changed %v, version %d", got, rc.Request.Version)
	}
}

func TestARequestThatChangesNothingMakesNoVersion(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents,
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}})
	v := current(t, rt)
	// Classifying a node under the concept it is classified under, and
	// setting the nodes an index organizes, change nothing.
	rc, err := submit(t, rt, agents,
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}})
	must(t, err)
	if rc.Request.Status != runtime.NoOp || rc.Request.Version != v || len(rc.Changes) != 0 {
		t.Errorf("receipt %+v, %d changes", rc.Request, len(rc.Changes))
	}
	if after := current(t, rt); after != v {
		t.Errorf("version %d after a request that changed nothing, want %d", after, v)
	}
	if got := requests(t, rt, runtime.RequestFilter{Status: runtime.NoOp}); len(got) != 1 || got[0].ID != rc.Request.ID {
		t.Errorf("no-op requests %+v: want it recorded", got)
	}
	if got := changes(t, rt, runtime.ChangeFilter{Request: rc.Request.ID}); len(got) != 0 {
		t.Errorf("changes of a no-op request: %v", summary(got))
	}
}

func TestARejectedRequestIsRecordedWithWhyAndChangesNothing(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	v := current(t, rt)
	rc, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "run-1", Key: "relate-1", Base: v, Ops: []semantic.Op{
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N9"},
	}})
	if !errors.Is(err, semantic.ErrNotFound) {
		t.Fatalf("err = %v, want the missing node", err)
	}
	if rc.Request == nil || rc.Request.Status != runtime.Rejected || rc.Request.Version != v || rc.Request.Result != err.Error() || len(rc.Changes) != 0 {
		t.Fatalf("receipt %+v", rc)
	}
	if got := requests(t, rt, runtime.RequestFilter{Run: "run-1"}); len(got) != 1 || got[0].Status != runtime.Rejected || got[0].Result == "" {
		t.Errorf("the run's requests %+v: want the rejection kept with why", got)
	}
	if current(t, rt) != v || len(changes(t, rt, runtime.ChangeFilter{Since: v})) != 0 {
		t.Errorf("a rejected request made a version or a change")
	}
	read(t, rt, func(r runtime.Reader) error {
		n, err := r.Node("N1")
		if err == nil && n.State != semantic.Unclassified {
			t.Errorf("the first op of a rejected request took effect: %+v", n)
		}
		return err
	})
	// Who may not perform an operation is rejected, and recorded, too.
	if _, err := submit(t, rt, worker1, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}); !errors.Is(err, semantic.ErrForbidden) {
		t.Errorf("a Worker classified: %v", err)
	}
	if got := requests(t, rt, runtime.RequestFilter{Status: runtime.Rejected}); len(got) != 2 || got[1].Caller != worker1 {
		t.Errorf("rejected requests %+v", got)
	}
}

func TestAResubmittedRequestGivesWhatCameOfItTheFirstTime(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	req := runtime.ChangeRequest{Key: "classify-N1", Base: current(t, rt), Ops: []semantic.Op{semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}}}
	first, err := rt.Submit(ctx, agents, req)
	must(t, err)
	// Interrupted before it heard back, the submitter submits it again, on
	// the version it reads now.
	req.Base = current(t, rt)
	again, err := rt.Submit(ctx, agents, req)
	must(t, err)
	if !again.Replayed || again.Request.ID != first.Request.ID || again.Request.Version != first.Request.Version ||
		!slices.Equal(summary(again.Changes), summary(first.Changes)) || again.Changes[0].ID != first.Changes[0].ID {
		t.Errorf("again %+v, first %+v", again, first)
	}
	if v := current(t, rt); v != first.Request.Version {
		t.Errorf("version %d after resubmitting, want %d", v, first.Request.Version)
	}
	if got := requests(t, rt, runtime.RequestFilter{}); len(got) != 2 {
		t.Errorf("%d requests recorded, want organized's and this one", len(got))
	}
	// Another request under the key is refused, and not recorded.
	other := req
	other.Ops = []semantic.Op{semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}}
	if _, err := rt.Submit(ctx, agents, other); !errors.Is(err, runtime.ErrKeyReused) {
		t.Errorf("another request under the key: %v", err)
	}
	// A rejected request resubmitted is the rejection, still.
	bad := runtime.ChangeRequest{Key: "relate-nothing", Base: current(t, rt), Ops: []semantic.Op{semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N9"}}}
	rejected, err := rt.Submit(ctx, agents, bad)
	if err == nil {
		t.Fatal("a relation to nothing")
	}
	replayed, err := rt.Submit(ctx, agents, bad)
	if err == nil || !replayed.Replayed || replayed.Request.ID != rejected.Request.ID || replayed.Request.Status != runtime.Rejected {
		t.Errorf("the rejection resubmitted: %+v, %v", replayed, err)
	}
	if got := requests(t, rt, runtime.RequestFilter{}); len(got) != 3 {
		t.Errorf("%d requests recorded, want 3", len(got))
	}
	// Without a key, or operations, there is no request to record.
	for _, r := range []runtime.ChangeRequest{{Ops: req.Ops}, {Key: "empty"}} {
		if _, err := rt.Submit(ctx, agents, r); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%+v: %v", r, err)
		}
	}
}

func TestARequestOnAnObjectChangedAfterItsBaseIsAConflict(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	base := current(t, rt)
	// Two members read the same version; one classifies N1 first.
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-gym", Domain: "D-pay", Name: "gym", Definition: "a fitness club"},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})
	stale := runtime.ChangeRequest{Key: "classify-N1-gym", Base: base, Ops: []semantic.Op{semantic.ClassifyNode{Node: "N1", Concept: "C-gym"}}}
	rc, err := rt.Submit(ctx, agents, stale)
	if !errors.Is(err, runtime.ErrConflict) || rc.Request.Status != runtime.Rejected {
		t.Fatalf("a request on N1 as it was: %+v, %v", rc.Request, err)
	}
	read(t, rt, func(r runtime.Reader) error {
		n, err := r.Node("N1")
		if err == nil && n.Concept != "C-merchant" {
			t.Errorf("the stale request overwrote N1: %+v", n)
		}
		return err
	})
	// What the stale request does not change is no conflict.
	if _, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "classify-N2", Base: base,
		Ops: []semantic.Op{semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}}}); err != nil {
		t.Errorf("a request on N2, unchanged since its base: %v", err)
	}
	// Made again against the version that has N1 classified, it goes.
	stale.Key, stale.Base = "classify-N1-gym-2", current(t, rt)
	if _, err := rt.Submit(ctx, agents, stale); err != nil {
		t.Errorf("the request rebased: %v", err)
	}
	// A base the semantic layer has not reached is no base.
	if _, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "future", Base: current(t, rt) + 1,
		Ops: []semantic.Op{semantic.ClassifyNode{Node: "N2", Concept: "C-gym"}}}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a base after the current version: %v", err)
	}
}

// TestAChangeUndoneInTheSameRequestIsNoChange: a node classified under
// another concept and back in one request is as it was, its stamps included;
// the request changes nothing else, so it is a no-op and no version.
func TestAChangeUndoneInTheSameRequestIsNoChange(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-gym", Domain: "D-pay", Name: "gym", Definition: "a fitness club"},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})
	stored := func() semantic.Node {
		var n *semantic.Node
		read(t, rt, func(r runtime.Reader) (err error) {
			n, err = r.Node("N1")
			return err
		})
		return *n
	}
	was, v := stored(), current(t, rt)
	there := []semantic.Op{semantic.ClassifyNode{Node: "N1", Concept: "C-gym"}, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}}
	rc, err := submit(t, rt, agents, there...)
	must(t, err)
	if rc.Request.Status != runtime.NoOp || len(rc.Changes) != 0 || current(t, rt) != v {
		t.Errorf("receipt %+v, %v, version %d: want a no-op at version %d", rc.Request, summary(rc.Changes), current(t, rt), v)
	}
	if is := stored(); is.Updated != was.Updated || is.Concept != was.Concept {
		t.Errorf("N1 %+v, was %+v", is, was)
	}
	// With another change, that change is the commit's only one.
	rc, err = submit(t, rt, agents, append(there, semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"})...)
	must(t, err)
	if got := summary(rc.Changes); !slices.Equal(got, []string{"node N2 modified"}) || rc.Request.Version != v+1 {
		t.Errorf("changes %v at version %d", got, rc.Request.Version)
	}
	if is := stored(); is.Updated != was.Updated {
		t.Errorf("N1 was stamped again: %+v", is)
	}
}

func TestACorrectionIsANewVersionAndKeepsTheHistory(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}})
	merged := current(t, rt)
	// A person finds N2 was no duplicate, and corrects what it rests on:
	// N2 is invalidated, by the same way in, with no approval to wait for.
	rc, err := rt.Submit(ctx, person, runtime.ChangeRequest{Key: "correct-N2", Base: merged, Reason: "a fact about the merchant, not the merchant",
		Ops: []semantic.Op{semantic.Invalidate{Kind: semantic.KindNode, ID: "N2", Reason: "merged by mistake"}}})
	must(t, err)
	if rc.Request.Kind != runtime.Correction || rc.Request.Status != runtime.Committed || rc.Request.Version != merged+1 {
		t.Errorf("correction %+v", rc.Request)
	}
	history := changes(t, rt, runtime.ChangeFilter{Kind: semantic.KindNode, Object: "N2"})
	if got := summary(history); !slices.Equal(got, []string{"node N2 created", "node N2 merged", "node N2 invalidated"}) {
		t.Fatalf("N2's history %v", got)
	}
	if state(t, history[1].After) != semantic.Merged || state(t, history[2].Before) != semantic.Merged {
		t.Errorf("the merge is not kept as it was: %s, %s", history[1].After, history[2].Before)
	}
	// Since a version: what the commits after it changed, corrections
	// included.
	if got := summary(changes(t, rt, runtime.ChangeFilter{Since: merged})); !slices.Equal(got, []string{"node N2 invalidated"}) {
		t.Errorf("changes since version %d: %v", merged, got)
	}
}

// TestTheSameChangeAgainHasTheSameDigest: a node classified under a concept,
// then another, then the first again, became the same as the first time.
func TestTheSameChangeAgainHasTheSameDigest(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-gym", Domain: "D-pay", Name: "gym", Definition: "a fitness club"})
	var digests []string
	for _, concept := range []string{"C-merchant", "C-gym", "C-merchant"} {
		rc, err := submit(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: concept})
		must(t, err)
		digests = append(digests, rc.Changes[0].Digest())
	}
	if digests[0] != digests[2] || digests[0] == digests[1] {
		t.Errorf("digests %v: want the first and the last the same, the middle another", digests)
	}
}

func TestChangesAreOfARun(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	for run, op := range map[string]semantic.Op{
		"run-1": semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		"run-2": semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N1"},
	} {
		if _, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: run, Key: run, Base: current(t, rt), Ops: []semantic.Op{op}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := summary(changes(t, rt, runtime.ChangeFilter{Run: "run-2"})); !slices.Equal(got, []string{"relation R1 created"}) {
		t.Errorf("run-2's changes %v", got)
	}
	if got := requests(t, rt, runtime.RequestFilter{Run: "run-1"}); len(got) != 1 || got[0].Key != "run-1" {
		t.Errorf("run-1's requests %+v", got)
	}
}

// faulty is a store whose transactions fail as told: saving a node, or
// writing a commit's changes once its request is written. Before each transaction it calls
// meanwhile, if set, to let something else happen first.
type faulty struct {
	runtime.Store
	failSave, failRecord bool
	meanwhile            func()
}

var errDisk = errors.New("disk I/O error")

func (s *faulty) Update(ctx context.Context, f func(runtime.Tx) error) error {
	if s.meanwhile != nil {
		s.meanwhile()
	}
	return s.Store.Update(ctx, func(tx runtime.Tx) error { return f(&faultyTx{Tx: tx, s: s}) })
}

type faultyTx struct {
	runtime.Tx
	s *faulty
}

func (t *faultyTx) Save(obj any) error {
	if _, ok := obj.(*semantic.Node); ok && t.s.failSave {
		return errDisk
	}
	return t.Tx.Save(obj)
}

func (t *faultyTx) Record(req *runtime.Request, changes []runtime.Change) error {
	if t.s.failRecord && len(changes) > 0 {
		if err := t.Tx.Record(req, nil); err != nil {
			return err
		}
		return errDisk
	}
	return t.Tx.Record(req, changes)
}

func faultyFixture(t *testing.T) (*runtime.Runtime, *faulty) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := &faulty{Store: db}
	rt := runtime.New(s)
	t.Cleanup(func() { rt.Close() })
	must(t, rt.WriteWork(ctx, worker1, "W1", "T1", []production.Candidate{
		{ID: "c1", Kind: semantic.Entity, Statement: "merchant Crossfit_Hanna", Fields: []production.Field{field("merchant")}},
		{ID: "c2", Kind: semantic.Fact, Statement: "Crossfit_Hanna has 55139 payments", Fields: []production.Field{field("merchant")}},
	}, accepted("worker-1", "T1")))
	must(t, rt.WriteWork(ctx, worker2, "W2", "T2", []production.Candidate{
		{ID: "c1", Kind: semantic.Entity, Statement: "fitness club Crossfit Hanna", Fields: []production.Field{field("merchant")}},
	}, accepted("worker-2", "T2")))
	organized(t, rt)
	return rt, s
}

func TestAFailedRequestIsRecordedAndTriedAgainUnderItsKey(t *testing.T) {
	rt, s := faultyFixture(t)
	v := current(t, rt)
	req := runtime.ChangeRequest{Key: "classify-N1", Base: v, Ops: []semantic.Op{semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}}}
	s.failSave = true
	rc, err := rt.Submit(ctx, agents, req)
	if !errors.Is(err, errDisk) || rc.Request == nil || rc.Request.Status != runtime.Failed || current(t, rt) != v {
		t.Fatalf("receipt %+v, %v", rc.Request, err)
	}
	s.failSave = false
	again, err := rt.Submit(ctx, agents, req)
	must(t, err)
	if again.Replayed || again.Request.ID == rc.Request.ID || again.Request.Status != runtime.Committed || again.Request.Version != v+1 {
		t.Errorf("tried again: %+v", again)
	}
	// The failure stays in the log beside the commit.
	if got := requests(t, rt, runtime.RequestFilter{Status: runtime.Failed}); len(got) != 1 || got[0].ID != rc.Request.ID || got[0].Result == "" {
		t.Errorf("failed requests %+v", got)
	}
}

// TestAKeyIsItsRequestsEvenOnceItFailed: a request that failed may be tried
// again under its key; another request may not take the key.
func TestAKeyIsItsRequestsEvenOnceItFailed(t *testing.T) {
	rt, s := faultyFixture(t)
	req := runtime.ChangeRequest{Key: "classify", Base: current(t, rt), Ops: []semantic.Op{semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}}}
	s.failSave = true
	if _, err := rt.Submit(ctx, agents, req); !errors.Is(err, errDisk) {
		t.Fatalf("err = %v", err)
	}
	s.failSave = false
	other := req
	other.Ops = []semantic.Op{semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}}
	if _, err := rt.Submit(ctx, agents, other); !errors.Is(err, runtime.ErrKeyReused) {
		t.Errorf("another request under the failed request's key: %v", err)
	}
	read(t, rt, func(r runtime.Reader) error {
		n, err := r.Node("N2")
		if err == nil && n.State != semantic.Unclassified {
			t.Errorf("the other request took effect: %+v", n)
		}
		return err
	})
	if rc, err := rt.Submit(ctx, agents, req); err != nil || rc.Request.Status != runtime.Committed {
		t.Errorf("the failed request tried again: %+v, %v", rc.Request, err)
	}
}

// TestARejectionResubmittedMeanwhileGetsTheSameReceipt: while a rejected
// request is being recorded, the same request is submitted again and
// recorded first; both get the one rejection.
func TestARejectionResubmittedMeanwhileGetsTheSameReceipt(t *testing.T) {
	rt, s := faultyFixture(t)
	bad := runtime.ChangeRequest{Key: "relate", Base: current(t, rt), Ops: []semantic.Op{semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N9"}}}
	var other runtime.Receipt
	var otherErr error
	updates := 0
	s.meanwhile = func() {
		// The first submission's second transaction, which records its
		// rejection: the other submission goes first, whole.
		if updates++; updates == 2 {
			s.meanwhile = nil
			other, otherErr = rt.Submit(ctx, agents, bad)
		}
	}
	first, err := rt.Submit(ctx, agents, bad)
	if err == nil || otherErr == nil {
		t.Fatalf("errors %v and %v, want both rejected", err, otherErr)
	}
	if first.Request == nil || other.Request == nil || first.Request.ID != other.Request.ID || first.Request.Status != runtime.Rejected || !first.Replayed {
		t.Fatalf("receipts %+v and %+v, want the one rejection", first, other)
	}
	if got := requests(t, rt, runtime.RequestFilter{Status: runtime.Rejected}); len(got) != 1 {
		t.Errorf("%d rejections recorded, want 1", len(got))
	}
}

// TestNoChangeOfTheSemanticLayerGoesUnrecorded: if its changes and version
// cannot be written, a request changes nothing; it is recorded as failed,
// and its key stays its own.
func TestNoChangeOfTheSemanticLayerGoesUnrecorded(t *testing.T) {
	rt, s := faultyFixture(t)
	v := current(t, rt)
	req := runtime.ChangeRequest{Key: "classify", Base: v, Ops: []semantic.Op{semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}}}
	s.failRecord = true
	rc, err := rt.Submit(ctx, agents, req)
	if !errors.Is(err, errDisk) || rc.Request == nil || rc.Request.Status != runtime.Failed || len(rc.Changes) != 0 {
		t.Fatalf("receipt %+v, %v: want the request failed", rc.Request, err)
	}
	if got := requests(t, rt, runtime.RequestFilter{Status: runtime.Failed}); len(got) != 1 || got[0].ID != rc.Request.ID || got[0].Version != v {
		t.Errorf("failed requests %+v: want it recorded at version %d", got, v)
	}
	s.failRecord = false
	other := req
	other.Ops = []semantic.Op{semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}}
	if _, err := rt.Submit(ctx, agents, other); !errors.Is(err, runtime.ErrKeyReused) {
		t.Errorf("another request under the failed request's key: %v", err)
	}
	read(t, rt, func(r runtime.Reader) error {
		n, err := r.Node("N1")
		if err == nil && n.State != semantic.Unclassified {
			t.Errorf("N1 changed with no change recorded: %+v", n)
		}
		return err
	})
	if current(t, rt) != v || len(changes(t, rt, runtime.ChangeFilter{Since: v})) != 0 {
		t.Errorf("a version or a change without the commit")
	}
	if rc, err := rt.Submit(ctx, agents, req); err != nil || rc.Request.Status != runtime.Committed || rc.Request.Version != v+1 {
		t.Errorf("tried again: %+v, %v", rc.Request, err)
	}
}
