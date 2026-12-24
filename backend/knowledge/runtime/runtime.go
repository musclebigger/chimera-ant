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
// and Submit for a change request to the semantic layer, at once or not at
// all, recorded in the Semantic Change Log. There is no other: no object is
// created, changed or deleted on its own, and none is ever deleted.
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

// apply applies op: it checks the fields, that what op refers to exists and
// that the objects' states allow it.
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
		relations, err := relationTypesOf(tx, op.Relations)
		if err != nil {
			return err
		}
		c, err := semantic.NewConcept(op.ID, d, semantic.ConceptTerms{Name: op.Name, Definition: op.Definition, Scope: op.Scope,
			Source: op.Source, Aliases: op.Aliases, Attributes: op.Attributes, Relations: op.Relations}, relations, at)
		if err != nil {
			return err
		}
		return tx.Insert(c)
	case semantic.ReviseConcept:
		return reviseConcept(tx, op.Concept, semantic.ConceptTerms{Name: op.Name, Definition: op.Definition, Scope: op.Scope,
			Source: op.Source, Aliases: op.Aliases, Attributes: op.Attributes, Relations: op.Relations}, at)
	case semantic.ReuseConcept:
		return reuseConcept(tx, op, at)
	case semantic.Deprecate:
		return deprecate(tx, op, at)
	case semantic.DefineRelationType:
		t, err := semantic.NewRelationType(op.ID, op.Name, op.Definition, op.Propagates, op.Source, at)
		if err != nil {
			return err
		}
		return tx.Insert(t)
	case semantic.ReviseRelationType:
		return reviseRelationType(tx, op, at)
	case semantic.AddNode:
		d, err := tx.Domain(op.Domain)
		if err != nil {
			return err
		}
		for _, s := range op.Sources {
			_, err := candidate(tx, s)
			// A fact comes only of Work accepted: what none holds is asked
			// for, not added.
			if errors.Is(err, semantic.ErrNotFound) {
				return fmt.Errorf("%w; a node rests on candidates of accepted Work: what no Work holds, raise as an open item of weak evidence or of a conflict, for Task Agents to have it looked into", err)
			}
			if err != nil {
				return err
			}
		}
		var from []*semantic.Node
		ok := map[string]bool{}
		for _, id := range op.DerivedFrom {
			n, err := tx.Node(id)
			if err != nil {
				return err
			}
			if err := grounded(tx, id, map[string]bool{}, ok); err != nil {
				return err
			}
			from = append(from, n)
		}
		n, err := semantic.NewNode(op.ID, d, op.Kind, op.Statement, op.Sources, from, at)
		if err != nil {
			return err
		}
		if err := tx.Insert(n); err != nil {
			return err
		}
		return depend(tx, Ref{semantic.KindNode, n.ID}, nodeRefs(n.DerivedFrom), at)
	case semantic.ClassifyNode:
		n, err := tx.Node(op.Node)
		if err != nil {
			return err
		}
		c, err := tx.Concept(op.Concept)
		if err != nil {
			return err
		}
		if err := keepsTo(tx, n, c); err != nil {
			return err
		}
		if err := n.Classify(c, at); err != nil {
			return err
		}
		return tx.Save(n)
	case semantic.VerifyNode:
		n, err := tx.Node(op.Node)
		if err != nil {
			return err
		}
		if err := n.Verify(op.Verification, at); err != nil {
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
				organized := slices.Contains(x.Nodes, into.ID)
				if err := x.ReplaceNode(n.ID, into, at); err != nil {
					return fmt.Errorf("merging node %s: %w", n.ID, err)
				}
				if err := tx.Save(x); err != nil {
					return err
				}
				if !organized {
					if err := depend(tx, r, nodeRefs([]string{into.ID}), at); err != nil {
						return err
					}
				}
			}
			if err := depend(tx, Ref{semantic.KindNode, into.ID}, nodeRefs([]string{n.ID}), at); err != nil {
				return err
			}
			if err := retire(tx, Ref{semantic.KindNode, n.ID}, at); err != nil {
				return err
			}
		}
		return nil
	case semantic.UnmergeNode:
		return unmerge(tx, op, at)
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
		// A member of a concept takes part in the relation types the concept
		// says, if it says any.
		for _, end := range []*semantic.Node{from, to} {
			if end.Concept == "" {
				continue
			}
			c, err := tx.Concept(end.Concept)
			if err != nil {
				return err
			}
			if err := c.Allows(t); err != nil {
				return fmt.Errorf("node %s: %w", end.ID, err)
			}
		}
		// A relation rests on its ends, which trace to the work they come
		// from; evidence linked to it is more.
		ok := map[string]bool{}
		for _, end := range []string{op.From, op.To} {
			if err := grounded(tx, end, map[string]bool{}, ok); err != nil {
				return err
			}
		}
		r, err := semantic.NewRelation(op.ID, t, from, to, op.Basis, at)
		if err != nil {
			return err
		}
		if err := tx.Insert(r); err != nil {
			return err
		}
		return depend(tx, Ref{semantic.KindRelation, r.ID}, nodeRefs([]string{r.From, r.To}), at)
	case semantic.RecordEvidence:
		f, err := field(tx, op.Source, op.Field)
		if err != nil {
			return err
		}
		// Evidence is a field the candidate rests on, of the type and the
		// version and, unless said, at the place the work records for it.
		// Work written before fields had types read databases only.
		e, err := semantic.NewEvidence(op.ID, op.Source, op.Field, cmp.Or(f.Type, semantic.Database), cmp.Or(op.Location, f.Locator),
			op.Quote, op.Hash, f.Version, at)
		if err != nil {
			return err
		}
		// Its source may have been said to be of another version already.
		switch d, err := tx.DataSource(op.Field.Source); {
		case err == nil:
			d.Settle(e)
		case !IsNotFound(err):
			return err
		}
		return tx.Insert(e)
	case semantic.LinkEvidence:
		return link(tx, op, at)
	case semantic.ReviewEvidence:
		e, err := tx.Evidence(op.Evidence)
		if err != nil {
			return err
		}
		if err := e.Review(op.Validity); err != nil {
			return err
		}
		return tx.Save(e)
	case semantic.UpdateSource:
		return updateSource(tx, op, at)
	case semantic.ResolveRecheck:
		r, err := tx.Recheck(semantic.RecheckID(op.Kind, op.Object))
		if err != nil {
			return err
		}
		fallen, err := fallen(tx, Ref{op.Kind, op.Object})
		if err != nil {
			return err
		}
		// What is found to hold keeps to the ontology as it is now.
		if op.Outcome != semantic.Invalid {
			if err := conforms(tx, Ref{op.Kind, op.Object}); err != nil {
				return err
			}
		}
		if err := r.Resolve(op.Outcome, fallen, at); err != nil {
			return err
		}
		return tx.Save(r)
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
		concepts, err := conceptsOf(tx, op.Concepts)
		if err != nil {
			return err
		}
		x, err := semantic.NewIndex(op.ID, d, parent, op.Scope, concepts, at)
		if err != nil {
			return err
		}
		return tx.Insert(x)
	case semantic.MoveIndex:
		return moveIndex(tx, op, at)
	case semantic.ScopeIndex:
		x, err := tx.Index(op.Index)
		if err != nil {
			return err
		}
		concepts, err := conceptsOf(tx, op.Concepts)
		if err != nil {
			return err
		}
		if err := x.Rescope(op.Scope, concepts, at); err != nil {
			return err
		}
		return tx.Save(x)
	case semantic.RaiseUnresolved:
		return raise(tx, op, at)
	case semantic.SettleUnresolved:
		u, err := tx.Unresolved(op.ID)
		if err != nil {
			return err
		}
		if err := u.Settle(op.State, op.Basis, at); err != nil {
			return err
		}
		return tx.Save(u)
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
		was := x.Nodes
		if err := x.SetNodes(nodes, at); err != nil {
			return err
		}
		if err := tx.Save(x); err != nil {
			return err
		}
		var added []string
		for _, id := range x.Nodes {
			if !slices.Contains(was, id) {
				added = append(added, id)
			}
		}
		return depend(tx, Ref{semantic.KindIndex, x.ID}, nodeRefs(added), at)
	case semantic.SetRule:
		return setRule(tx, op, at)
	case semantic.RevokeRule:
		r, err := tx.Rule(op.ID)
		if err != nil {
			return err
		}
		if err := r.Revoke(op.Reason, at); err != nil {
			return err
		}
		return tx.Save(r)
	case semantic.Invalidate:
		return invalidate(tx, op, at)
	}
	return fmt.Errorf("%w: unknown operation %T", semantic.ErrInvalid, op)
}

