package runtime_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"knowledge/runtime"
	"knowledge/semantic"
)

// drafted is the fixture's work with the first ontology the Semantic Agents
// drafted from it, as one commit, and nodes organized under it.
func drafted(t *testing.T) *runtime.Runtime {
	t.Helper()
	rt := fixture(t)
	apply(t, rt, agents,
		semantic.CreateDomain{ID: "D-pay", Name: "payments"},
		semantic.DefineRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"},
		semantic.DefineRelationType{ID: "RT-paid", Name: "paid", Definition: "one paid the other"},
		semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid", Aliases: []string{"vendor"},
			Scope: "card payments", Attributes: []string{"MCC"}, Relations: []string{"RT-about"}, Source: "run-1"},
		semantic.DefineConcept{ID: "C-count", Domain: "D-pay", Name: "payment count", Definition: "how many payments"})
	apply(t, rt, agents,
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.ClassifyNode{Node: "N2", Concept: "C-count"},
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N1"})
	return rt
}

func ontology(t *testing.T, rt *runtime.Runtime, v runtime.Version) runtime.Ontology {
	t.Helper()
	o, err := rt.Ontology(ctx, v)
	must(t, err)
	return o
}

func concept(o runtime.Ontology, id string) *semantic.Concept {
	for _, c := range o.Concepts {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// TestTheFirstOntologyIsVersionOne: the concepts and relation types the
// Semantic Agents draft first take effect as version 1 of the ontology,
// recorded with the request and run that made it; there is none before.
func TestTheFirstOntologyIsVersionOne(t *testing.T) {
	rt := fixture(t)
	if o := ontology(t, rt, runtime.Latest); o.Number != 0 || len(o.Concepts) != 0 {
		t.Errorf("the ontology before any %+v", o)
	}
	_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "run-1", Key: "draft", Base: runtime.InitialVersion, Reason: "first draft",
		Ops: []semantic.Op{semantic.CreateDomain{ID: "D-pay", Name: "payments"},
			semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
			semantic.DefineRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"}}})
	must(t, err)
	o := ontology(t, rt, runtime.Latest)
	if o.Number != 1 || len(o.Concepts) != 1 || len(o.RelationTypes) != 1 || o.Concepts[0].Version != 1 {
		t.Errorf("the ontology drafted %+v", o)
	}
	history, err := rt.OntologyHistory(ctx)
	must(t, err)
	if len(history) != 1 || history[0].Number != 1 || history[0].Run != "run-1" || history[0].Reason != "first draft" || len(history[0].Changes) != 2 {
		t.Errorf("history %+v", history)
	}
}

// TestARevisedConceptIsANewVersionAndRechecksWhatRestsOnIt: a concept
// revised is at its next version, a new version of the ontology whose change
// says what it was and is; the version before stays readable, and what rests
// on the concept is rechecked. Revising it as it is changes nothing.
func TestARevisedConceptIsANewVersionAndRechecksWhatRestsOnIt(t *testing.T) {
	rt := drafted(t)
	first := current(t, rt)
	revise := semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "a business paid by card", Aliases: []string{"vendor"},
		Scope: "card payments", Attributes: []string{"MCC"}, Relations: []string{"RT-about"}, Source: "run-1"}
	apply(t, rt, agents, revise)
	o := ontology(t, rt, runtime.Latest)
	if c := concept(o, "C-merchant"); o.Number != 2 || c.Version != 2 || c.Definition != "a business paid by card" {
		t.Errorf("the ontology revised: number %d, %+v", o.Number, c)
	}
	if c := concept(ontology(t, rt, first), "C-merchant"); c.Version != 1 || c.Definition != "who is paid" {
		t.Errorf("C-merchant at version %d %+v", first, c)
	}
	history, err := rt.OntologyHistory(ctx)
	must(t, err)
	if last := history[len(history)-1]; last.Number != 2 || len(last.Changes) != 1 || last.Changes[0].Type != runtime.Modified || last.Changes[0].Before == nil {
		t.Errorf("version 2 of the ontology %+v", last)
	}
	if open := rechecks(t, rt); open["node:N1"] == nil || open["relation:R1"] == nil {
		t.Errorf("rechecks %v: want N1, classified under C-merchant, and R1, of it", sortedKeys(open))
	}
	before := current(t, rt)
	if rc, err := submit(t, rt, agents, revise); err != nil || rc.Request.Status != runtime.NoOp || current(t, rt) != before {
		t.Errorf("revised as it is: %+v, %v", rc.Request, err)
	}
}

// TestAConceptIsReusedForATermOfTheSameMeaning: a term judged to mean a
// concept already defined becomes an alias of it, the concept keeping its
// identity; judged so again, the judgment is recorded and changes nothing.
func TestAConceptIsReusedForATermOfTheSameMeaning(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.ReuseConcept{Concept: "C-merchant", Term: "supplier"})
	c := concept(ontology(t, rt, runtime.Latest), "C-merchant")
	if !slices.Equal(c.Aliases, []string{"supplier", "vendor"}) || c.Version != 2 || c.ID != "C-merchant" {
		t.Errorf("C-merchant reused for supplier %+v", c)
	}
	if open := rechecks(t, rt); len(open) != 0 {
		t.Errorf("an alias added rechecks %v", sortedKeys(open))
	}
	before := current(t, rt)
	rc, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Run: "run-2", Key: "reuse-vendor", Base: before, Reason: "vendor means merchant here",
		Ops: []semantic.Op{semantic.ReuseConcept{Concept: "C-merchant", Term: "vendor"}}})
	if err != nil || rc.Request.Status != runtime.NoOp || current(t, rt) != before {
		t.Fatalf("reused for an alias: %+v, %v", rc.Request, err)
	}
	read(t, rt, func(r runtime.Reader) error {
		reqs, err := r.Requests(runtime.RequestFilter{Run: "run-2"})
		if err == nil && (len(reqs) != 1 || reqs[0].Status != runtime.NoOp || reqs[0].Ops[0].Verb != "reuse concept") {
			t.Errorf("run-2's requests %+v", reqs)
		}
		return err
	})
	for name, op := range map[string]semantic.ReuseConcept{
		"for no term":   {Concept: "C-merchant"},
		"of no concept": {Concept: "C-none", Term: "x"},
	} {
		if err := try(t, rt, agents, op); err == nil {
			t.Errorf("reused %s", name)
		}
	}
}

