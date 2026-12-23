package kcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
	"oversight/kcp"
)

var (
	ctx    = context.Background()
	agents = semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "organizer"}
)

// layer is a semantic layer organized by two Semantic Runs and corrected by a
// person, with the versions it went through.
type layer struct {
	rt    *runtime.Runtime
	panel *kcp.Panel
	// organized is the version the first run's organization committed;
	// merged, the one the second run's merge did.
	organized, merged runtime.Version
}

func newLayer(t *testing.T) *layer {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	t.Cleanup(func() { rt.Close() })
	field := func(name string) production.Field {
		return production.Field{Source: "payments", Type: semantic.Database, Name: name, Locator: "psp_reference=1", Version: "sha256:ab12"}
	}
	write := func(worker, work, task string, candidates ...production.Candidate) {
		t.Helper()
		err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: worker}, work, task, candidates,
			production.Acceptance{Task: task, Worker: worker, By: "task-lead"})
		if err != nil {
			t.Fatal(err)
		}
	}
	write("worker-1", "W1", "T1",
		production.Candidate{ID: "c1", Kind: semantic.Entity, Statement: "merchant Crossfit_Hanna", Fields: []production.Field{field("merchant")}},
		production.Candidate{ID: "c2", Kind: semantic.Fact, Statement: "Crossfit_Hanna has 55139 payments", Fields: []production.Field{field("merchant")}})
	write("worker-2", "W2", "T2",
		production.Candidate{ID: "c1", Kind: semantic.Entity, Statement: "fitness club Crossfit Hanna", Fields: []production.Field{field("merchant")}})
	l := &layer{rt: rt, panel: kcp.New(rt)}
	l.organized = l.submit(t, "R1", "organize the first round",
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.DefineRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"},
		semantic.DefineRelationType{ID: "RT-near", Name: "near", Definition: "close by"},
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid", Relations: []string{"RT-about"}},
		// Says nothing of relation types: its members may take part in any.
		semantic.DefineConcept{ID: "C-place", Domain: "D-pay", Name: "place", Definition: "where paid"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.ClassifyNode{Node: "N3", Concept: "C-merchant"},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants", Concepts: []string{"C-merchant"}},
		semantic.CreateIndex{ID: "X2", Domain: "D-pay", Parent: "X1", Scope: "merchant payments"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1"}},
		semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N2"}},
		semantic.Relate{ID: "R-1", Type: "RT-about", From: "N2", To: "N1", Basis: []string{"the payments are the merchant's"}},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "Crossfit_Hanna"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N1", Stance: semantic.Supports, Degree: semantic.Strong},
		// Recorded, and linked to nothing yet.
		semantic.RecordEvidence{ID: "E2", Source: semantic.Source{Work: "W2", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "Crossfit Hanna"},
		semantic.RaiseUnresolved{ID: "U1", Index: "X2", Kind: semantic.UnclassifiedNodes, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N2"}}, Note: "a fact with no concept yet"},
	)
	// The name is the concept's already: judged so, it changes nothing.
	l.submit(t, "R1", "merchant is the merchant concept", semantic.ReuseConcept{Concept: "C-merchant", Term: "merchant"})
	if _, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "R1", Key: "rejected", Base: l.current(t), Reason: "no such concept",
		Ops: []semantic.Op{semantic.ClassifyNode{Node: "N2", Concept: "C-missing"}}}); err == nil {
		t.Fatal("classifying under a concept never defined took effect")
	}
	l.merged = l.submit(t, "R2", "the same club", semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	return l
}

func (l *layer) current(t *testing.T) runtime.Version {
	t.Helper()
	var v runtime.Version
	if err := l.rt.View(ctx, func(r runtime.Reader) (err error) {
		v, err = r.Version()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return v
}

func (l *layer) submit(t *testing.T, run, reason string, ops ...semantic.Op) runtime.Version {
	t.Helper()
	receipt, err := l.rt.Submit(ctx, agents, runtime.ChangeRequest{Run: run, Key: run + reason, Base: l.current(t), Reason: reason, Ops: ops})
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Request.Version
}

// unmerge is a person's correction of the merge of N3, against base.
func unmerge(base runtime.Version, key string) kcp.Correction {
	return kcp.Correction{Person: "auditor", Key: key, Type: runtime.CorrectsConsolidation,
		Target: runtime.Ref{Kind: semantic.KindNode, ID: "N3"}, Base: base, Reason: "a different club",
		Ops: []runtime.LoggedOp{{Verb: "unmerge node", Op: json.RawMessage(`{"Node":"N3"}`)}}}
}

func ids(items []kcp.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

// TestOverviewSaysWhereTheLayerStands: the version and the ontology's, the
// objects of each kind by state, the domains, what is left open, and the
// runs and corrections there have been.
func TestOverviewSaysWhereTheLayerStands(t *testing.T) {
	l := newLayer(t)
	o, err := l.panel.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if o.Version != l.merged || o.Now != o.Version || o.Ontology != 1 {
		t.Errorf("at version %d, ontology %d", o.Version, o.Ontology)
	}
	if nodes := o.Objects[semantic.KindNode]; nodes["classified"] != 1 || nodes["unclassified"] != 1 || nodes["merged"] != 1 {
		t.Errorf("nodes by state: %v", nodes)
	}
	if len(o.Domains) != 1 || o.Domains[0].ID != "D-pay" || o.Unresolved != 1 || o.Rechecks != 0 {
		t.Errorf("domains %v, %d left open, %d to verify again", o.Domains, o.Unresolved, o.Rechecks)
	}
	if _, err := l.panel.Correct(ctx, unmerge(o.Version, "k1")); err != nil {
		t.Fatal(err)
	}
	if o, err = l.panel.Overview(ctx); err != nil || o.Corrections[runtime.CorrectionEffective] != 1 || o.Rechecks == 0 {
		t.Errorf("after a correction: %+v, %v", o, err)
	}
}

// TestObjectsAreFoundWithinAScope: an index takes in the indexes under it, a
// relation or evidence is in a scope where what it ties is, and a scope that
// does not bear on a kind is refused rather than ignored.
func TestObjectsAreFoundWithinAScope(t *testing.T) {
	l := newLayer(t)
	cases := []struct {
		q    kcp.Query
		want []string
	}{
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindNode, Index: "X1"}, []string{"N1", "N2"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindNode, Index: "X2"}, []string{"N2"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindNode, Concept: "C-merchant"}, []string{"N1", "N3"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindNode, Text: "crossfit"}, []string{"N1", "N3"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindIndex, Index: "X1"}, []string{"X1", "X2"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindIndex, Concept: "C-merchant"}, []string{"X1"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindConcept, Index: "X2"}, nil},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindConcept, Index: "X1"}, []string{"C-merchant"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindRelation, Index: "X2"}, []string{"R-1"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindRelation, Concept: "C-merchant"}, []string{"R-1"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindEvidence, Index: "X1"}, []string{"E1"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindEvidence}, []string{"E1", "E2"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindEvidence, Index: "X2"}, nil},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindRelationType, Concept: "C-merchant"}, []string{"RT-about"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindRelationType, Concept: "C-place"}, []string{"RT-about", "RT-near"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindUnresolved, Index: "X1"}, []string{"U1"}},
		{kcp.Query{Version: runtime.Latest, Kind: semantic.KindDomain, Domain: "D-pay"}, []string{"D-pay"}},
	}
	for _, c := range cases {
		got, err := l.panel.Objects(ctx, c.q)
		if err != nil || !slices.Equal(ids(got.Items), c.want) || got.Version != l.merged {
			t.Errorf("%+v: %v at %d, %v", c.q, ids(got.Items), got.Version, err)
		}
	}
	for _, q := range []kcp.Query{
		{Version: runtime.Latest, Kind: semantic.KindRelationType, Domain: "D-pay"},
		{Version: runtime.Latest, Kind: semantic.KindRecheck, Index: "X1"},
		{Version: runtime.Latest, Kind: "candidate"},
	} {
		if _, err := l.panel.Objects(ctx, q); !errors.Is(err, kcp.ErrInvalid) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if _, err := l.panel.Objects(ctx, kcp.Query{Version: runtime.Latest, Kind: semantic.KindNode, Index: "X9"}); !errors.Is(err, semantic.ErrNotFound) {
		t.Errorf("within an index never made: %v", err)
	}
}

