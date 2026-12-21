package runtime_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"knowledge/runtime"
	"knowledge/semantic"
)

// indexed adds to the organized layer a tree of indexes: X1, a root over
// merchants covering C-merchant, organizing N1 and N2, and X2 under it, over
// gyms, organizing N1 again; X3, another root of the domain.
func indexed(t *testing.T) *runtime.Runtime {
	t.Helper()
	rt := fixture(t)
	organized(t, rt)
	apply(t, rt, agents,
		semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		semantic.CreateIndex{ID: "X1", Domain: "D-pay", Scope: "Merchants and what they are paid", Concepts: []string{"C-merchant"}},
		semantic.CreateIndex{ID: "X2", Domain: "D-pay", Parent: "X1", Scope: "gyms"},
		semantic.CreateIndex{ID: "X3", Domain: "D-pay", Scope: "payment volumes"},
		semantic.SetIndexNodes{Index: "X1", Nodes: []string{"N1", "N2"}},
		semantic.SetIndexNodes{Index: "X2", Nodes: []string{"N1"}})
	return rt
}

func indexState(t *testing.T, rt *runtime.Runtime, id string) runtime.IndexState {
	t.Helper()
	st, err := rt.IndexState(ctx, id)
	must(t, err)
	return st
}

// TestIndexesFormTreesOfWhatTheyOrganize: an index holds the indexes under
// it and the nodes it organizes; a node two indexes refer to is one node,
// counted once in the statistics of the tree it is in.
func TestIndexesFormTreesOfWhatTheyOrganize(t *testing.T) {
	rt := indexed(t)
	x1 := indexState(t, rt, "X1")
	if !slices.Equal(x1.Children, []string{"X2"}) || !slices.Equal(x1.Index.Nodes, []string{"N1", "N2"}) || !slices.Equal(x1.Index.Concepts, []string{"C-merchant"}) {
		t.Errorf("X1 %+v", x1)
	}
	if want := (runtime.IndexStats{Nodes: 2, Unclassified: 1}); x1.Stats != want {
		t.Errorf("X1's statistics %+v, want %+v: N1 counted once, N2 unclassified", x1.Stats, want)
	}
	if x2 := indexState(t, rt, "X2"); x2.Index.Parent != "X1" || x2.Stats.Nodes != 1 || len(x2.Children) != 0 {
		t.Errorf("X2 %+v", x2)
	}
	read(t, rt, func(r runtime.Reader) error {
		ids, err := r.FindIndexes("", "")
		if err == nil && len(ids) != 3 {
			t.Errorf("indexes %d, want 3: two roots, one under", len(ids))
		}
		return err
	})
}

// TestAnIndexIsUnderOneParentNeverGoingRound: an index under one parent
// stays a tree: an index of another domain, of none, itself or one under it
// as its parent, or an index made again, is refused.
func TestAnIndexIsUnderOneParentNeverGoingRound(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, agents, semantic.CreateIndex{ID: "X9", Domain: "D-geo", Scope: "places"})
	for name, c := range map[string]struct {
		op   semantic.Op
		want error
	}{
		"under one under it":    {semantic.MoveIndex{Index: "X1", Parent: "X2"}, semantic.ErrInvalid},
		"under itself":          {semantic.MoveIndex{Index: "X1", Parent: "X1"}, semantic.ErrInvalid},
		"under no index":        {semantic.MoveIndex{Index: "X3", Parent: "X0"}, semantic.ErrNotFound},
		"under another domain":  {semantic.MoveIndex{Index: "X3", Parent: "X9"}, semantic.ErrInvalid},
		"made again elsewhere":  {semantic.CreateIndex{ID: "X2", Domain: "D-pay", Parent: "X3", Scope: "gyms"}, semantic.ErrExists},
		"created under nothing": {semantic.CreateIndex{ID: "X8", Domain: "D-pay", Parent: "X0", Scope: "x"}, semantic.ErrNotFound},
	} {
		if err := try(t, rt, agents, c.op); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if x2 := indexState(t, rt, "X2"); x2.Index.Parent != "X1" {
		t.Errorf("X2 moved by what was refused: %+v", x2.Index)
	}
}

