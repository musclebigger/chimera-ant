package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"knowledge/runtime"
	"knowledge/semantic"
)

// Semantic versions read consistently, through At, on a real database.

func at(t *testing.T, rt *runtime.Runtime, v runtime.Version, f func(runtime.Snapshot) error) {
	t.Helper()
	must(t, rt.At(ctx, v, f))
}

func nodeAt(t *testing.T, s runtime.Snapshot, id string) *semantic.Node {
	t.Helper()
	n, err := s.Node(id)
	if err != nil {
		t.Fatalf("node %s at version %d: %v", id, s.Version(), err)
	}
	return n
}

func TestEveryVersionStaysReadableAsItWas(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)                                                               // version 1
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}) // 2
	apply(t, rt, agents, semantic.RecordEvidence{ID: "E3", Source: semantic.Source{Work: "W2", Candidate: "c1"},
		Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "Crossfit Hanna"}, // 3
		semantic.LinkEvidence{ID: "L3", Evidence: "E3", Node: "N3", Stance: semantic.Supports},
		semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N2", Reason: "wrong"})         // 4
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindEvidenceLink, ID: "L3", Reason: "wrong"}, // 5
		semantic.Invalidate{Kind: semantic.KindEvidence, ID: "E3", Reason: "wrong"},
		semantic.Invalidate{Kind: semantic.KindNode, ID: "N3", Reason: "wrong"})

	at(t, rt, 1, func(s runtime.Snapshot) error {
		if n := nodeAt(t, s, "N1"); n.State != semantic.Unclassified || n.Concept != "" {
			t.Errorf("N1 at version 1: %+v", n)
		}
		if merged, err := s.MergedInto("N1"); err != nil || len(merged) != 0 {
			t.Errorf("merged into N1 at version 1: %v, %v", merged, err)
		}
		if links, err := s.LinksOf(semantic.KindNode, "N3"); err != nil || len(links) != 0 {
			t.Errorf("evidence links of N3 at version 1: %v, %v", links, err)
		}
		if _, err := s.Evidence("E3"); !runtime.IsNotFound(err) {
			t.Errorf("E3 at version 1, before it was attached: %v", err)
		}
		got, err := s.IDs(semantic.KindNode)
		if err != nil || !slices.Equal(got, []string{"N1", "N2", "N3"}) {
			t.Errorf("nodes at version 1: %v, %v", got, err)
		}
		return nil
	})
	at(t, rt, 3, func(s runtime.Snapshot) error {
		if n := nodeAt(t, s, "N1"); n.Concept != "C-merchant" {
			t.Errorf("N1 at version 3: %+v", n)
		}
		merged, err := s.MergedInto("N1")
		if err != nil || len(merged) != 1 || merged[0].ID != "N3" {
			t.Fatalf("merged into N1 at version 3: %v, %v", merged, err)
		}
		links, err := s.LinksOf(semantic.KindNode, "N3")
		if err != nil || len(links) != 1 || links[0].Evidence != "E3" {
			t.Fatalf("evidence links of N3 at version 3: %v, %v", links, err)
		}
		e, err := s.Evidence("E3")
		if err != nil {
			t.Fatalf("E3 at version 3: %v", err)
		}
		// The corrections are later versions: N2, N3 and E3 are as they
		// were.
		if n := nodeAt(t, s, "N2"); n.State != semantic.Unclassified {
			t.Errorf("N2 at version 3: %+v", n)
		}
		if merged[0].State != semantic.Merged || e.State != semantic.Active {
			t.Errorf("N3 %+v, E3 %+v at version 3", merged[0], e)
		}
		return nil
	})
	at(t, rt, runtime.Latest, func(s runtime.Snapshot) error {
		if s.Version() != 5 || nodeAt(t, s, "N2").State != semantic.Invalidated {
			t.Errorf("the latest version %d, N2 %+v", s.Version(), nodeAt(t, s, "N2"))
		}
		return nil
	})
	// Before any commit the semantic layer is empty, and readable.
	at(t, rt, runtime.InitialVersion, func(s runtime.Snapshot) error {
		if got, err := s.IDs(semantic.KindDomain); err != nil || len(got) != 0 {
			t.Errorf("domains before any commit: %v, %v", got, err)
		}
		return nil
	})
}

