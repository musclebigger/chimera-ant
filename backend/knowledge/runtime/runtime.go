package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"knowledge/production"
	"knowledge/semantic"
)

// Runtime is Knowledge Runtime over a store. It has two ways in to write:
// WriteWork for a Worker's accepted work, to the knowledge production layer,
// and Apply for a batch of operations on the semantic layer, at once or not
// at all. There is no other: no object is created, changed or deleted on its
// own, and none is ever deleted.
type Runtime struct {
	store Store
	// Now tells the time; nil means time.Now.
	Now func() time.Time
}

// New returns Knowledge Runtime over store.
func New(store Store) *Runtime { return &Runtime{store: store} }

// Close closes the store.
func (rt *Runtime) Close() error { return rt.store.Close() }

func (rt *Runtime) stamp(caller semantic.Caller) semantic.Stamp {
	now := time.Now
	if rt.Now != nil {
		now = rt.Now
	}
	return semantic.Stamp{By: caller, At: now().UTC()}
}

// WriteWork writes to the knowledge production layer what caller, a Worker
// group, produced for task, that acceptance shows Task Agents accepted. It is
// written to the Worker's own place, once: work is never changed.
func (rt *Runtime) WriteWork(ctx context.Context, caller semantic.Caller, id, task string, candidates []production.Candidate, acceptance production.Acceptance) error {
	w, err := production.NewWork(id, task, candidates, acceptance, rt.stamp(caller))
	if err != nil {
		return err
	}
	return rt.store.Update(ctx, func(tx Tx) error { return tx.Insert(w) })
}

// Apply applies ops, in order, to the semantic layer on behalf of caller:
// each op is checked against what the ones before it made, and they all take
// effect together, or, if one fails its checks, none does. Checked are who
// may perform each op, the fields, that what it refers to exists, and that
// the objects' states allow it; the error says which op failed and why.
//
// Changes of the semantic layer go through here only; #18 records them as
// change requests and their actual diff, and #11 makes each batch a
// version.
func (rt *Runtime) Apply(ctx context.Context, caller semantic.Caller, ops []semantic.Op) error {
	if len(ops) == 0 {
		return fmt.Errorf("%w: no operation to apply", semantic.ErrInvalid)
	}
	for i, op := range ops {
		if err := semantic.Permit(caller, op); err != nil {
			return fmt.Errorf("op %d: %w", i+1, err)
		}
	}
	at := rt.stamp(caller)
	return rt.store.Update(ctx, func(tx Tx) error {
		for i, op := range ops {
			if err := apply(tx, op, at); err != nil {
				return fmt.Errorf("op %d (%s): %w", i+1, op.Verb(), err)
			}
		}
		return nil
	})
}