// TestADeprecatedConceptIsNotUsedAnyMore: a concept deprecated stays, with
// what replaces it; no node is classified under it any more, and those that
// are are rechecked.
func TestADeprecatedConceptIsNotUsedAnyMore(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-business", Domain: "D-pay", Name: "business", Definition: "any business paid"})
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-merchant", Reason: "too narrow", ReplacedBy: "C-business"})
	c := concept(ontology(t, rt, runtime.Latest), "C-merchant")
	if c.Deprecated == nil || c.Deprecated.ReplacedBy != "C-business" || c.State != semantic.Active {
		t.Errorf("C-merchant deprecated %+v", c)
	}
	if open := rechecks(t, rt); open["node:N1"] == nil {
		t.Errorf("rechecks %v: want N1", sortedKeys(open))
	}
	apply(t, rt, agents, semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Golfclub", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}})
	for name, c := range map[string]struct {
		op   semantic.Op
		want error
	}{
		"classified under it":    {semantic.ClassifyNode{Node: "N3", Concept: "C-merchant"}, semantic.ErrState},
		"deprecated again":       {semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-merchant", Reason: "x"}, semantic.ErrState},
		"replaced by itself":     {semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "x", ReplacedBy: "C-count"}, semantic.ErrInvalid},
		"replaced by deprecated": {semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "x", ReplacedBy: "C-merchant"}, semantic.ErrState},
		"with no reason":         {semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count"}, semantic.ErrInvalid},
		"a node":                 {semantic.Deprecate{Kind: semantic.KindNode, ID: "N1", Reason: "x"}, semantic.ErrInvalid},
	} {
		if err := try(t, rt, person, c.op); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-business"})
}

// TestAConceptSaysWhatRelationsItsMembersTakePartIn: a member of a concept
// that says its relation types takes part in no other; one said to take part
// in none in particular takes part in any.
func TestAConceptSaysWhatRelationsItsMembersTakePartIn(t *testing.T) {
	rt := drafted(t)
	if err := try(t, rt, agents, semantic.Relate{ID: "R2", Type: "RT-paid", From: "N2", To: "N1"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("N1, a merchant, in a relation its concept does not say: %v", err)
	}
	apply(t, rt, agents, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid", Relations: []string{"RT-about", "RT-paid"}})
	apply(t, rt, agents, semantic.Relate{ID: "R2", Type: "RT-paid", From: "N2", To: "N1"})
	if err := try(t, rt, agents, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid", Relations: []string{"RT-none"}}); !errors.Is(err, semantic.ErrNotFound) {
		t.Errorf("a concept saying a relation type that is not: %v", err)
	}
}

// TestARevisedRelationTypeRechecksItsRelations: a relation type revised is at
// its next version, and the relations of it are rechecked; deprecated, no
// relation is made of it any more.
func TestARevisedRelationTypeRechecksItsRelations(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity", Propagates: true})
	o := ontology(t, rt, runtime.Latest)
	if i := slices.IndexFunc(o.RelationTypes, func(t *semantic.RelationType) bool { return t.ID == "RT-about" }); o.RelationTypes[i].Version != 2 || !o.RelationTypes[i].Propagates {
		t.Errorf("RT-about revised %+v", o.RelationTypes[i])
	}
	if open := rechecks(t, rt); open["relation:R1"] == nil {
		t.Errorf("rechecks %v: want R1", sortedKeys(open))
	}
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-paid", Reason: "says nothing about payments"})
	apply(t, rt, agents, semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}})
	if err := try(t, rt, agents, semantic.Relate{ID: "R3", Type: "RT-paid", From: "N3", To: "N2"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("a relation of a deprecated type: %v", err)
	}
}

// TestAnOntologyRevisedOnAnOldVersionIsRefused: a revision made against the
// version before another took effect is refused, not laid over it.
func TestAnOntologyRevisedOnAnOldVersionIsRefused(t *testing.T) {
	rt := drafted(t)
	base := current(t, rt)
	apply(t, rt, person, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "corrected by a person"})
	_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "stale", Base: base,
		Ops: []semantic.Op{semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "the agents' own"}}})
	if !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("revised on the version before: %v", err)
	}
}

