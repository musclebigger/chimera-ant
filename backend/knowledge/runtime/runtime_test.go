package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
)

// The tests go through Knowledge Runtime's ways in, on a real database.

var (
	ctx     = context.Background()
	agents  = semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}
	person  = semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}
	worker1 = semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}
	worker2 = semantic.Caller{Role: semantic.RoleWorker, Name: "worker-2"}
	tasks   = semantic.Caller{Role: semantic.RoleTaskAgents, Name: "task-lead"}
)

func open(t *testing.T, path string) *runtime.Runtime {
	t.Helper()
	s, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	t.Cleanup(func() { rt.Close() })
	return rt
}

func field(name string) production.Field {
	return production.Field{Source: "payments", Type: semantic.Database, Name: name, Locator: "psp_reference=1", Version: "sha256:ab12"}
}

func accepted(worker, task string) production.Acceptance {
	return production.Acceptance{Task: task, Worker: worker, By: "task-lead"}
}

// fixture is a runtime holding two Workers' accepted work: worker-1 found
// merchant Crossfit_Hanna and a fact about it; worker-2 found the same
// merchant under another spelling.
func fixture(t *testing.T) *runtime.Runtime {
	t.Helper()
	rt := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	must(t, rt.WriteWork(ctx, worker1, "W1", "T1", []production.Candidate{
		{ID: "c1", Kind: semantic.Entity, Statement: "merchant Crossfit_Hanna, MCC 7997", Fields: []production.Field{field("merchant"), field("mcc")}},
		{ID: "c2", Kind: semantic.Fact, Statement: "Crossfit_Hanna has 55139 payments", Fields: []production.Field{field("merchant")}, Uncertainty: "low"},
	}, accepted("worker-1", "T1")))
	must(t, rt.WriteWork(ctx, worker2, "W2", "T2", []production.Candidate{
		{ID: "c1", Kind: semantic.Entity, Statement: "fitness club Crossfit Hanna", Fields: []production.Field{field("merchant")}},
	}, accepted("worker-2", "T2")))
	return rt
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// keys gives each change request a key of its own.
var keys atomic.Int64

// submit submits ops as a change request made against the current version.
func submit(t *testing.T, rt *runtime.Runtime, caller semantic.Caller, ops ...semantic.Op) (runtime.Receipt, error) {
	t.Helper()
	return rt.Submit(ctx, caller, runtime.ChangeRequest{Key: fmt.Sprintf("K%d", keys.Add(1)), Base: current(t, rt), Ops: ops})
}

// try submits ops, and returns why they did not take effect, if they did not.
func try(t *testing.T, rt *runtime.Runtime, caller semantic.Caller, ops ...semantic.Op) error {
	t.Helper()
	_, err := submit(t, rt, caller, ops...)
	return err
}

// apply submits ops, which must take effect.
func apply(t *testing.T, rt *runtime.Runtime, caller semantic.Caller, ops ...semantic.Op) {
	t.Helper()
	must(t, try(t, rt, caller, ops...))
}

// current is the current semantic version.
func current(t *testing.T, rt *runtime.Runtime) runtime.Version {
	t.Helper()
	var v runtime.Version
	read(t, rt, func(r runtime.Reader) (err error) {
		v, err = r.Version()
		return err
	})
	return v
}

// organized adds a domain, a concept, a relation type and three nodes.
func organized(t *testing.T, rt *runtime.Runtime) {
	t.Helper()
	apply(t, rt, agents,
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.CreateDomain{ID: "D-geo", Name: "geography"},
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
		semantic.DefineRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N3", Domain: "D-geo", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
	)
}

func read(t *testing.T, rt *runtime.Runtime, f func(runtime.Reader) error) {
	t.Helper()
	must(t, rt.View(ctx, f))
}

func TestWorkIsWrittenByItsWorkerOnceAccepted(t *testing.T) {
	rt := fixture(t)
	read(t, rt, func(r runtime.Reader) error {
		w, err := r.Work("W1")
		if err != nil {
			return err
		}
		if w.Worker != "worker-1" || w.Accepted.By != "task-lead" || len(w.Candidates) != 2 || w.Candidates[1].Uncertainty != "low" {
			t.Errorf("work %+v", w)
		}
		return nil
	})
	one := []production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "x", Fields: []production.Field{field("amount")}}}
	for name, c := range map[string]struct {
		caller semantic.Caller
		id     string
		accept production.Acceptance
		want   error
	}{
		"not accepted":            {worker1, "W9", production.Acceptance{}, semantic.ErrForbidden},
		"accepted for another":    {worker1, "W9", accepted("worker-2", "T9"), semantic.ErrForbidden},
		"accepted for other task": {worker1, "W9", accepted("worker-1", "T8"), semantic.ErrForbidden},
		"by Task Agents":          {tasks, "W9", accepted("task-lead", "T9"), semantic.ErrForbidden},
		"by Semantic Agents":      {agents, "W9", accepted("classifier", "T9"), semantic.ErrForbidden},
		"written again":           {worker1, "W1", accepted("worker-1", "T9"), semantic.ErrExists},
	} {
		if err := rt.WriteWork(ctx, c.caller, c.id, "T9", one, c.accept); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	for name, bad := range map[string]production.Candidate{
		"no field":      {ID: "c1", Kind: semantic.Fact, Statement: "x"},
		"synthesis":     {ID: "c1", Kind: semantic.Synthesis, Statement: "x", Fields: []production.Field{field("a")}},
		"field version": {ID: "c1", Kind: semantic.Fact, Statement: "x", Fields: []production.Field{{Source: "payments", Name: "a"}}},
	} {
		if err := rt.WriteWork(ctx, worker1, "W9", "T9", []production.Candidate{bad}, accepted("worker-1", "T9")); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
}

func TestOnlySemanticAgentsAndPeopleWriteTheSemanticLayer(t *testing.T) {
	rt := fixture(t)
	for _, caller := range []semantic.Caller{worker1, tasks, {Role: "robot", Name: "x"}, {Role: semantic.RoleSemanticAgents}} {
		err := try(t, rt, caller, semantic.CreateDomain{ID: "D-pay", Name: "payments"})
		if !errors.Is(err, semantic.ErrForbidden) && !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%+v wrote the semantic layer: %v", caller, err)
		}
	}
	read(t, rt, func(r runtime.Reader) error {
		if _, err := r.Domain("D-pay"); !runtime.IsNotFound(err) {
			t.Errorf("the domain was written: %v", err)
		}
		return nil
	})
	// A person corrects what Semantic Agents organized, but does not
	// organize it in their place.
	organized(t, rt)
	apply(t, rt, person, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})
	if err := try(t, rt, person, semantic.DefineConcept{ID: "C-x", Domain: "D-pay", Name: "x", Definition: "x"}); !errors.Is(err, semantic.ErrForbidden) {
		t.Errorf("a person defined a concept: %v", err)
	}
}