// TestMovingAnIndexKeepsWhatItOrganizes: an index moved under another, then
// made a root, keeps its nodes, and nothing is copied; moving it where it is
// changes nothing, at no version.
func TestMovingAnIndexKeepsWhatItOrganizes(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, agents, semantic.MoveIndex{Index: "X2", Parent: "X3"})
	if x1, x3 := indexState(t, rt, "X1"), indexState(t, rt, "X3"); len(x1.Children) != 0 || !slices.Equal(x3.Children, []string{"X2"}) || x3.Stats.Nodes != 1 {
		t.Errorf("X1 %+v, X3 %+v", x1, x3)
	}
	before := current(t, rt)
	if rc, err := submit(t, rt, agents, semantic.MoveIndex{Index: "X2", Parent: "X3"}); err != nil || rc.Request.Status != runtime.NoOp || current(t, rt) != before {
		t.Errorf("moved where it is: %+v, %v", rc.Request, err)
	}
	apply(t, rt, agents, semantic.MoveIndex{Index: "X2"})
	x2 := indexState(t, rt, "X2")
	if x2.Index.Parent != "" || !slices.Equal(x2.Index.Nodes, []string{"N1"}) || x2.Version != current(t, rt) {
		t.Errorf("X2 made a root %+v", x2)
	}
	read(t, rt, func(r runtime.Reader) error {
		moves, err := r.Changes(runtime.ChangeFilter{Kind: semantic.KindIndex, Object: "X2", Since: before})
		if err == nil && len(moves) != 1 {
			t.Errorf("X2's changes since moving it where it was: %+v", moves)
		}
		return err
	})
	must(t, rt.At(ctx, runtime.Latest, func(snap runtime.Snapshot) error {
		ids, err := snap.IDs(semantic.KindNode)
		if err == nil && len(ids) != 3 {
			t.Errorf("nodes %v: none copied", ids)
		}
		return err
	}))
}

// TestIndexesAreFoundByScopeAndConcept: an index is found by words of its
// scope, by a concept it covers, or both; rescoping it moves it from one to
// the other.
func TestIndexesAreFoundByScopeAndConcept(t *testing.T) {
	rt := indexed(t)
	find := func(scope, concept string) []string {
		var ids []string
		read(t, rt, func(r runtime.Reader) error {
			found, err := r.FindIndexes(scope, concept)
			for _, x := range found {
				ids = append(ids, x.ID)
			}
			return err
		})
		return ids
	}
	if got := find("merchants", ""); !slices.Equal(got, []string{"X1"}) {
		t.Errorf("by scope: %v", got)
	}
	if got := find("", "C-merchant"); !slices.Equal(got, []string{"X1"}) {
		t.Errorf("by concept: %v", got)
	}
	if got := find("gyms", "C-merchant"); len(got) != 0 {
		t.Errorf("by a scope and a concept no index has both of: %v", got)
	}
	apply(t, rt, agents, semantic.ScopeIndex{Index: "X2", Scope: "gyms and fitness clubs", Concepts: []string{"C-merchant"}},
		semantic.ScopeIndex{Index: "X1", Scope: "merchants"})
	if got := find("", "C-merchant"); !slices.Equal(got, []string{"X2"}) {
		t.Errorf("by concept, rescoped: %v", got)
	}
	before := current(t, rt)
	if rc, err := submit(t, rt, agents, semantic.ScopeIndex{Index: "X1", Scope: "merchants"}); err != nil || rc.Request.Status != runtime.NoOp || current(t, rt) != before {
		t.Errorf("rescoped as it is: %+v, %v", rc.Request, err)
	}
	if err := try(t, rt, agents, semantic.ScopeIndex{Index: "X1", Scope: "merchants", Concepts: []string{"C-none"}}); !errors.Is(err, semantic.ErrNotFound) {
		t.Errorf("covering no concept: %v", err)
	}
}