// TestTheOntologyIsCarriedAsAPackage: the ontology in use is exported, with
// its domains, aliases and versions, and without what is deprecated.
func TestTheOntologyIsCarriedAsAPackage(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "a fact, not a concept"})
	p, err := rt.ExportOntology(ctx, "fuwalls-dabstep")
	must(t, err)
	if p.Source != "fuwalls-dabstep" || p.Number != 2 || len(p.Domains) != 1 || len(p.Concepts) != 1 || len(p.RelationTypes) != 2 {
		t.Fatalf("package %+v", p)
	}
	if c := p.Concepts[0]; c.ID != "C-merchant" || !slices.Equal(c.Aliases, []string{"vendor"}) || c.Version != 1 || c.Domain != "D-pay" || c.Source != "run-1" {
		t.Errorf("the merchant packaged %+v", c)
	}
	apply(t, rt, agents, semantic.DefineRelationType{ID: "RT-defines", Name: "defines", Definition: "x", Source: "package:earlier@v2"})
	p, err = rt.ExportOntology(ctx, "fuwalls-dabstep")
	must(t, err)
	if i := slices.IndexFunc(p.RelationTypes, func(t semantic.PackagedRelationType) bool { return t.ID == "RT-defines" }); i < 0 || p.RelationTypes[i].Source != "package:earlier@v2" {
		t.Errorf("relation types packaged %+v", p.RelationTypes)
	}
}