// TestAnEarlierVersionIsReadAsItWas: objects listed and shown at an earlier
// version are as they were then, and their history stops there.
func TestAnEarlierVersionIsReadAsItWas(t *testing.T) {
	l := newLayer(t)
	then, err := l.panel.Objects(ctx, kcp.Query{Kind: semantic.KindNode, Version: l.organized, Concept: "C-merchant"})
	if err != nil || then.Version != l.organized {
		t.Fatal(then, err)
	}
	for _, it := range then.Items {
		if it.State != "classified" {
			t.Errorf("at version %d, %s was %s", l.organized, it.ID, it.State)
		}
	}
	d, err := l.panel.Object(ctx, semantic.KindNode, "N3", l.organized)
	if err != nil || d.State != "classified" || len(d.History) != 1 {
		t.Errorf("N3 at version %d: %s, %d changes, %v", l.organized, d.State, len(d.History), err)
	}
	if d, err = l.panel.Object(ctx, semantic.KindNode, "N3", runtime.Latest); err != nil || d.State != "merged" || len(d.History) != 2 {
		t.Errorf("N3 now: %s, %d changes, %v", d.State, len(d.History), err)
	}
	if _, err := l.panel.Object(ctx, semantic.KindNode, "N1", l.merged+1); !errors.Is(err, runtime.ErrNoVersion) {
		t.Errorf("at a version never committed: %v", err)
	}
}