// invalidate invalidates an object, unless live objects still refer to it.
func invalidate(tx Tx, op semantic.Invalidate, at semantic.Stamp) error {
	loaded, err := load(tx, Ref{op.Kind, op.ID})
	if err != nil {
		return err
	}
	obj, ok := loaded.(interface {
		Invalidate(semantic.Invalidation) error
	})
	if !ok {
		return fmt.Errorf("%w: a %s cannot be invalidated", semantic.ErrInvalid, op.Kind)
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
	if err := tx.Save(obj); err != nil {
		return err
	}
	if rel, ok := obj.(*semantic.Relation); ok {
		if err := unrelated(tx, rel, at); err != nil {
			return err
		}
	}
	return retire(tx, Ref{op.Kind, op.ID}, at)
}

// link links evidence to a node or a relation, once: the same evidence linked
// to the same object again is refused, whatever its stance.
func link(tx Tx, op semantic.LinkEvidence, at semantic.Stamp) error {
	e, err := tx.Evidence(op.Evidence)
	if err != nil {
		return err
	}
	var node *semantic.Node
	var relation *semantic.Relation
	kind, target := semantic.KindNode, op.Node
	switch {
	case (op.Node == "") == (op.Relation == ""):
		return fmt.Errorf("%w: evidence is linked to a node or to a relation", semantic.ErrInvalid)
	case op.Node != "":
		node, err = tx.Node(op.Node)
	default:
		kind, target = semantic.KindRelation, op.Relation
		relation, err = tx.Relation(op.Relation)
	}
	if err != nil {
		return err
	}
	links, err := tx.LinksOf(kind, target)
	if err != nil {
		return err
	}
	for _, l := range links {
		if l.Evidence == e.ID && l.Live() {
			return fmt.Errorf("%w: evidence %s is linked to %s %s already, by %s", semantic.ErrExists, e.ID, kind, target, l.ID)
		}
	}
	l, err := semantic.NewEvidenceLink(op.ID, e, node, relation, op.Stance, op.Degree, at)
	if err != nil {
		return err
	}
	if err := tx.Insert(l); err != nil {
		return err
	}
	return depend(tx, Ref{kind, target}, []Ref{{semantic.KindEvidence, e.ID}}, at)
}

// nodeRefs are the references to the nodes with ids.
func nodeRefs(ids []string) []Ref {
	refs := make([]Ref, len(ids))
	for i, id := range ids {
		refs[i] = Ref{semantic.KindNode, id}
	}
	return refs
}

// grounded checks that a node rests, directly or through the nodes it is
// drawn from, on work of the knowledge production layer: a reference to
// nothing, or a chain going round, is no ground. Seen are the nodes on the way
// to it, and ok those found grounded, which are not checked again.
func grounded(r Reader, id string, seen, ok map[string]bool) error {
	if ok[id] {
		return nil
	}
	if seen[id] {
		return fmt.Errorf("%w: node %s rests on itself", semantic.ErrInvalid, id)
	}
	seen[id] = true
	defer delete(seen, id)
	n, err := r.Node(id)
	if err != nil {
		return err
	}
	if len(n.Sources) == 0 && len(n.DerivedFrom) == 0 {
		return fmt.Errorf("%w: node %s rests on nothing", semantic.ErrInvalid, id)
	}
	for _, s := range n.Sources {
		if _, err := candidate(r, s); err != nil {
			return err
		}
	}
	for _, d := range n.DerivedFrom {
		if err := grounded(r, d, seen, ok); err != nil {
			return err
		}
	}
	ok[id] = true
	return nil
}

// field returns the field a candidate rests on, as the work records it.
func field(r work, s semantic.Source, f semantic.Field) (production.Field, error) {
	c, err := candidate(r, s)
	if err != nil {
		return production.Field{}, err
	}
	i := slices.IndexFunc(c.Fields, func(g production.Field) bool { return g.Source == f.Source && g.Name == f.Name })
	if i < 0 {
		return production.Field{}, fmt.Errorf("%w: candidate %s of work %s rests on no field %s.%s", semantic.ErrNotFound,
			s.Candidate, s.Work, f.Source, f.Name)
	}
	return c.Fields[i], nil
}

// work is what reads work.
type work interface {
	Work(id string) (*production.Work, error)
}

// candidate returns the candidate a source names.
func candidate(r work, s semantic.Source) (production.Candidate, error) {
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
// merged into it, the nodes a synthesis is drawn from, and the evidence linked
// to all of them, with the fields of the work it was read from.
type Trace struct {
	Node *semantic.Node
	// Merged are the nodes merged into the node, at any depth.
	Merged []*semantic.Node
	// Sources are the candidates the node and the nodes merged into it come
	// from, each once.
	Sources []TracedSource
	// DerivedFrom are the traces of the nodes a synthesis is drawn from.
	DerivedFrom []Trace
	// Evidence is linked to the node and to the nodes merged into it.
	Evidence []TracedEvidence
}

// TracedEvidence is evidence linked to a node or a relation: the link, the
// evidence, and the field of the work it was read from, as the work records
// it.
type TracedEvidence struct {
	Link     *semantic.EvidenceLink
	Evidence *semantic.Evidence
	Field    production.Field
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
		t, err = trace(r, node, newTracing())
		return err
	})
	return t, err
}