// TestAClassificationKeepsToTheConceptsRelations: a node in a relation its
// concept's members do not take part in is not classified under it.
func TestAClassificationKeepsToTheConceptsRelations(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Golfclub", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.Relate{ID: "R2", Type: "RT-paid", From: "N2", To: "N3"})
	if err := try(t, rt, agents, semantic.ClassifyNode{Node: "N3", Concept: "C-merchant"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("N3, in a relation of RT-paid, classified a merchant: %v", err)
	}
}

// TestARelationTypeAConceptSaysStays: a relation type a concept says its
// members take part in is not invalidated under it; deprecated, the concept
// is revised and carried without it.
func TestARelationTypeAConceptSaysStays(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid", Relations: []string{"RT-about", "RT-paid"}})
	if err := try(t, rt, person, semantic.Invalidate{Kind: semantic.KindRelationType, ID: "RT-paid", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("RT-paid, which C-merchant says, invalidated: %v", err)
	}
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-paid", Reason: "says nothing"})
	apply(t, rt, agents, semantic.ReuseConcept{Concept: "C-merchant", Term: "supplier"})
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-about", Reason: "says nothing either"})
	p, err := rt.ExportOntology(ctx, "x")
	must(t, err)
	for _, c := range p.Concepts {
		if c.ID == "C-merchant" && !slices.Equal(c.Relations, []string{"RT-about", "RT-paid"}) {
			t.Errorf("C-merchant carried with relations %v: the types it says, deprecated or not", c.Relations)
		}
	}
	carried := map[string]bool{}
	for _, t := range p.RelationTypes {
		carried[t.ID] = t.Deprecated
	}
	if d, ok := carried["RT-paid"]; !ok || !d || !carried["RT-about"] {
		t.Errorf("relation types carried %+v: want the deprecated ones C-merchant says, as deprecated", p.RelationTypes)
	}
	read(t, rt, func(r runtime.Reader) error {
		im, err := r.Referrers(semantic.KindRelationType, "RT-about")
		for _, x := range im {
			if x.Kind == semantic.KindConcept && x.ID != "C-merchant" {
				t.Errorf("RT-about's referrers %v", im)
			}
		}
		return err
	})
	im, err := rt.Impact(ctx, []runtime.Ref{{Kind: semantic.KindRelationType, ID: "RT-about"}})
	must(t, err)
	for _, a := range im.Affected {
		if a.Kind == semantic.KindConcept {
			t.Errorf("impact of RT-about: %+v", im.Affected)
		}
	}
}

// TestARelationTypeNoLongerPropagatingRechecksWhatItCarriedTo: what a
// relation type carried a change to before it was revised not to is
// rechecked too.
func TestARelationTypeNoLongerPropagatingRechecksWhatItCarriedTo(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity", Propagates: true})
	apply(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindRelation, Object: "R1", Outcome: semantic.StillHolds},
		semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds})
	apply(t, rt, agents, semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"})
	if open := rechecks(t, rt); open["node:N1"] == nil || open["relation:R1"] == nil {
		t.Errorf("rechecks %v: want N1, which R1 carried a change to, and R1", sortedKeys(open))
	}
}

// TestAConceptSaidAsBeforeIsTheSameChangeAgain: a concept revised back to
// what it was is what it was, for telling that organization goes round.
func TestAConceptSaidAsBeforeIsTheSameChangeAgain(t *testing.T) {
	rt := drafted(t)
	terms := func(def string) semantic.ReviseConcept {
		return semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: def}
	}
	var digests []string
	for _, def := range []string{"how many", "how many payments", "how many"} {
		before := current(t, rt)
		apply(t, rt, agents, terms(def))
		read(t, rt, func(r runtime.Reader) error {
			cs, err := r.Changes(runtime.ChangeFilter{Since: before, Kind: semantic.KindConcept})
			if err == nil {
				digests = append(digests, cs[0].Digest())
			}
			return err
		})
	}
	if digests[0] != digests[2] || digests[0] == digests[1] {
		t.Errorf("digests %v: want the first and the last alike", digests)
	}
}

// TestEveryLiveDomainIsCarried: a domain with no concept yet is carried too.
func TestEveryLiveDomainIsCarried(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.CreateDomain{ID: "D-geo", Name: "geography"})
	p, err := rt.ExportOntology(ctx, "x")
	must(t, err)
	if len(p.Domains) != 2 {
		t.Errorf("domains carried %+v", p.Domains)
	}
}

// TestARelationBreakingItsConceptsIsNotFoundToHold: a relation a revised
// concept no longer allows is not resolved as holding; invalidated, it is
// resolved as invalid.
func TestARelationBreakingItsConceptsIsNotFoundToHold(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: "how many payments", Relations: []string{"RT-paid"}})
	if open := rechecks(t, rt); open["relation:R1"] == nil {
		t.Fatalf("rechecks %v: want R1, of RT-about, from N2, a count", sortedKeys(open))
	}
	if err := try(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindRelation, Object: "R1", Outcome: semantic.StillHolds}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("R1, which C-count no longer allows, found to hold: %v", err)
	}
	apply(t, rt, agents, semantic.Invalidate{Kind: semantic.KindRelation, ID: "R1", Reason: "a count takes part in payments only"},
		semantic.ResolveRecheck{Kind: semantic.KindRelation, Object: "R1", Outcome: semantic.Invalid})
}