// TestTheItemsOpenAtAVersionAreTheOpenOnes: a version reads the items open
// then, not those settled since, nor those settled before.
func TestTheItemsOpenAtAVersionAreTheOpenOnes(t *testing.T) {
	rt := fixture(t)
	organized(t, rt) // version 1
	node := []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}}
	apply(t, rt, agents, semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"}, // 2
		semantic.RaiseUnresolved{ID: "U1", Index: "X1", Kind: semantic.WeakEvidence, Subjects: node, Note: "one field"},
		semantic.RaiseUnresolved{ID: "U2", Index: "X1", Kind: semantic.SemanticConflict, Subjects: node, Note: "two sources"})
	apply(t, rt, agents, semantic.SettleUnresolved{ID: "U1", State: semantic.ItemResolved, Basis: "a second field"}) // 3
	for v, want := range map[runtime.Version][]string{1: nil, 2: {"U1", "U2"}, 3: {"U2"}} {
		at(t, rt, v, func(s runtime.Snapshot) error {
			open, err := s.OpenUnresolved()
			var got []string
			for _, u := range open {
				got = append(got, u.ID)
			}
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("open at version %d: %v, %v; want %v", v, got, err, want)
			}
			return nil
		})
	}
}

// TestTheLatestVersionIsTheSemanticLayerAsKept: every object at the latest
// version is the object as Knowledge Runtime keeps it now, after commits of
// every kind, a no-op and a change undone in one request included.
func TestTheLatestVersionIsTheSemanticLayerAsKept(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents,
		semantic.DefineConcept{ID: "C-gym", Domain: "D-pay", Name: "gym", Definition: "a fitness club"},
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N2", To: "N1"},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c2"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "x"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Relation: "R1", Stance: semantic.Contradicts},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "merchants"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}})
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-gym"}, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindEvidenceLink, ID: "L1", Reason: "wrong"},
		semantic.Invalidate{Kind: semantic.KindRelation, ID: "R1", Reason: "wrong"})

	kinds := []semantic.ObjectKind{semantic.KindDomain, semantic.KindConcept, semantic.KindRelationType, semantic.KindNode,
		semantic.KindRelation, semantic.KindEvidence, semantic.KindEvidenceLink, semantic.KindIndex}
	latest := map[semantic.ObjectKind]map[string]string{}
	at(t, rt, runtime.Latest, func(s runtime.Snapshot) error {
		for _, kind := range kinds {
			got, err := s.IDs(kind)
			if err != nil {
				return err
			}
			latest[kind] = map[string]string{}
			for _, id := range got {
				if latest[kind][id], err = asJSON(s, kind, id); err != nil {
					return err
				}
			}
		}
		return nil
	})
	n := 0
	read(t, rt, func(r runtime.Reader) error {
		for kind, objs := range latest {
			for id, then := range objs {
				n++
				now, err := asJSON(r, kind, id)
				if err != nil {
					return err
				}
				if now != then {
					t.Errorf("%s %s at the latest version:\n%s\nkept:\n%s", kind, id, then, now)
				}
			}
		}
		return nil
	})
	if n != 12 {
		t.Errorf("%d objects at the latest version, want 12: %v", n, latest)
	}
}

// getters are what both the current objects and a snapshot read.
type getters interface {
	Domain(id string) (*semantic.Domain, error)
	Concept(id string) (*semantic.Concept, error)
	RelationType(id string) (*semantic.RelationType, error)
	Node(id string) (*semantic.Node, error)
	Relation(id string) (*semantic.Relation, error)
	Evidence(id string) (*semantic.Evidence, error)
	EvidenceLink(id string) (*semantic.EvidenceLink, error)
	Index(id string) (*semantic.Index, error)
}

