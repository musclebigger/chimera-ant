package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"knowledge/semantic"
)

// The state of organization of the semantic indexes (#4). The Semantic
// Agents decide how indexes are organized; Knowledge Runtime checks and keeps
// what they decide, and tells the state of an index as it is: what the
// recursive organization (#8) reads, and the Task Agents and Knowledge Control
// Plane look at.

// IndexState is an index as it stands: the version its state of
// organization last changed at, the indexes under it, what it leaves open,
// and the statistics of the part of its domain it organizes.
type IndexState struct {
	Index    *semantic.Index
	Version  Version
	Children []string
	Open     []*semantic.Unresolved
	Stats    IndexStats
}

// IndexStats counts what an index and the indexes under it organize, each
// object once however many of them refer to it: the nodes, those of them
// unclassified, and the items left open.
type IndexStats struct {
	Nodes        int
	Unclassified int
	Open         int
}

// IndexState returns the state of the index with id, as the semantic layer
// is now.
func (rt *Runtime) IndexState(ctx context.Context, id string) (IndexState, error) {
	var st IndexState
	err := rt.store.View(ctx, func(r Reader) error {
		var err error
		st, err = indexState(r, id)
		return err
	})
	return st, err
}

func indexState(r Reader, id string) (IndexState, error) {
	x, err := r.Index(id)
	if err != nil {
		return IndexState{}, err
	}
	if !x.Live() {
		return IndexState{}, fmt.Errorf("%w: index %s is invalidated: it organizes nothing any longer", semantic.ErrState, id)
	}
	st := IndexState{Index: x}
	tree := map[string]bool{}
	var items []Ref
	nodes := map[string]bool{}
	for queue := []*semantic.Index{x}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		tree[at.ID] = true
		for _, n := range at.Nodes {
			nodes[n] = true
		}
		of, err := r.UnresolvedOf(at.ID)
		if err != nil {
			return IndexState{}, err
		}
		for _, u := range of {
			items = append(items, Ref{semantic.KindUnresolved, u.ID})
			if u.State != semantic.ItemOpen {
				continue
			}
			st.Stats.Open++
			if at == x {
				st.Open = append(st.Open, u)
			}
		}
		refs, err := r.Referrers(semantic.KindIndex, at.ID)
		if err != nil {
			return IndexState{}, err
		}
		for _, c := range refs {
			if c.Kind != semantic.KindIndex {
				continue
			}
			if at == x {
				st.Children = append(st.Children, c.ID)
			}
			child, err := r.Index(c.ID)
			if err != nil {
				return IndexState{}, err
			}
			queue = append(queue, child)
		}
	}
	st.Stats.Nodes = len(nodes)
	for n := range nodes {
		node, err := r.Node(n)
		if err != nil {
			return IndexState{}, err
		}
		if node.State == semantic.Unclassified {
			st.Stats.Unclassified++
		}
		items = append(items, Ref{semantic.KindNode, n})
	}
	st.Version, err = organizedAt(r, tree, items)
	return st, err
}

// organizedAt returns the version the state of organization of the indexes
// of tree last changed at: a change of one of them, of an index moved under
// or out of one of them, or of the items they leave open or the nodes they
// organize, refs.
func organizedAt(r Reader, tree map[string]bool, refs []Ref) (Version, error) {
	var at Version
	indexes, err := r.Changes(ChangeFilter{Kind: semantic.KindIndex})
	if err != nil {
		return 0, err
	}
	for _, c := range indexes {
		var before, after struct{ Parent string }
		if c.Before != nil {
			if err := json.Unmarshal(c.Before, &before); err != nil {
				return 0, err
			}
		}
		if err := json.Unmarshal(c.After, &after); err != nil {
			return 0, err
		}
		if tree[c.Object] || tree[before.Parent] || tree[after.Parent] {
			at = max(at, c.Version)
		}
	}
	for _, ref := range refs {
		changes, err := r.Changes(ChangeFilter{Kind: ref.Kind, Object: ref.ID})
		if err != nil {
			return 0, err
		}
		if len(changes) > 0 {
			at = max(at, changes[len(changes)-1].Version)
		}
	}
	return at, nil
}

// moveIndex puts an index under another, or makes it a root: never under
// itself or an index under it, so that indexes stay trees.
func moveIndex(tx Tx, op semantic.MoveIndex, at semantic.Stamp) error {
	x, err := tx.Index(op.Index)
	if err != nil {
		return err
	}
	var parent *semantic.Index
	if op.Parent != "" {
		if parent, err = tx.Index(op.Parent); err != nil {
			return err
		}
		for p := parent; ; {
			if p.ID == x.ID {
				return fmt.Errorf("%w: index %s is under index %s: moving it there would go round", semantic.ErrInvalid, parent.ID, x.ID)
			}
			if p.Parent == "" {
				break
			}
			if p, err = tx.Index(p.Parent); err != nil {
				return err
			}
		}
	}
	if err := x.Move(parent, at); err != nil {
		return err
	}
	return tx.Save(x)
}

// raise records what an index leaves to organize later, about objects in
// effect.
func raise(tx Tx, op semantic.RaiseUnresolved, at semantic.Stamp) error {
	x, err := tx.Index(op.Index)
	if err != nil {
		return err
	}
	for _, s := range op.Subjects {
		if !slices.Contains(subjectKinds, s.Kind) {
			return fmt.Errorf("%w: an open item is about concepts, nodes, relations, evidence, indexes or rules, not %q", semantic.ErrInvalid, s.Kind)
		}
		in, err := inEffect(tx, Ref{s.Kind, s.ID})
		if err != nil {
			return err
		}
		if !in {
			return fmt.Errorf("%w: %s %s is no longer in effect", semantic.ErrState, s.Kind, s.ID)
		}
	}
	u, err := semantic.NewUnresolved(op.ID, x, op.Kind, op.Subjects, op.Note, at)
	if err != nil {
		return err
	}
	return tx.Insert(u)
}

// inEffect reports whether an object is in effect for an open item to be
// about: a node merged into another is, as long as that one is, down the
// chain.
func inEffect(r Reader, ref Ref) (bool, error) {
	in, itself, err := standing(r, ref)
	if err != nil || !in || itself {
		return in, err
	}
	n, err := r.Node(ref.ID)
	if err != nil {
		return false, err
	}
	return inEffect(r, Ref{semantic.KindNode, n.MergedInto})
}

// subjectKinds are the kinds of objects an open item may be about.
var subjectKinds = []semantic.ObjectKind{semantic.KindConcept, semantic.KindNode, semantic.KindRelation, semantic.KindEvidence, semantic.KindIndex, semantic.KindRule}

// conceptsOf returns the concepts with ids.
func conceptsOf(r Reader, ids []string) ([]*semantic.Concept, error) {
	var out []*semantic.Concept
	for _, id := range ids {
		c, err := r.Concept(id)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