// TestAClassificationUnderADeprecatedConceptIsRefused: a node is not
// classified under a deprecated concept, nor in the request deprecating it,
// which takes nothing but the ontology.
func TestAClassificationUnderADeprecatedConceptIsRefused(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Golfclub", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}})
	deprecated := semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "x"}
	if err := try(t, rt, person, semantic.ClassifyNode{Node: "N3", Concept: "C-count"}, deprecated); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("N3 classified under C-count in the request deprecating it: %v", err)
	}
	apply(t, rt, person, deprecated)
	if err := try(t, rt, person, semantic.ClassifyNode{Node: "N3", Concept: "C-count"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N3 classified under C-count, deprecated: %v", err)
	}
}

// TestAnIndexNewlyCoveringADeprecatedConceptIsRefused: an index does not
// come to cover a deprecated concept, nor in the request deprecating it; one
// it covered before stays covered.
func TestAnIndexNewlyCoveringADeprecatedConceptIsRefused(t *testing.T) {
	rt := drafted(t)
	if err := try(t, rt, agents, semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants", Concepts: []string{"C-merchant"}},
		semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-merchant", Reason: "x"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("X1 covering C-merchant in the request deprecating it: %v", err)
	}
	apply(t, rt, agents, semantic.CreateIndex{ID: "X2", Domain: "D-pay", Scope: "counts"})
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "x"})
	if err := try(t, rt, agents, semantic.ScopeIndex{Index: "X2", Scope: "counts", Concepts: []string{"C-count"}}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("X2 coming to cover C-count, deprecated: %v", err)
	}
	apply(t, rt, agents, semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants", Concepts: []string{"C-merchant"}})
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-merchant", Reason: "x"})
	apply(t, rt, agents, semantic.ScopeIndex{Index: "X1", Scope: "merchants we pay", Concepts: []string{"C-merchant"}})
}

// TestAnOntologyObjectChangesOnceARequest: a concept or a relation type is
// defined, revised, reused or deprecated at most once in a request, so that
// no request goes through an ontology it does not leave: a source updated
// while a relation type was made not to propagate, and made to again, would
// miss what the type carries a change to.
func TestAnOntologyObjectChangesOnceARequest(t *testing.T) {
	rt := drafted(t)
	for name, ops := range map[string][]semantic.Op{
		"revised and back": {semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: "how many, by day"},
			semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: "how many payments"}},
		"given two aliases": {semantic.ReuseConcept{Concept: "C-count", Term: "count"}, semantic.ReuseConcept{Concept: "C-count", Term: "tally"}},
		"defined and revised": {semantic.DefineConcept{ID: "C-fee", Domain: "D-pay", Name: "fee", Definition: "x"},
			semantic.ReviseConcept{Concept: "C-fee", Name: "fee", Definition: "charged per payment"}},
	} {
		if err := try(t, rt, agents, ops...); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s in one request: %v", name, err)
		}
	}
	if err := try(t, rt, person, semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity", Propagates: true},
		semantic.UpdateSource{Source: "payments", Version: "v9"},
		semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("stopped and started propagating in one request: %v", err)
	}
	if c := concept(ontology(t, rt, runtime.Latest), "C-count"); c.Version != 1 {
		t.Errorf("C-count %+v", c)
	}
}