func apply(tx Tx, op semantic.Op, at semantic.Stamp) error {
	switch op := op.(type) {
	case semantic.CreateDomain:
		d, err := semantic.NewDomain(op.ID, op.Name, op.Description, at)
		if err != nil {
			return err
		}
		return tx.Insert(d)
	case semantic.DefineConcept:
		d, err := tx.Domain(op.Domain)
		if err != nil {
			return err
		}
		c, err := semantic.NewConcept(op.ID, d, op.Name, op.Definition, at)
		if err != nil {
			return err
		}
		return tx.Insert(c)
	case semantic.DefineRelationType:
		t, err := semantic.NewRelationType(op.ID, op.Name, op.Definition, at)
		if err != nil {
			return err
		}
		return tx.Insert(t)
	case semantic.AddNode:
		d, err := tx.Domain(op.Domain)
		if err != nil {
			return err
		}
		for _, s := range op.Sources {
			if _, err := candidate(tx, s); err != nil {
				return err
			}
		}
		var from []*semantic.Node
		for _, id := range op.DerivedFrom {
			n, err := tx.Node(id)
			if err != nil {
				return err
			}
			from = append(from, n)
		}
		n, err := semantic.NewNode(op.ID, d, op.Kind, op.Statement, op.Sources, from, at)
		if err != nil {
			return err
		}
		return tx.Insert(n)
	case semantic.ClassifyNode:
		n, err := tx.Node(op.Node)
		if err != nil {
			return err
		}
		c, err := tx.Concept(op.Concept)
		if err != nil {
			return err
		}
		if err := n.Classify(c, at); err != nil {
			return err
		}
		return tx.Save(n)
	case semantic.MergeNodes:
		if len(op.Nodes) == 0 {
			return fmt.Errorf("%w: nothing to merge into %s", semantic.ErrInvalid, op.Into)
		}
		into, err := tx.Node(op.Into)
		if err != nil {
			return err
		}
		for _, id := range op.Nodes {
			n, err := tx.Node(id)
			if err != nil {
				return err
			}
			if err := n.MergeInto(into, at); err != nil {
				return err
			}
			if err := tx.Save(n); err != nil {
				return err
			}
			// The indexes organizing the node organize the canonical node
			// instead; if one cannot, the merge fails, whole.
			refs, err := tx.Referrers(semantic.KindNode, n.ID)
			if err != nil {
				return err
			}
			for _, r := range refs {
				if r.Kind != semantic.KindIndex {
					continue
				}
				x, err := tx.Index(r.ID)
				if err != nil {
					return err
				}
				if err := x.ReplaceNode(n.ID, into, at); err != nil {
					return fmt.Errorf("merging node %s: %w", n.ID, err)
				}
				if err := tx.Save(x); err != nil {
					return err
				}
			}
		}
		return nil
	case semantic.Relate:
		t, err := tx.RelationType(op.Type)
		if err != nil {
			return err
		}
		from, err := tx.Node(op.From)
		if err != nil {
			return err
		}
		to, err := tx.Node(op.To)
		if err != nil {
			return err
		}
		r, err := semantic.NewRelation(op.ID, t, from, to, op.Basis, at)
		if err != nil {
			return err
		}
		return tx.Insert(r)
	case semantic.AttachEvidence:
		if (op.Node == "") == (op.Relation == "") {
			return fmt.Errorf("%w: evidence is attached to a node or to a relation", semantic.ErrInvalid)
		}
		var node *semantic.Node
		var relation *semantic.Relation
		var err error
		if op.Node != "" {
			if node, err = tx.Node(op.Node); err != nil {
				return err
			}
		}
		if op.Relation != "" {
			if relation, err = tx.Relation(op.Relation); err != nil {
				return err
			}
		}
		c, err := candidate(tx, op.Source)
		if err != nil {
			return err
		}
		// Evidence is a field the candidate rests on, of the version and,
		// unless said, at the place the work records for it.
		i := slices.IndexFunc(c.Fields, func(f production.Field) bool { return f.Source == op.Field.Source && f.Name == op.Field.Name })
		if i < 0 {
			return fmt.Errorf("%w: candidate %s of work %s rests on no field %s.%s", semantic.ErrNotFound,
				op.Source.Candidate, op.Source.Work, op.Field.Source, op.Field.Name)
		}
		f := c.Fields[i]
		e, err := semantic.NewEvidence(op.ID, node, relation, op.Source, op.Field, cmp.Or(op.Location, f.Locator), op.Quote, op.Hash, f.Version, at)
		if err != nil {
			return err
		}
		return tx.Insert(e)
	case semantic.CreateIndex:
		d, err := tx.Domain(op.Domain)
		if err != nil {
			return err
		}
		var parent *semantic.Index
		if op.Parent != "" {
			if parent, err = tx.Index(op.Parent); err != nil {
				return err
			}
		}
		x, err := semantic.NewIndex(op.ID, d, parent, op.Scope, at)
		if err != nil {
			return err
		}
		return tx.Insert(x)
	case semantic.SetIndexNodes:
		x, err := tx.Index(op.Index)
		if err != nil {
			return err
		}
		var nodes []*semantic.Node
		for _, id := range op.Nodes {
			n, err := tx.Node(id)
			if err != nil {
				return err
			}
			nodes = append(nodes, n)
		}
		if err := x.SetNodes(nodes, at); err != nil {
			return err
		}
		return tx.Save(x)
	case semantic.Invalidate:
		return invalidate(tx, op, at)
	}
	return fmt.Errorf("%w: unknown operation %T", semantic.ErrInvalid, op)
}

// invalidate invalidates an object, unless live objects still refer to it.
func invalidate(tx Tx, op semantic.Invalidate, at semantic.Stamp) error {
	type invalidator interface {
		Invalidate(semantic.Invalidation) error
	}
	var obj invalidator
	var err error
	switch op.Kind {
	case semantic.KindDomain:
		obj, err = tx.Domain(op.ID)
	case semantic.KindConcept:
		obj, err = tx.Concept(op.ID)
	case semantic.KindRelationType:
		obj, err = tx.RelationType(op.ID)
	case semantic.KindNode:
		obj, err = tx.Node(op.ID)
	case semantic.KindRelation:
		obj, err = tx.Relation(op.ID)
	case semantic.KindEvidence:
		obj, err = tx.Evidence(op.ID)
	case semantic.KindIndex:
		obj, err = tx.Index(op.ID)
	default:
		return fmt.Errorf("%w: unknown kind %q", semantic.ErrInvalid, op.Kind)
	}
	if err != nil {
		return err
	}
	refs, err := tx.Referrers(op.Kind, op.ID)
	if err != nil {
		return err
	}
	if len(refs) > 0 {
		var names []string
		for _, r := range refs {
			names = append(names, string(r.Kind)+" "+r.ID)
		}
		return fmt.Errorf("%w: %s %s is still referred to by %s", semantic.ErrState, op.Kind, op.ID, strings.Join(names, ", "))
	}
	if err := obj.Invalidate(semantic.Invalidation{Stamp: at, Reason: op.Reason}); err != nil {
		return err
	}
	return tx.Save(obj)
}