func TestObjectsAndTheirReferencesAreKept(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents,
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		// Across domains.
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N3", Basis: []string{"same merchant key"}},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"},
			Location: "psp_reference=1", Quote: "Crossfit_Hanna"},
		semantic.LinkEvidence{ID: "L-E1", Evidence: "E1", Node: "N2", Stance: semantic.Supports},
		semantic.RecordEvidence{ID: "E2", Source: semantic.Source{Work: "W2", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "merchant"},
			Hash: "sha256:9f"},
		semantic.LinkEvidence{ID: "L-E2", Evidence: "E2", Relation: "R1", Stance: semantic.Supports, Degree: semantic.Partial},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.CreateIndex{ID: "X2", Domain: "D-pay", Parent: "X1", Scope: "gyms"},
		semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N1", "N2"}},
	)
	read(t, rt, func(r runtime.Reader) error {
		n1, err := r.Node("N1")
		if err != nil {
			return err
		}
		if n1.State != semantic.Classified || n1.Concept != "C-merchant" || n1.Domain != "D-pay" || n1.Created.By != agents {
			t.Errorf("N1 %+v", n1)
		}
		rel, err := r.Relation("R1")
		if err != nil {
			return err
		}
		if rel.From != "N2" || rel.To != "N3" || rel.Type != "RT-about" || !rel.Live() {
			t.Errorf("R1 %+v", rel)
		}
		links, err := r.LinksOf(semantic.KindRelation, "R1")
		if err != nil || len(links) != 1 || links[0].Evidence != "E2" || links[0].Degree != semantic.Partial {
			t.Fatalf("links of R1 %+v, %v", links, err)
		}
		if e, err := r.Evidence("E2"); err != nil || e.Hash != "sha256:9f" || e.Source.Work != "W2" || e.Type != semantic.Database || e.Validity != semantic.Valid {
			t.Errorf("E2 %+v, %v", e, err)
		}
		x, err := r.Index("X2")
		if err != nil || x.Parent != "X1" || !slices.Equal(x.Nodes, []string{"N1", "N2"}) {
			t.Errorf("X2 %+v, %v", x, err)
		}
		c, err := r.Concept("C-merchant")
		if err != nil || c.Version != 1 || !c.Live() {
			t.Errorf("concept %+v, %v", c, err)
		}
		return nil
	})
}