// TestAnOntologyChangeOfMeaningGoesAlone: a request that changes what the
// ontology means, a concept or a relation type revised, deprecated or
// invalidated, takes nothing but the ontology: anything else would be
// judged, in order, against an ontology the request does not leave, as a
// resolution undone by the revision's impact, or a source change carried,
// or not, by a relation type as it was before or after. It goes in the
// requests before or after.
func TestAnOntologyChangeOfMeaningGoesAlone(t *testing.T) {
	rt := drafted(t)
	notice := semantic.UpdateSource{Source: "payments", Version: "v9"}
	resolved := semantic.ResolveRecheck{Kind: semantic.KindRelation, Object: "R1", Outcome: semantic.StillHolds}
	stopped := semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"}
	revised := semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: "how many payments, by day"}
	for name, ops := range map[string][]semantic.Op{
		"a notice, then a relation type revised":   {notice, stopped},
		"a relation type revised, then a notice":   {stopped, notice},
		"a concept revised, then a resolution":     {revised, resolved},
		"a concept deprecated, with a notice":      {semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "x"}, notice},
		"a concept revised, with a classification": {revised, semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}},
	} {
		if err := try(t, rt, person, ops...); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-fee", Domain: "D-pay", Name: "fee", Definition: "charged per payment"},
		semantic.ReuseConcept{Concept: "C-count", Term: "tally"})
	apply(t, rt, person, notice)
}

// TestWhatARequestLeavesKeepsToItsOntology: what a request commits keeps to
// the ontology as it leaves it: a relation made before its concept was
// tightened in the request is refused; a recheck found to hold before is
// opened again, to be verified under the concept as it is; a node refuted
// keeps to nothing; a relation of a type the request deprecated is refused.
func TestWhatARequestLeavesKeepsToItsOntology(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Fact, Statement: "y", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}})
	tightened := semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: "how many payments", Relations: []string{"RT-about"}}
	if err := try(t, rt, agents, semantic.Relate{ID: "R2", Type: "RT-paid", From: "N2", To: "N3"}, tightened); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a relation its concept no longer allows once the request settled: %v", err)
	}
	apply(t, rt, agents, semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact stated about an entity"})
	onlyPaid := semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: "how many payments", Relations: []string{"RT-paid"}}
	if err := try(t, rt, agents, semantic.ResolveRecheck{Kind: semantic.KindRelation, Object: "R1", Outcome: semantic.StillHolds}, onlyPaid); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a recheck resolved in the request that tightens its concept: %v", err)
	}
	apply(t, rt, agents, onlyPaid)
	if open := rechecks(t, rt); open["relation:R1"] == nil {
		t.Errorf("rechecks %v: want R1, to be verified under its concept as tightened", sortedKeys(open))
	}
	apply(t, rt, agents, semantic.VerifyNode{Node: "N2", Verification: semantic.Refuted},
		semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N2", Outcome: semantic.Invalid})
	if err := try(t, rt, agents, semantic.DefineRelationType{ID: "RT-new", Name: "new", Definition: "x"},
		semantic.Relate{ID: "R3", Type: "RT-new", From: "N3", To: "N4"}); err != nil {
		t.Fatal(err)
	}
	if err := try(t, rt, agents, semantic.Relate{ID: "R4", Type: "RT-new", From: "N4", To: "N3"},
		semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-new", Reason: "x"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a relation of a type deprecated within the request: %v", err)
	}
}

// TestAConceptComesToSayOnlyRelationTypesInUse: a relation type a concept
// comes to say in a request is in use once it settled.
func TestAConceptComesToSayOnlyRelationTypesInUse(t *testing.T) {
	rt := drafted(t)
	if err := try(t, rt, person, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid", Relations: []string{"RT-about", "RT-paid"}},
		semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-paid", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("C-merchant coming to say RT-paid, deprecated in the request: %v", err)
	}
}

// TestWhatReplacesADeprecatedObjectStays: a concept or a relation type named
// to replace a deprecated one is not invalidated under it, in the request or
// after.
func TestWhatReplacesADeprecatedObjectStays(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-business", Domain: "D-pay", Name: "business", Definition: "any business paid"},
		semantic.DefineRelationType{ID: "RT-states", Name: "states", Definition: "a fact stating an entity"})
	if err := try(t, rt, person, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "x", ReplacedBy: "C-business"},
		semantic.Invalidate{Kind: semantic.KindConcept, ID: "C-business", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("C-business invalidated, replacing C-count: %v", err)
	}
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-paid", Reason: "x", ReplacedBy: "RT-states"})
	if err := try(t, rt, person, semantic.Invalidate{Kind: semantic.KindRelationType, ID: "RT-states", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("RT-states invalidated, replacing RT-paid: %v", err)
	}
	im, err := rt.Impact(ctx, []runtime.Ref{{Kind: semantic.KindRelationType, ID: "RT-states"}})
	must(t, err)
	if len(im.Affected) != 0 {
		t.Errorf("impact of RT-states: %+v", im.Affected)
	}
}