// TestANodeIsFollowedToTheFieldsItWasReadFrom: a node's detail traces it, and
// what was merged into it, to the work, the candidates and the fields its
// evidence was read from, and shows its neighbourhood.
func TestANodeIsFollowedToTheFieldsItWasReadFrom(t *testing.T) {
	l := newLayer(t)
	d, err := l.panel.Object(ctx, semantic.KindNode, "N1", runtime.Latest)
	if err != nil {
		t.Fatal(err)
	}
	if d.Trace == nil || len(d.Trace.Merged) != 1 || d.Trace.Merged[0].ID != "N3" || len(d.Trace.Sources) != 2 {
		t.Fatalf("N1 traced to %+v", d.Trace)
	}
	if len(d.Trace.Evidence) != 1 {
		t.Fatalf("N1's evidence: %+v", d.Trace.Evidence)
	}
	e := d.Trace.Evidence[0]
	if e.Evidence.ID != "E1" || e.Link.Stance != semantic.Supports || e.Field.Name != "merchant" || e.Field.Version != "sha256:ab12" || e.Field.Locator != "psp_reference=1" {
		t.Errorf("N1's evidence: %+v", e)
	}
	if !slices.Equal(ids(d.Relations), []string{"R-1"}) {
		t.Errorf("N1's relations: %v", ids(d.Relations))
	}
	r, err := l.panel.Object(ctx, semantic.KindRelation, "R-1", runtime.Latest)
	if err != nil || r.RelationTrace == nil || r.RelationTrace.From.Node.ID != "N2" || r.RelationTrace.To.Node.ID != "N1" {
		t.Errorf("R-1 traced to %+v, %v", r.RelationTrace, err)
	}
	ev, err := l.panel.Object(ctx, semantic.KindEvidence, "E1", runtime.Latest)
	if err != nil || len(ev.Links) != 1 || ev.Links[0].To.ID != "N1" || ev.Links[0].To.Kind != semantic.KindNode {
		t.Errorf("what E1 supports: %+v, %v", ev.Links, err)
	}
	c, err := l.panel.Object(ctx, semantic.KindConcept, "C-merchant", runtime.Latest)
	if err != nil || !slices.Equal(ids(c.Members), []string{"N1", "N3"}) {
		t.Errorf("the merchant concept's nodes: %v, %v", ids(c.Members), err)
	}
	dom, err := l.panel.Object(ctx, semantic.KindDomain, "D-pay", runtime.Latest)
	if err != nil || !slices.Equal(ids(dom.Members), []string{"C-merchant", "C-place", "X1"}) {
		t.Errorf("the payments domain's concepts and root indexes: %v, %v", ids(dom.Members), err)
	}
}