func TestWritesThatBreakTheSchemaAreRefused(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	src := semantic.Source{Work: "W1", Candidate: "c1"}
	apply(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}},
		semantic.RecordEvidence{ID: "E0", Source: src, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"})
	for name, c := range map[string]struct {
		op   semantic.Op
		want error
	}{
		"domain without name":       {semantic.CreateDomain{ID: "D-x"}, semantic.ErrInvalid},
		"domain twice":              {semantic.CreateDomain{ID: "D-pay", Name: "again"}, semantic.ErrExists},
		"concept without domain":    {semantic.DefineConcept{ID: "C-x", Domain: "D-none", Name: "x", Definition: "x"}, semantic.ErrNotFound},
		"concept overwritten":       {semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "changed"}, semantic.ErrExists},
		"unknown node kind":         {semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: "transaction", Statement: "x", Sources: []semantic.Source{src}}, semantic.ErrInvalid},
		"fact from nothing":         {semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "x"}, semantic.ErrInvalid},
		"unknown candidate":         {semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c9"}}}, semantic.ErrNotFound},
		"unknown work":              {semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W9", Candidate: "c1"}}}, semantic.ErrNotFound},
		"synthesis of one node":     {semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "x", DerivedFrom: []string{"N1"}}, semantic.ErrInvalid},
		"synthesis of merged node":  {semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "x", DerivedFrom: []string{"N1", "N3"}}, semantic.ErrState},
		"node ID taken":             {semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{src}}, semantic.ErrExists},
		"relation type not defined": {semantic.Relate{ID: "R9", Type: "supports", From: "N1", To: "N2"}, semantic.ErrNotFound},
		"relation to merged node":   {semantic.Relate{ID: "R9", Type: "RT-about", From: "N2", To: "N3"}, semantic.ErrState},
		"relation to itself":        {semantic.Relate{ID: "R9", Type: "RT-about", From: "N2", To: "N2"}, semantic.ErrInvalid},
		"relation to nothing":       {semantic.Relate{ID: "R9", Type: "RT-about", From: "N2", To: "N9"}, semantic.ErrNotFound},
		"unknown concept":           {semantic.ClassifyNode{Node: "N2", Concept: "C-missing"}, semantic.ErrNotFound},
		"classify merged node":      {semantic.ClassifyNode{Node: "N3", Concept: "C-merchant"}, semantic.ErrState},
		"evidence of no field":      {semantic.RecordEvidence{ID: "E9", Source: src, Field: semantic.Field{Source: "payments", Name: "amount"}, Quote: "x"}, semantic.ErrNotFound},
		"evidence saying nothing":   {semantic.RecordEvidence{ID: "E9", Source: src, Field: semantic.Field{Source: "payments", Name: "mcc"}}, semantic.ErrInvalid},
		"evidence ID taken":         {semantic.RecordEvidence{ID: "E0", Source: src, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"}, semantic.ErrExists},
		"a link to no evidence":     {semantic.LinkEvidence{ID: "L9", Evidence: "E9", Node: "N1", Stance: semantic.Supports}, semantic.ErrNotFound},
		"a link on two subjects":    {semantic.LinkEvidence{ID: "L9", Evidence: "E0", Node: "N1", Relation: "R9", Stance: semantic.Supports}, semantic.ErrInvalid},
		"a link on nothing":         {semantic.LinkEvidence{ID: "L9", Evidence: "E0", Stance: semantic.Supports}, semantic.ErrInvalid},
		"a link without stance":     {semantic.LinkEvidence{ID: "L9", Evidence: "E0", Node: "N1"}, semantic.ErrInvalid},
		"a link of unknown degree":  {semantic.LinkEvidence{ID: "L9", Evidence: "E0", Node: "N1", Stance: semantic.Supports, Degree: "total"}, semantic.ErrInvalid},
		"a link to a merged node":   {semantic.LinkEvidence{ID: "L9", Evidence: "E0", Node: "N3", Stance: semantic.Supports}, semantic.ErrState},
		"verify as maybe":           {semantic.VerifyNode{Node: "N1", Verification: "maybe"}, semantic.ErrInvalid},
		"verify a merged node":      {semantic.VerifyNode{Node: "N3", Verification: semantic.Verified}, semantic.ErrState},
		"index of no domain":        {semantic.CreateIndex{ID: "X9", Domain: "D-none", Scope: "x"}, semantic.ErrNotFound},
		"merge into itself":         {semantic.MergeNodes{Into: "N1", Nodes: []string{"N1"}}, semantic.ErrInvalid},
		"merge a merged node":       {semantic.MergeNodes{Into: "N2", Nodes: []string{"N3"}}, semantic.ErrState},
		"invalidate without reason": {semantic.Invalidate{Kind: semantic.KindNode, ID: "N2"}, semantic.ErrInvalid},
		"invalidate unknown kind":   {semantic.Invalidate{Kind: "work", ID: "W1", Reason: "x"}, semantic.ErrInvalid},
	} {
		if err := try(t, rt, agents, c.op); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// A node no Work holds is told the way to ask for it, whether it names
	// a Work there is not or none.
	for name, sources := range map[string][]semantic.Source{"of a Work there is not": {{Work: "W9", Candidate: "c1"}}, "of no Work": nil} {
		if err := try(t, rt, agents, semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: sources}); err == nil || !strings.Contains(err.Error(), semantic.AskForWork) {
			t.Errorf("a node %s is not told the way: %v", name, err)
		}
	}
	// A concept, and an index, of another domain than the node's.
	apply(t, rt, agents,
		semantic.DefineConcept{ID: "C-country", Domain: "D-geo", Name: "country", Definition: "a country"},
		semantic.CreateIndex{ID: "X9", Domain: "D-geo", Scope: "countries"})
	if err := try(t, rt, agents, semantic.ClassifyNode{Node: "N2", Concept: "C-country"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("classified under a concept of another domain: %v", err)
	}
	if err := try(t, rt, agents, semantic.SetIndexNodes{Index: "X9", Nodes: []string{"N1"}}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("an index organizes a node of another domain: %v", err)
	}
}

func TestABatchTakesEffectWholeOrNotAtAll(t *testing.T) {
	rt := fixture(t)
	err := try(t, rt, agents,
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.Relate{ID: "R1", Type: "supports", From: "N1", To: "N1"},
	)
	if err == nil || !strings.Contains(err.Error(), "op 3 (relate)") {
		t.Fatalf("err = %v, want the third op named", err)
	}
	read(t, rt, func(r runtime.Reader) error {
		if _, err := r.Domain("D-pay"); !runtime.IsNotFound(err) {
			t.Errorf("the first op of a failed batch took effect: %v", err)
		}
		if _, err := r.Node("N1"); !runtime.IsNotFound(err) {
			t.Errorf("the second op of a failed batch took effect: %v", err)
		}
		return nil
	})
	// Each op sees what the ones before it in the batch made.
	organized(t, rt)
	read(t, rt, func(r runtime.Reader) error {
		_, err := r.Node("N3")
		return err
	})
	if err := try(t, rt, agents); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("an empty batch: %v", err)
	}
}