// asJSON is the object of the kind with id, as JSON.
func asJSON(g getters, kind semantic.ObjectKind, id string) (string, error) {
	var obj any
	var err error
	switch kind {
	case semantic.KindDomain:
		obj, err = g.Domain(id)
	case semantic.KindConcept:
		obj, err = g.Concept(id)
	case semantic.KindRelationType:
		obj, err = g.RelationType(id)
	case semantic.KindNode:
		obj, err = g.Node(id)
	case semantic.KindRelation:
		obj, err = g.Relation(id)
	case semantic.KindEvidence:
		obj, err = g.Evidence(id)
	case semantic.KindEvidenceLink:
		obj, err = g.EvidenceLink(id)
	case semantic.KindIndex:
		obj, err = g.Index(id)
	}
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(obj)
	return string(data), err
}

// TestAVersionReadsTheSameWhateverIsCommittedMeanwhile: the reads of one
// logical query, made at its version, see none of what is committed between
// them.
func TestAVersionReadsTheSameWhateverIsCommittedMeanwhile(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	var v runtime.Version
	at(t, rt, runtime.Latest, func(s runtime.Snapshot) error {
		v = s.Version()
		return nil
	})
	first := ""
	at(t, rt, v, func(s runtime.Snapshot) (err error) {
		first, err = asJSON(s, semantic.KindNode, "N1")
		return err
	})
	// Meanwhile, the layer goes on changing.
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})
	apply(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	at(t, rt, v, func(s runtime.Snapshot) error {
		again, err := asJSON(s, semantic.KindNode, "N1")
		if err != nil {
			return err
		}
		if again != first {
			t.Errorf("N1 at version %d read again:\n%s\nfirst:\n%s", v, again, first)
		}
		if merged, err := s.MergedInto("N1"); err != nil || len(merged) != 0 {
			t.Errorf("merged into N1 at version %d: %v, %v", v, merged, err)
		}
		return nil
	})
}

// TestCommitsGoOnWhileASnapshotIsOpen: a query reading version 1 holds up
// no commit; version 2 is published meanwhile, and the query still reads 1.
func TestCommitsGoOnWhileASnapshotIsOpen(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	at(t, rt, 1, func(s runtime.Snapshot) error {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		rc, err := rt.Submit(c, agents, runtime.ChangeRequest{Key: "meanwhile", Base: 1, Ops: []semantic.Op{semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"}}})
		if err != nil || rc.Request.Version != 2 {
			t.Fatalf("a commit while version 1 is read: %+v, %v", rc.Request, err)
		}
		if n := nodeAt(t, s, "N1"); n.State != semantic.Unclassified {
			t.Errorf("N1 read at version 1 after version 2 was published: %+v", n)
		}
		return nil
	})
}

func TestEachVersionIsBoundToItsOntologyVersion(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)                                                                          // 1: the ontology too
	apply(t, rt, agents, semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"})            // 2: nodes only
	apply(t, rt, agents, semantic.DefineRelationType{ID: "RT-x", Name: "x", Definition: "x"}) // 3
	apply(t, rt, agents, semantic.Relate{ID: "R1", Type: "RT-x", From: "N2", To: "N1"})       // 4
	for v, want := range map[runtime.Version]runtime.Version{0: 0, 1: 1, 2: 1, 3: 3, 4: 3} {
		at(t, rt, v, func(s runtime.Snapshot) error {
			if got, err := s.Ontology(); err != nil || got != want {
				t.Errorf("version %d is bound to ontology version %d, %v; want %d", v, got, err, want)
			}
			return nil
		})
	}
}

func TestAVersionNeverCommittedIsNotRead(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	for _, v := range []runtime.Version{2, 99, -2} {
		if err := rt.At(ctx, v, func(runtime.Snapshot) error { return nil }); !errors.Is(err, runtime.ErrNoVersion) {
			t.Errorf("version %d: %v", v, err)
		}
	}
}

func TestANodeTracesBackAsItWasAtAVersion(t *testing.T) {
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents, semantic.MergeNodes{Into: "N1", Nodes: []string{"N3"}})
	before, err := rt.TraceAt(ctx, 1, "N1")
	must(t, err)
	if len(before.Merged) != 0 || len(before.Sources) != 1 {
		t.Errorf("N1 at version 1 traces to %+v", before)
	}
	after, err := rt.TraceAt(ctx, runtime.Latest, "N1")
	must(t, err)
	if len(after.Merged) != 1 || len(after.Sources) != 2 {
		t.Errorf("N1 at the latest version traces to %+v", after)
	}
}