// TestAnIndexStandsAsKnowledgeRuntimeCountsIt: an index's organization is
// counted as Runtime.IndexState counts it, at the version read.
func TestAnIndexStandsAsKnowledgeRuntimeCountsIt(t *testing.T) {
	l := newLayer(t)
	d, err := l.panel.Object(ctx, semantic.KindIndex, "X1", runtime.Latest)
	if err != nil {
		t.Fatal(err)
	}
	want, err := l.rt.IndexState(ctx, "X1")
	if err != nil {
		t.Fatal(err)
	}
	org := d.Organization
	if org == nil || org.Stats != want.Stats || !slices.Equal(org.Children, want.Children) || len(org.Open) != len(want.Open) {
		t.Fatalf("X1 stands at %+v, Knowledge Runtime counts %+v", org, want)
	}
	if want.Stats.Nodes != 2 || want.Stats.Unclassified != 1 || want.Stats.Open != 1 {
		t.Errorf("X1 counted %+v", want.Stats)
	}
	x2, err := l.panel.Object(ctx, semantic.KindIndex, "X2", runtime.Latest)
	if err != nil || len(x2.Organization.Open) != 1 || x2.Organization.Open[0].ID != "U1" || !slices.Equal(ids(x2.Members), []string{"N2"}) ||
		x2.Organization.Stats != (runtime.IndexStats{Nodes: 1, Unclassified: 1, Open: 1}) {
		t.Errorf("X2: %+v, %v", x2.Organization, err)
	}
}

// TestTheDiffShowsEveryProposalAndWhatCameOfIt: proposals of a run, latest
// first, the ones that changed nothing and the refused ones too, each with
// the changes it made; narrowed by object, kind, type and limit.
func TestTheDiffShowsEveryProposalAndWhatCameOfIt(t *testing.T) {
	l := newLayer(t)
	d, err := l.panel.Diff(ctx, kcp.DiffQuery{Run: "R1", Until: runtime.Latest})
	if err != nil {
		t.Fatal(err)
	}
	var statuses []runtime.Status
	for _, p := range d.Proposals {
		statuses = append(statuses, p.Request.Status)
	}
	if !slices.Equal(statuses, []runtime.Status{runtime.Rejected, runtime.NoOp, runtime.Committed}) || d.More {
		t.Fatalf("the first run's proposals: %v", statuses)
	}
	if len(d.Proposals[1].Changes) != 0 || len(d.Proposals[2].Changes) == 0 || d.Proposals[0].Request.Result == "" {
		t.Errorf("what came of them: %+v", d.Proposals)
	}
	reasons := func(d kcp.Diff) []string {
		var out []string
		for _, p := range d.Proposals {
			out = append(out, p.Request.Reason)
		}
		return out
	}
	cases := []struct {
		q    kcp.DiffQuery
		want []string
	}{
		{kcp.DiffQuery{Object: "C-merchant", Until: runtime.Latest}, []string{"merchant is the merchant concept", "organize the first round"}},
		{kcp.DiffQuery{Kind: semantic.KindConcept, Object: "C-merchant", Until: runtime.Latest}, []string{"organize the first round"}},
		{kcp.DiffQuery{Type: runtime.Merged, Until: runtime.Latest}, []string{"the same club"}},
		{kcp.DiffQuery{Until: l.organized}, []string{"no such concept", "merchant is the merchant concept", "organize the first round"}},
		{kcp.DiffQuery{From: l.merged, Until: runtime.Latest}, []string{"the same club"}},
		{kcp.DiffQuery{Status: runtime.Committed, Until: runtime.Latest}, []string{"the same club", "organize the first round"}},
	}
	for _, c := range cases {
		got, err := l.panel.Diff(ctx, c.q)
		if err != nil || !slices.Equal(reasons(got), c.want) {
			t.Errorf("%+v: %v, %v", c.q, reasons(got), err)
		}
	}
	limited, err := l.panel.Diff(ctx, kcp.DiffQuery{Until: runtime.Latest, Limit: 1})
	if err != nil || len(limited.Proposals) != 1 || !limited.More || limited.Proposals[0].Request.Reason != "the same club" {
		t.Errorf("the latest one: %+v, %v", limited, err)
	}
	if _, err := l.panel.Diff(ctx, kcp.DiffQuery{Limit: -1}); !errors.Is(err, kcp.ErrInvalid) {
		t.Errorf("a negative limit: %v", err)
	}
}