func TestInvalidatingKeepsHistoryAndLeavesNothingDangling(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents,
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N1"},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "x"},
		semantic.LinkEvidence{ID: "L-E1", Evidence: "E1", Node: "N2", Stance: semantic.Supports},
		semantic.AddNode{ID: "S1", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "the busiest merchant is a gym", DerivedFrom: []string{"N1", "N2"}},
	)
	inv := func(kind semantic.ObjectKind, id string) semantic.Op {
		return semantic.Invalidate{Kind: kind, ID: id, Reason: "wrong"}
	}
	for name, c := range map[string]struct {
		op   semantic.Op
		left string
	}{
		"a concept nodes are classified under": {inv(semantic.KindConcept, "C-merchant"), "node N1"},
		"a relation type in use":               {inv(semantic.KindRelationType, "RT-about"), "relation R1"},
		"a node a relation goes to":            {inv(semantic.KindNode, "N1"), "relation R1"},
		"a node a synthesis is drawn from":     {inv(semantic.KindNode, "N1"), "node S1"},
		"a domain with live objects":           {inv(semantic.KindDomain, "D-pay"), "concept C-merchant"},
	} {
		err := try(t, rt, person, c.op)
		if !errors.Is(err, semantic.ErrState) || !strings.Contains(err.Error(), c.left) {
			t.Errorf("%s: %v, want refused for %s", name, err, c.left)
		}
	}
	// Ending what refers first, in one batch, then the object.
	apply(t, rt, person, inv(semantic.KindRelation, "R1"), inv(semantic.KindNode, "S1"), inv(semantic.KindEvidenceLink, "L-E1"),
		inv(semantic.KindNode, "N2"), inv(semantic.KindEvidence, "E1"))
	read(t, rt, func(r runtime.Reader) error {
		n2, err := r.Node("N2")
		if err != nil {
			return err
		}
		if n2.State != semantic.Invalidated || n2.Invalidated == nil || n2.Invalidated.By != person || n2.Invalidated.Reason != "wrong" {
			t.Errorf("N2 %+v", n2)
		}
		if links, err := r.LinksOf(semantic.KindNode, "N2"); err != nil || len(links) != 1 || links[0].Evidence != "E1" {
			t.Errorf("the invalidated node's evidence links %+v, %v: want them kept", links, err)
		}
		if e, err := r.Evidence("E1"); err != nil || e.State != semantic.Invalidated {
			t.Errorf("the invalidated evidence %+v, %v: want it kept, invalidated", e, err)
		}
		if rel, err := r.Relation("R1"); err != nil || rel.State != semantic.Invalidated || rel.To != "N1" {
			t.Errorf("R1 %+v, %v: want it kept with its ends", rel, err)
		}
		return nil
	})
	if err := try(t, rt, person, inv(semantic.KindNode, "N2")); !errors.Is(err, semantic.ErrState) {
		t.Errorf("invalidated twice: %v", err)
	}
	if err := try(t, rt, agents, semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("an invalidated node was classified: %v", err)
	}
}