// tracing is the state of one tracing: the nodes on the way to the one
// traced, to tell a chain going round, and the traces made, which nodes
// drawn from the same nodes share instead of making them again.
type tracing struct {
	seen map[string]bool
	done map[string]Trace
}

func newTracing() tracing { return tracing{seen: map[string]bool{}, done: map[string]Trace{}} }

// traced is what tracing reads: the current objects, or a snapshot.
type traced interface {
	work
	Node(id string) (*semantic.Node, error)
	Relation(id string) (*semantic.Relation, error)
	Evidence(id string) (*semantic.Evidence, error)
	MergedInto(node string) ([]*semantic.Node, error)
	LinksOf(kind semantic.ObjectKind, id string) ([]*semantic.EvidenceLink, error)
}

// tracedEvidence is the evidence linked to the object of kind with id.
func tracedEvidence(r traced, kind semantic.ObjectKind, id string) ([]TracedEvidence, error) {
	links, err := r.LinksOf(kind, id)
	if err != nil {
		return nil, err
	}
	var all []TracedEvidence
	for _, l := range links {
		e, err := r.Evidence(l.Evidence)
		if err != nil {
			return nil, err
		}
		f, err := field(r, e.Source, e.Field)
		if err != nil {
			return nil, err
		}
		all = append(all, TracedEvidence{Link: l, Evidence: e, Field: f})
	}
	return all, nil
}