// TestACorrectionGoesThroughKnowledgeRuntime: a person's correction takes
// effect as a new version and is on record; one against a version since
// changed is a conflict, on record too; one not well formed is not taken.
func TestACorrectionGoesThroughKnowledgeRuntime(t *testing.T) {
	l := newLayer(t)
	receipt, err := l.panel.Correct(ctx, unmerge(l.organized, "stale"))
	if !errors.Is(err, runtime.ErrConflict) || receipt.Request == nil || !receipt.Request.Conflicted {
		t.Errorf("a correction made against a version since changed: %+v, %v", receipt.Request, err)
	}
	receipt, err = l.panel.Correct(ctx, unmerge(l.merged, "now"))
	if err != nil || receipt.Request.Status != runtime.Committed || receipt.Request.Caller.Name != "auditor" {
		t.Fatalf("%+v, %v", receipt.Request, err)
	}
	records, err := l.panel.Corrections(ctx, runtime.CorrectionFilter{})
	if err != nil || len(records) != 2 || records[0].Status != runtime.CorrectionConflicting || records[1].Status != runtime.CorrectionEffective {
		t.Errorf("the corrections on record: %+v, %v", records, err)
	}
	n3, err := l.panel.Object(ctx, semantic.KindNode, "N3", runtime.Latest)
	if err != nil || n3.State != "classified" {
		t.Errorf("N3 after it was taken apart: %s, %v", n3.State, err)
	}
	for name, c := range map[string]kcp.Correction{
		"by no one":       func() kcp.Correction { c := unmerge(receipt.Request.Version, "a"); c.Person = ""; return c }(),
		"of no operation": func() kcp.Correction { c := unmerge(receipt.Request.Version, "b"); c.Ops[0].Verb = "unmerge"; return c }(),
		"of other fields": func() kcp.Correction {
			c := unmerge(receipt.Request.Version, "c")
			c.Ops[0].Op = json.RawMessage(`{"Node":"N3","Into":"N1"}`)
			return c
		}(),
	} {
		if _, err := l.panel.Correct(ctx, c); !errors.Is(err, kcp.ErrInvalid) {
			t.Errorf("a correction %s: %v", name, err)
		}
	}
}

// TestEveryOperationACorrectionTakesHasABlankItDecodesFrom: the contract
// gives every operation of every type of correction with all its fields,
// blank, and the blank is that operation as Knowledge Runtime decodes it.
func TestEveryOperationACorrectionTakesHasABlankItDecodesFrom(t *testing.T) {
	contracts, err := kcp.Contracts()
	if err != nil {
		t.Fatal(err)
	}
	if len(contracts) != len(runtime.CorrectionContracts()) {
		t.Fatalf("the contracts of %d types of correction", len(contracts))
	}
	for typ, c := range contracts {
		if len(c.Ops) != len(runtime.CorrectionContracts()[typ].Verbs) {
			t.Errorf("%s: %d operations", typ, len(c.Ops))
		}
		for _, op := range c.Ops {
			decoded, err := semantic.Decode(op.Verb, op.Op)
			if err != nil || decoded.Verb() != op.Verb {
				t.Errorf("%s: the blank of %s, %s: %v", typ, op.Verb, op.Op, err)
			}
		}
	}
	abstraction := contracts[runtime.CorrectsAbstraction]
	i := slices.IndexFunc(abstraction.Ops, func(op runtime.LoggedOp) bool { return op.Verb == "create index" })
	if i < 0 || !strings.Contains(string(abstraction.Ops[i].Op), `"Concepts":[]`) {
		t.Errorf("a field left out when empty is in the blank too: %+v", abstraction.Ops)
	}
	if !slices.Equal(abstraction.Invalidates, []semantic.ObjectKind{semantic.KindNode, semantic.KindIndex}) {
		t.Errorf("an abstraction correction invalidates %v", abstraction.Invalidates)
	}
}