func TestNodesTraceBackToTheWorkersFields(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents,
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"},
		semantic.LinkEvidence{ID: "L-E1", Evidence: "E1", Node: "N1", Stance: semantic.Supports},
		semantic.RecordEvidence{ID: "E3", Source: semantic.Source{Work: "W2", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "Crossfit Hanna"},
		semantic.LinkEvidence{ID: "L-E3", Evidence: "E3", Node: "N3", Stance: semantic.Supports},
		// Two Workers found the same merchant: one node, keeping both.
		semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}},
		semantic.AddNode{ID: "S1", Domain: "D-pay", Kind: semantic.Synthesis, Statement: "the busiest merchant is a gym", DerivedFrom: []string{"N1", "N2"}},
	)
	tr, err := rt.Trace(ctx, "N1")
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	for _, s := range tr.Sources {
		from = append(from, s.Worker+"/"+s.Work+"/"+s.Candidate.ID)
	}
	if !slices.Equal(from, []string{"worker-1/W1/c1", "worker-2/W2/c1"}) {
		t.Errorf("N1 comes from %v, want both Workers' candidates", from)
	}
	if len(tr.Merged) != 1 || tr.Merged[0].ID != "N3" || tr.Merged[0].MergedInto != "N1" {
		t.Errorf("merged %+v", tr.Merged)
	}
	if len(tr.Evidence) != 2 || tr.Sources[0].Candidate.Fields[1].Name != "mcc" {
		t.Errorf("evidence %+v, fields %+v", tr.Evidence, tr.Sources[0].Candidate.Fields)
	}
	syn, err := rt.Trace(ctx, "S1")
	if err != nil {
		t.Fatal(err)
	}
	if len(syn.Sources) != 0 || len(syn.DerivedFrom) != 2 || len(syn.DerivedFrom[0].Sources) != 2 || syn.DerivedFrom[1].Sources[0].Candidate.ID != "c2" {
		t.Errorf("the synthesis traces to %+v", syn.DerivedFrom)
	}
	// The Workers' candidates stay as they were: facts of production.
	read(t, rt, func(r runtime.Reader) error {
		w, err := r.Work("W2")
		if err != nil || w.Candidates[0].Statement != "fitness club Crossfit Hanna" {
			t.Errorf("W2 %+v, %v", w, err)
		}
		return nil
	})
}