// TestAReplacementIsInUseAsTheRequestLeavesIt: a concept deprecated for one
// the same request deprecates is refused.
func TestAReplacementIsInUseAsTheRequestLeavesIt(t *testing.T) {
	rt := drafted(t)
	if err := try(t, rt, person, semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-count", Reason: "x", ReplacedBy: "C-merchant"},
		semantic.Deprecate{Kind: semantic.KindConcept, ID: "C-merchant", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("C-count replaced by C-merchant, deprecated in the same request: %v", err)
	}
	if err := try(t, rt, person, semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-paid", Reason: "x", ReplacedBy: "RT-about"},
		semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-about", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("RT-paid replaced by RT-about, deprecated in the same request: %v", err)
	}
}

// TestAnAliasTakenBackRechecks: an alias taken back says the term was taken
// wrongly to mean the concept: what is classified under it is rechecked.
func TestAnAliasTakenBackRechecks(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid",
		Scope: "card payments", Attributes: []string{"MCC"}, Relations: []string{"RT-about"}, Source: "run-1"})
	if open := rechecks(t, rt); open["node:N1"] == nil {
		t.Errorf("rechecks %v: want N1, classified under C-merchant, vendor taken back", sortedKeys(open))
	}
}

// TestAnOntologyObjectRevisedIsNotInvalidatedInTheSameRequest: invalidating
// is a change of a concept or a relation type too, once in a request.
func TestAnOntologyObjectRevisedIsNotInvalidatedInTheSameRequest(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.DefineRelationType{ID: "RT-new", Name: "new", Definition: "x"})
	if err := try(t, rt, person, semantic.ReviseRelationType{ID: "RT-new", Name: "new", Definition: "y"},
		semantic.Invalidate{Kind: semantic.KindRelationType, ID: "RT-new", Reason: "x"}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("RT-new revised and invalidated in one request: %v", err)
	}
}

// TestARelationInvalidatedRechecksWhatItCarriedAChangeTo: invalidating a
// relation of a type that propagates takes away what its To rested on: the
// To, and what rests on it, are rechecked; a type that stops propagating
// rechecks what its relations carried. A request does not do both, as the
// order of the two would decide what is rechecked.
func TestARelationInvalidatedRechecksWhatItCarriedAChangeTo(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity", Propagates: true})
	held := []semantic.Op{semantic.ResolveRecheck{Kind: semantic.KindRelation, Object: "R1", Outcome: semantic.StillHolds},
		semantic.ResolveRecheck{Kind: semantic.KindNode, Object: "N1", Outcome: semantic.StillHolds}}
	apply(t, rt, agents, held...)
	stopped := semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"}
	invalidated := semantic.Invalidate{Kind: semantic.KindRelation, ID: "R1", Reason: "not about it"}
	for name, ops := range map[string][]semantic.Op{"stopped, then invalidated": {stopped, invalidated}, "invalidated, then stopped": {invalidated, stopped}} {
		if err := try(t, rt, person, ops...); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s in one request: %v", name, err)
		}
	}
	apply(t, rt, person, invalidated)
	if open := rechecks(t, rt); open["node:N1"] == nil {
		t.Errorf("rechecks %v: want N1, which R1 carried a change to", sortedKeys(open))
	}

	rt = drafted(t)
	apply(t, rt, agents, semantic.ReviseRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity", Propagates: true})
	apply(t, rt, agents, held...)
	apply(t, rt, person, stopped)
	if open := rechecks(t, rt); open["node:N1"] == nil {
		t.Errorf("rechecks %v: want N1, which R1 carried a change to while RT-about propagated", sortedKeys(open))
	}
}