// TestAnIndexLeavesOpenItemsToOrganizeLater: what an index leaves open is
// about objects in effect, settled with its basis by the Semantic Agents
// without anyone's review, and found by index; its history is in the change
// log.
func TestAnIndexLeavesOpenItemsToOrganizeLater(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, agents,
		semantic.RaiseUnresolved{ID: "U1", Index: "X1", Kind: semantic.UnclassifiedNodes, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N2"}}, Note: "a fact with no concept yet"},
		semantic.RaiseUnresolved{ID: "U2", Index: "X2", Kind: semantic.DuplicateCandidates, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}, {Kind: semantic.KindNode, ID: "N3"}}, Note: "the same merchant, spelled otherwise"})
	x1 := indexState(t, rt, "X1")
	if len(x1.Open) != 1 || x1.Open[0].ID != "U1" || x1.Stats.Open != 2 {
		t.Errorf("X1's open items %+v, statistics %+v", x1.Open, x1.Stats)
	}
	raised := current(t, rt)
	apply(t, rt, agents, semantic.SettleUnresolved{ID: "U2", State: semantic.ItemDismissed, Basis: "N3 is of another domain: not a duplicate here"})
	read(t, rt, func(r runtime.Reader) error {
		u2, err := r.Unresolved("U2")
		if err != nil {
			return err
		}
		if u2.State != semantic.ItemDismissed || u2.Basis == "" || u2.Index != "X2" || !reflect.DeepEqual(u2.Subjects, []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}, {Kind: semantic.KindNode, ID: "N3"}}) {
			t.Errorf("U2 %+v", u2)
		}
		open, err := r.OpenUnresolved()
		if err == nil && (len(open) != 1 || open[0].ID != "U1") {
			t.Errorf("open items %+v", open)
		}
		settled, err := r.Changes(runtime.ChangeFilter{Kind: semantic.KindUnresolved, Object: "U2", Since: raised})
		if err == nil && len(settled) != 1 {
			t.Errorf("U2's changes since raised %+v", settled)
		}
		return err
	})
	for name, c := range map[string]struct {
		op   semantic.Op
		want error
	}{
		"about nothing":       {semantic.RaiseUnresolved{ID: "U3", Index: "X1", Kind: semantic.OtherUnresolved, Note: "x"}, semantic.ErrInvalid},
		"about no node":       {semantic.RaiseUnresolved{ID: "U3", Index: "X1", Kind: semantic.OtherUnresolved, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N9"}}, Note: "x"}, semantic.ErrNotFound},
		"of no kind":          {semantic.RaiseUnresolved{ID: "U3", Index: "X1", Kind: "worry", Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}}, Note: "x"}, semantic.ErrInvalid},
		"settled twice":       {semantic.SettleUnresolved{ID: "U2", State: semantic.ItemResolved, Basis: "x"}, semantic.ErrState},
		"settled with no why": {semantic.SettleUnresolved{ID: "U1", State: semantic.ItemResolved}, semantic.ErrInvalid},
		"settled as open":     {semantic.SettleUnresolved{ID: "U1", State: semantic.ItemOpen, Basis: "x"}, semantic.ErrInvalid},
		"raised by a worker":  {semantic.RaiseUnresolved{ID: "U3", Index: "X1", Kind: semantic.OtherUnresolved, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}}, Note: "x"}, semantic.ErrForbidden},
	} {
		caller := agents
		if name == "raised by a worker" {
			caller = worker1
		}
		if err := try(t, rt, caller, c.op); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// TestWhatAnIndexRestsOnStaysWhileItDoes: a concept an index covers, and an
// index with items left open, are not invalidated under it; settled, they
// are.
func TestWhatAnIndexRestsOnStaysWhileItDoes(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, agents, semantic.RaiseUnresolved{ID: "U1", Index: "X3", Kind: semantic.WeakEvidence, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N2"}}, Note: "one payment count, no evidence"})
	if err := try(t, rt, person, semantic.Invalidate{Kind: semantic.KindConcept, ID: "C-merchant", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("a concept X1 covers invalidated: %v", err)
	}
	if err := try(t, rt, person, semantic.Invalidate{Kind: semantic.KindIndex, ID: "X3", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("X3, with an item open, invalidated: %v", err)
	}
	apply(t, rt, agents, semantic.SettleUnresolved{ID: "U1", State: semantic.ItemResolved, Basis: "evidence linked"})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindIndex, ID: "X3", Reason: "merged into X1"})
}

// TestAnIndexAsItWasIsReadAtItsVersion: a snapshot reads an index and its
// open items as they were at its version.
func TestAnIndexAsItWasIsReadAtItsVersion(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, agents, semantic.RaiseUnresolved{ID: "U1", Index: "X1", Kind: semantic.UnclassifiedNodes, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N2"}}, Note: "no concept"})
	raised := current(t, rt)
	apply(t, rt, agents, semantic.MoveIndex{Index: "X2", Parent: "X3"},
		semantic.SettleUnresolved{ID: "U1", State: semantic.ItemResolved, Basis: "classified"})
	must(t, rt.At(ctx, raised, func(snap runtime.Snapshot) error {
		x2, err := snap.Index("X2")
		if err != nil {
			return err
		}
		u1, err := snap.Unresolved("U1")
		if err == nil && (x2.Parent != "X1" || u1.State != semantic.ItemOpen) {
			t.Errorf("at version %d: X2 %+v, U1 %+v", raised, x2, u1)
		}
		return err
	}))
}

// TestAnIndexsVersionFollowsItsStateOfOrganization: the version an index's
// state last changed at moves when an item of it is raised or settled, an
// index moves under or out of it, or a node it organizes changes.
func TestAnIndexsVersionFollowsItsStateOfOrganization(t *testing.T) {
	rt := indexed(t)
	for _, c := range []struct {
		name string
		op   semantic.Op
	}{
		{"an item raised", semantic.RaiseUnresolved{ID: "U1", Index: "X2", Kind: semantic.OtherUnresolved, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}}, Note: "x"}},
		{"an item settled", semantic.SettleUnresolved{ID: "U1", State: semantic.ItemDismissed, Basis: "nothing to do"}},
		{"a node organized", semantic.ClassifyNode{Node: "N2", Concept: "C-merchant"}},
		{"an index moved out", semantic.MoveIndex{Index: "X2", Parent: "X3"}},
		{"an index moved under", semantic.MoveIndex{Index: "X3", Parent: "X1"}},
	} {
		apply(t, rt, agents, c.op)
		if v := indexState(t, rt, "X1").Version; v != current(t, rt) {
			t.Errorf("X1 after %s: at version %d, want %d", c.name, v, current(t, rt))
		}
	}
}

// TestWhatAnOpenItemIsAboutStaysWhileItIsOpen: an object an open item is
// about is not invalidated under it; settled, it is.
func TestWhatAnOpenItemIsAboutStaysWhileItIsOpen(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "a payment count", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.RaiseUnresolved{ID: "U1", Index: "X3", Kind: semantic.WeakEvidence, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N9"}}, Note: "no evidence"})
	if err := try(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N9", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N9, an open item about it, invalidated: %v", err)
	}
	apply(t, rt, agents, semantic.SettleUnresolved{ID: "U1", State: semantic.ItemDismissed, Basis: "N9 is to go"})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N9", Reason: "not a fact"})
	// What an open item is about is not what depends on it.
	apply(t, rt, agents, semantic.RaiseUnresolved{ID: "U2", Index: "X1", Kind: semantic.OtherUnresolved, Subjects: []semantic.Subject{{Kind: semantic.KindConcept, ID: "C-merchant"}}, Note: "too wide"})
	im, err := rt.Impact(ctx, []runtime.Ref{{Kind: semantic.KindConcept, ID: "C-merchant"}})
	must(t, err)
	for _, a := range im.Affected {
		if a.Kind == semantic.KindUnresolved {
			t.Errorf("impact of C-merchant: %+v", im.Affected)
		}
	}
}

// TestAMergedNodeIsInEffectAsItsCanonical: an open item about a node merged
// into another keeps that one from being invalidated; invalidated, the
// merged node is no longer in effect for an item to be about.
func TestAMergedNodeIsInEffectAsItsCanonical(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, agents,
		semantic.AddNode{ID: "N7", Domain: "D-pay", Kind: semantic.Fact, Statement: "55139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "55,139 payments", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.MergeNodes{Into: "N7", Nodes: []string{"N8"}},
		semantic.RaiseUnresolved{ID: "U1", Index: "X3", Kind: semantic.WeakEvidence, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N8"}}, Note: "one count only"})
	if err := try(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N7", Reason: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("N7 invalidated, an item open about N8, merged into it: %v", err)
	}
	apply(t, rt, agents, semantic.SettleUnresolved{ID: "U1", State: semantic.ItemDismissed, Basis: "N7 is to go"})
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindNode, ID: "N7", Reason: "not a fact"})
	if err := try(t, rt, agents, semantic.RaiseUnresolved{ID: "U2", Index: "X3", Kind: semantic.WeakEvidence, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N8"}}, Note: "x"}); !errors.Is(err, semantic.ErrState) {
		t.Errorf("an item about N8, merged into N7, invalidated: %v", err)
	}
}

// TestAnInvalidatedIndexHasNoStateOfOrganization: an invalidated index
// organizes nothing any longer, and is told as such.
func TestAnInvalidatedIndexHasNoStateOfOrganization(t *testing.T) {
	rt := indexed(t)
	apply(t, rt, person, semantic.Invalidate{Kind: semantic.KindIndex, ID: "X3", Reason: "not needed"})
	if _, err := rt.IndexState(ctx, "X3"); !errors.Is(err, semantic.ErrState) {
		t.Errorf("the state of X3, invalidated: %v", err)
	}
}