func TestTheSystemPresetsNoBusinessTypes(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	// Nothing but what the Semantic Agents defined: no relation type such as
	// supports exists until they define it.
	for _, typ := range []string{"supports", "contradicts", "depends_on", "governed_by"} {
		if err := try(t, rt, agents, semantic.Relate{ID: "R-" + typ, Type: typ, From: "N1", To: "N2"}); !errors.Is(err, semantic.ErrNotFound) {
			t.Errorf("relation type %s exists unless defined: %v", typ, err)
		}
	}
	apply(t, rt, agents,
		semantic.DefineRelationType{ID: "pays_fees_under", Name: "pays fees under", Definition: "a merchant pays fees under a fee rule"},
		semantic.Relate{ID: "R1", Type: "pays_fees_under", From: "N1", To: "N2"},
	)
}

func TestTheSemanticLayerIsKeptAcrossARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	s, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	must(t, rt.WriteWork(ctx, worker1, "W1", "T1", []production.Candidate{
		{ID: "c1", Kind: semantic.Entity, Statement: "x", Fields: []production.Field{field("merchant")}}}, accepted("worker-1", "T1")))
	apply(t, rt, agents,
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
	)
	rt.Close()
	again := open(t, path)
	read(t, again, func(r runtime.Reader) error {
		n, err := r.Node("N1")
		if err != nil || n.Sources[0] != (semantic.Source{Work: "W1", Candidate: "c1"}) {
			t.Errorf("after the restart: %+v, %v", n, err)
		}
		changes, err := r.Changes(runtime.ChangeFilter{})
		if err != nil || len(changes) != 2 {
			t.Errorf("the change log after the restart: %+v, %v", changes, err)
		}
		return nil
	})
	if v := current(t, again); v != 1 {
		t.Errorf("version %d after the restart, want 1", v)
	}
}