// TestAJudgmentOnAnOntologyRevisedSinceIsAConflict: a request judging by a
// concept or a relation type that changed what it means after the version
// it was made on (a node classified under it, a relation of it or from one
// of its members, an index covering it, a concept saying its members take
// part in it) is a conflict, told before anything else the request trips:
// the judgment was made on what it no longer is. One defined, or given an
// alias, since changed no meaning, and is none.
func TestAJudgmentOnAnOntologyRevisedSinceIsAConflict(t *testing.T) {
	rt := drafted(t)
	apply(t, rt, agents, semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "Golfclub", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Fact, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N5", Domain: "D-pay", Kind: semantic.Entity, Statement: "Golfclub_Baron_Friso", Sources: []semantic.Source{{Work: "W2", Candidate: "c1"}}},
		semantic.AddNode{ID: "N6", Domain: "D-pay", Kind: semantic.Fact, Statement: "y", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.ClassifyNode{Node: "N5", Concept: "C-merchant"},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "payments"})
	base := current(t, rt)
	at := func(ops ...semantic.Op) error {
		t.Helper()
		_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: fmt.Sprintf("K%d", keys.Add(1)), Base: base, Ops: ops})
		return err
	}
	apply(t, rt, agents, semantic.ReuseConcept{Concept: "C-merchant", Term: "seller"})
	if err := at(semantic.ClassifyNode{Node: "N3", Concept: "C-merchant"}); err != nil {
		t.Errorf("classified under C-merchant, given an alias since: %v", err)
	}
	apply(t, rt, agents, semantic.DefineConcept{ID: "C-club", Domain: "D-pay", Name: "club", Definition: "a club paid"})
	if err := at(semantic.ClassifyNode{Node: "N4", Concept: "C-club"}); err != nil {
		t.Errorf("classified under C-club, defined since: %v", err)
	}
	apply(t, rt, person, semantic.ReviseConcept{Concept: "C-count", Name: "payment count", Definition: "how many payments, by day"})
	apply(t, rt, person, semantic.ReviseRelationType{ID: "RT-paid", Name: "paid", Definition: "one paid the other by card"})
	apply(t, rt, agents, semantic.DefineRelationType{ID: "RT-old", Name: "old", Definition: "x"})
	apply(t, rt, person, semantic.Deprecate{Kind: semantic.KindRelationType, ID: "RT-old", Reason: "x"})
	for name, op := range map[string]semantic.Op{
		"a node classified under C-count":                   semantic.ClassifyNode{Node: "N1", Concept: "C-count"},
		"a relation of RT-paid":                             semantic.Relate{ID: "R2", Type: "RT-paid", From: "N2", To: "N4"},
		"a relation from a member of C-count":               semantic.Relate{ID: "R3", Type: "RT-about", From: "N2", To: "N4"},
		"an index coming to cover C-count":                  semantic.ScopeIndex{Index: "X1", Scope: "payments", Concepts: []string{"C-count"}},
		"a concept saying its members take part in RT-paid": semantic.DefineConcept{ID: "C-fee", Domain: "D-pay", Name: "fee", Definition: "x", Relations: []string{"RT-paid"}},
		"a relation of RT-old, deprecated since":            semantic.Relate{ID: "R4", Type: "RT-old", From: "N4", To: "N3"},
		"a reuse of C-count":                                semantic.ReuseConcept{Concept: "C-count", Term: "payment count"},
	} {
		if err := at(op); !errors.Is(err, runtime.ErrConflict) {
			t.Errorf("%s, revised since the base: %v", name, err)
		}
	}
	// N5, a member of C-merchant, classified in the request under C-club,
	// unchanged since: the relation is judged by C-club, whatever became of
	// what N5 was under.
	apply(t, rt, person, semantic.ReviseConcept{Concept: "C-merchant", Name: "merchant", Definition: "who is paid by card", Aliases: []string{"vendor", "seller"},
		Scope: "card payments", Attributes: []string{"MCC"}, Relations: []string{"RT-about"}, Source: "run-1"})
	if err := at(semantic.ClassifyNode{Node: "N5", Concept: "C-club"}, semantic.Relate{ID: "R6", Type: "RT-about", From: "N5", To: "N6"}); err != nil {
		t.Errorf("a relation from N5, classified in the request under C-club: %v", err)
	}
	// N2, a member of C-count revised since, classified under another
	// concept since: a relation from it judged it as it was.
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N2", Concept: "C-club"})
	if err := at(semantic.Relate{ID: "R5", Type: "RT-about", From: "N2", To: "N4"}); !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("a relation from N2, classified otherwise since the base: %v", err)
	}
}