func trace(r traced, id string, g tracing) (Trace, error) {
	if t, ok := g.done[id]; ok {
		return t, nil
	}
	if g.seen[id] {
		return Trace{}, fmt.Errorf("%w: node %s derives from itself", semantic.ErrState, id)
	}
	g.seen[id] = true
	defer delete(g.seen, id)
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
		ev, err := tracedEvidence(r, semantic.KindNode, n.ID)
		if err != nil {
			return Trace{}, err
		}
		t.Evidence = append(t.Evidence, ev...)
	}
	for _, d := range n.DerivedFrom {
		dt, err := trace(r, d, g)
		if err != nil {
			return Trace{}, err
		}
		t.DerivedFrom = append(t.DerivedFrom, dt)
	}
	g.done[id] = t
	return t, nil
}

// RelationTrace is where a relation comes from: the evidence linked to it, and
// the traces of its ends.
type RelationTrace struct {
	Relation *semantic.Relation
	Evidence []TracedEvidence
	From, To Trace
}

// TraceRelation traces the relation with the given ID back to the knowledge
// production layer.
func (rt *Runtime) TraceRelation(ctx context.Context, id string) (RelationTrace, error) {
	var t RelationTrace
	err := rt.store.View(ctx, func(r Reader) error {
		var err error
		t, err = traceRelation(r, id)
		return err
	})
	return t, err
}

func traceRelation(r traced, id string) (RelationTrace, error) {
	rel, err := r.Relation(id)
	if err != nil {
		return RelationTrace{}, err
	}
	t := RelationTrace{Relation: rel}
	if t.Evidence, err = tracedEvidence(r, semantic.KindRelation, id); err != nil {
		return RelationTrace{}, err
	}
	g := newTracing()
	if t.From, err = trace(r, rel.From, g); err != nil {
		return RelationTrace{}, err
	}
	if t.To, err = trace(r, rel.To, g); err != nil {
		return RelationTrace{}, err
	}
	return t, nil
}

// IsNotFound reports whether err is for an object that does not exist.
func IsNotFound(err error) bool { return errors.Is(err, semantic.ErrNotFound) }