// TestMergingKeepsIndexesToLiveNodes: an index organizing a node that is
// merged organizes the canonical node instead, in the same batch; if it
// cannot, the merge is refused and nothing changes.
func TestMergingKeepsIndexesToLiveNodes(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna again", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N4", "N2", "N1"}},
	)
	apply(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N4"}})
	read(t, rt, func(r runtime.Reader) error {
		x, err := r.Index("X1")
		if err != nil {
			return err
		}
		// N4 gives way to N1, which the index organized already: once.
		if !slices.Equal(x.Nodes, []string{"N1", "N2"}) {
			t.Errorf("index X1 organizes %v after the merge", x.Nodes)
		}
		return nil
	})
	// An index of another domain than the canonical node's cannot organize
	// it: the merge is refused, whole.
	apply(t, rt, agents,
		semantic.AddNode{ID: "N5", Domain: "D-geo", Kind: semantic.Entity, Statement: "Crossfit Hanna in geography", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.CreateIndex{ID: "X2", Domain: "D-geo", Scope: "places"},
		semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N5"}},
	)
	err := try(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N5"}})
	if !errors.Is(err, semantic.ErrState) || !strings.Contains(err.Error(), "X2") {
		t.Fatalf("a merge an index of another domain cannot follow: %v", err)
	}
	read(t, rt, func(r runtime.Reader) error {
		n5, err := r.Node("N5")
		if err != nil || n5.State != semantic.Unclassified {
			t.Errorf("N5 %+v, %v: the refused merge took effect", n5, err)
		}
		x, err := r.Index("X2")
		if err != nil || !slices.Equal(x.Nodes, []string{"N5"}) {
			t.Errorf("X2 %+v, %v", x, err)
		}
		return nil
	})
}

// TestEvidenceIsOfTheVersionTheWorkRead: evidence is of the version of its
// source that the Worker read, as the work records it; no caller can give it
// another, so it always traces back to the field as it was read.
func TestEvidenceIsOfTheVersionTheWorkRead(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"},
		Field: semantic.Field{Source: "payments", Name: "mcc"}, Quote: "7997"})
	read(t, rt, func(r runtime.Reader) error {
		e, err := r.Evidence("E1")
		if err != nil {
			return err
		}
		w, err := r.Work("W1")
		if err != nil {
			return err
		}
		f := w.Candidates[0].Fields[1]
		if e.SourceVersion != f.Version || e.Field != (semantic.Field{Source: f.Source, Name: f.Name}) || e.Location != f.Locator {
			t.Errorf("evidence %+v, the field it was read from %+v", e, f)
		}
		return nil
	})
	// A place said is kept; the version is still the work's.
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E3", Source: semantic.Source{Work: "W1", Candidate: "c1"},
		Field: semantic.Field{Source: "payments", Name: "merchant"}, Location: "psp_reference=7", Quote: "Crossfit_Hanna"})
	read(t, rt, func(r runtime.Reader) error {
		e, err := r.Evidence("E3")
		if err != nil || e.Location != "psp_reference=7" || e.SourceVersion != "sha256:ab12" {
			t.Errorf("evidence %+v, %v", e, err)
		}
		return nil
	})
	// A field the candidate does not rest on, of another source by the same
	// name included, is not evidence.
	err := try(t, rt, agents, semantic.RecordEvidence{ID: "E2", Source: semantic.Source{Work: "W1", Candidate: "c1"},
		Field: semantic.Field{Source: "merchant_data", Name: "mcc"}, Quote: "7997"})
	if !errors.Is(err, semantic.ErrNotFound) {
		t.Errorf("evidence of a field of another source: %v", err)
	}
	// A candidate resting on the same field twice is refused: which version
	// evidence is of must be certain.
	twice := production.Candidate{ID: "c1", Kind: semantic.Fact, Statement: "x", Fields: []production.Field{field("mcc"), field("mcc")}}
	if err := rt.WriteWork(ctx, worker1, "W9", "T9", []production.Candidate{twice}, accepted("worker-1", "T9")); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a candidate resting on a field twice: %v", err)
	}
}