// candidate returns the candidate a source names.
func candidate(r Reader, s semantic.Source) (production.Candidate, error) {
	w, err := r.Work(s.Work)
	if err != nil {
		return production.Candidate{}, err
	}
	c, ok := w.Candidate(s.Candidate)
	if !ok {
		return production.Candidate{}, fmt.Errorf("%w: work %s has no candidate %s", semantic.ErrNotFound, s.Work, s.Candidate)
	}
	return c, nil
}

// View runs f on a consistent view of Knowledge Runtime's objects.
func (rt *Runtime) View(ctx context.Context, f func(Reader) error) error {
	return rt.store.View(ctx, f)
}

// Trace is where a node comes from: the candidates and the fields of the
// knowledge production layer it rests on, its own and those of the nodes
// merged into it, the nodes a synthesis is drawn from, and the evidence
// attached to all of them.
type Trace struct {
	Node *semantic.Node
	// Merged are the nodes merged into the node, at any depth.
	Merged []*semantic.Node
	// Sources are the candidates the node and the nodes merged into it come
	// from, each once.
	Sources []TracedSource
	// DerivedFrom are the traces of the nodes a synthesis is drawn from.
	DerivedFrom []Trace
	// Evidence is attached to the node and to the nodes merged into it.
	Evidence []*semantic.Evidence
}

// TracedSource is a candidate a node comes from, with the work it is in.
type TracedSource struct {
	Work      string
	Worker    string
	Task      string
	Candidate production.Candidate
}

// Trace traces the node with the given ID back to the knowledge production
// layer.
func (rt *Runtime) Trace(ctx context.Context, node string) (Trace, error) {
	var t Trace
	err := rt.store.View(ctx, func(r Reader) error {
		var err error
		t, err = trace(r, node, map[string]bool{})
		return err
	})
	return t, err
}

func trace(r Reader, id string, seen map[string]bool) (Trace, error) {
	if seen[id] {
		return Trace{}, fmt.Errorf("%w: node %s derives from itself", semantic.ErrState, id)
	}
	seen[id] = true
	defer delete(seen, id)
	n, err := r.Node(id)
	if err != nil {
		return Trace{}, err
	}
	t := Trace{Node: n}
	nodes := []*semantic.Node{n}
	for queue := []string{id}; len(queue) > 0; queue = queue[1:] {
		merged, err := r.MergedInto(queue[0])
		if err != nil {
			return Trace{}, err
		}
		for _, m := range merged {
			t.Merged = append(t.Merged, m)
			nodes = append(nodes, m)
			queue = append(queue, m.ID)
		}
	}
	for _, n := range nodes {
		for _, s := range n.Sources {
			if slices.ContainsFunc(t.Sources, func(ts TracedSource) bool { return ts.Work == s.Work && ts.Candidate.ID == s.Candidate }) {
				continue
			}
			w, err := r.Work(s.Work)
			if err != nil {
				return Trace{}, err
			}
			c, ok := w.Candidate(s.Candidate)
			if !ok {
				return Trace{}, fmt.Errorf("%w: work %s has no candidate %s", semantic.ErrNotFound, s.Work, s.Candidate)
			}
			t.Sources = append(t.Sources, TracedSource{Work: w.ID, Worker: w.Worker, Task: w.Task, Candidate: c})
		}
		ev, err := r.EvidenceOf(semantic.KindNode, n.ID)
		if err != nil {
			return Trace{}, err
		}
		t.Evidence = append(t.Evidence, ev...)
	}
	for _, d := range n.DerivedFrom {
		dt, err := trace(r, d, seen)
		if err != nil {
			return Trace{}, err
		}
		t.DerivedFrom = append(t.DerivedFrom, dt)
	}
	return t, nil
}

// IsNotFound reports whether err is for an object that does not exist.
func IsNotFound(err error) bool { return errors.Is(err, semantic.ErrNotFound) }