// TestTheGraphShowsAScopeOrANeighbourhood: a graph of a scope has its nodes,
// the concepts they are classified under and the relations among them; one
// around a node reaches as far as asked, merges included; a limit cuts it,
// saying so; a scope and a focus together are refused.
func TestTheGraphShowsAScopeOrANeighbourhood(t *testing.T) {
	l := newLayer(t)
	keys := func(g kcp.Graph) []string {
		var out []string
		for _, v := range g.Vertices {
			out = append(out, v.Key)
		}
		return out
	}
	edges := func(g kcp.Graph) []string {
		var out []string
		for _, e := range g.Edges {
			out = append(out, string(e.Kind)+" "+e.From+" "+e.To+" "+e.Label)
		}
		return out
	}
	g, err := l.panel.Graph(ctx, kcp.GraphQuery{Version: runtime.Latest, Index: "X1"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys(g), []string{"node:N1", "node:N2", "concept:C-merchant"}) || g.Truncated || g.Version != l.merged {
		t.Errorf("the graph of X1: %v", keys(g))
	}
	if !slices.Equal(edges(g), []string{"classified node:N1 concept:C-merchant ", "relation node:N2 node:N1 about"}) {
		t.Errorf("the edges of X1's graph: %v", edges(g))
	}
	around, err := l.panel.Graph(ctx, kcp.GraphQuery{Version: runtime.Latest, Focus: "N2"})
	if err != nil || !slices.Equal(keys(around), []string{"node:N2", "node:N1", "concept:C-merchant"}) {
		t.Errorf("one step around N2: %v, %v", keys(around), err)
	}
	further, err := l.panel.Graph(ctx, kcp.GraphQuery{Version: runtime.Latest, Focus: "N2", Depth: 2})
	if err != nil || !slices.Equal(keys(further), []string{"node:N2", "node:N1", "node:N3", "concept:C-merchant"}) ||
		!slices.Contains(edges(further), "merged node:N3 node:N1 ") {
		t.Errorf("two steps around N2: %v %v, %v", keys(further), edges(further), err)
	}
	cut, err := l.panel.Graph(ctx, kcp.GraphQuery{Version: runtime.Latest, Focus: "N2", Depth: 2, Limit: 2})
	if err != nil || !cut.Truncated || !slices.Equal(keys(cut), []string{"node:N2", "node:N1", "concept:C-merchant"}) {
		t.Errorf("cut to the 2 nearest: %v, %v", keys(cut), err)
	}
	then, err := l.panel.Graph(ctx, kcp.GraphQuery{Version: l.organized, Focus: "N1"})
	if err != nil || slices.Contains(edges(then), "merged node:N3 node:N1 ") {
		t.Errorf("before the merge: %v, %v", edges(then), err)
	}
	for _, q := range []kcp.GraphQuery{
		{Version: runtime.Latest, Focus: "N1", Domain: "D-pay"},
		{Version: runtime.Latest, Focus: "N1", Depth: kcp.MaxGraphDepth + 1},
		{Version: runtime.Latest, Limit: -1},
	} {
		if _, err := l.panel.Graph(ctx, q); !errors.Is(err, kcp.ErrInvalid) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if _, err := l.panel.Graph(ctx, kcp.GraphQuery{Version: runtime.Latest, Focus: "N9"}); !errors.Is(err, semantic.ErrNotFound) {
		t.Errorf("around a node never made: %v", err)
	}
}
