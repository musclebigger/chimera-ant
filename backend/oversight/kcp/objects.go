package kcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"knowledge/runtime"
	"knowledge/semantic"
)

// Browsing the semantic layer by its objects. Domains are what it is
// navigated by; the ontology's concepts and relation types, indexes, nodes,
// relations and evidence are found within a scope, narrowed step by step,
// never the whole knowledge graph at once.

// Item is an object as it is listed: its kind, ID, what it says in a line,
// its domain if it is of one, its state, and the object itself, as Knowledge
// Runtime keeps it.
type Item struct {
	Kind   semantic.ObjectKind
	ID     string
	Label  string
	Domain string `json:",omitempty"`
	State  string
	Object any
}

// Query selects objects of a kind at a version, Latest for the latest: within
// a domain, an index and the indexes under it, a concept, and saying Text in
// their ID or line, each if given. A scope that does not bear on the kind is
// refused, rather than left out.
type Query struct {
	Kind    semantic.ObjectKind
	Version runtime.Version
	Domain  string
	Index   string
	Concept string
	Text    string
}

// scopes are the scopes each kind listed can be narrowed by.
var scopes = map[semantic.ObjectKind][]string{
	semantic.KindDomain:       {"domain"},
	semantic.KindConcept:      {"domain", "index", "concept"},
	semantic.KindRelationType: {"concept"},
	semantic.KindIndex:        {"domain", "index", "concept"},
	semantic.KindNode:         {"domain", "index", "concept"},
	semantic.KindRelation:     {"domain", "index", "concept"},
	semantic.KindEvidence:     {"domain", "index", "concept"},
	semantic.KindRule:         {"domain", "concept"},
	semantic.KindUnresolved:   {"domain", "index"},
	semantic.KindRecheck:      {},
}

// Scopes returns the scopes each kind listed can be narrowed by: "domain",
// "index", "concept".
func Scopes() map[semantic.ObjectKind][]string {
	out := make(map[semantic.ObjectKind][]string, len(scopes))
	for kind, s := range scopes {
		out[kind] = slices.Clone(s)
	}
	return out
}

func (q Query) check() error {
	allowed, ok := scopes[q.Kind]
	if !ok {
		return fmt.Errorf("%w: objects of kind %q are not listed", ErrInvalid, q.Kind)
	}
	for name, given := range map[string]string{"domain": q.Domain, "index": q.Index, "concept": q.Concept} {
		if given != "" && !slices.Contains(allowed, name) {
			return fmt.Errorf("%w: objects of kind %s are not narrowed by %s", ErrInvalid, q.Kind, name)
		}
	}
	return nil
}

// Listing is the objects a query selects, at the version they were read at.
type Listing struct {
	Version runtime.Version
	Items   []Item
}

// Objects returns the objects q selects, in order.
func (p *Panel) Objects(ctx context.Context, q Query) (Listing, error) {
	if err := q.check(); err != nil {
		return Listing{}, err
	}
	var l Listing
	err := p.rt.At(ctx, q.Version, func(s runtime.Snapshot) error {
		l.Version = s.Version()
		in, err := newScope(s, q)
		if err != nil {
			return err
		}
		items, err := all(s, q.Kind)
		if err != nil {
			return err
		}
		text := strings.ToLower(q.Text)
		for _, it := range items {
			if text != "" && !strings.Contains(strings.ToLower(it.ID), text) && !strings.Contains(strings.ToLower(it.Label), text) {
				continue
			}
			ok, err := in.holds(it)
			if err != nil {
				return err
			}
			if ok {
				l.Items = append(l.Items, it)
			}
		}
		return nil
	})
	return l, err
}

// scope is where a query looks: a domain, the index named and those under
// it, with the nodes they organize, and a concept.
type scope struct {
	s       runtime.Snapshot
	domain  string
	concept string
	// indexes and nodes are nil when no index is named.
	indexes map[string]*semantic.Index
	nodes   map[string]bool
	cache   map[string]*semantic.Node
}

func newScope(s runtime.Snapshot, q Query) (*scope, error) {
	in := &scope{s: s, domain: q.Domain, concept: q.Concept, cache: map[string]*semantic.Node{}}
	if q.Index == "" {
		return in, nil
	}
	tree, err := subtree(s, q.Index)
	if err != nil {
		return nil, err
	}
	in.indexes, in.nodes = map[string]*semantic.Index{}, map[string]bool{}
	for _, x := range tree {
		in.indexes[x.ID] = x
		for _, n := range x.Nodes {
			in.nodes[n] = true
		}
	}
	return in, nil
}

// subtree returns the index with id and the live indexes under it, at any
// depth, the index first.
func subtree(s runtime.Snapshot, id string) ([]*semantic.Index, error) {
	root, err := s.Index(id)
	if err != nil {
		return nil, err
	}
	items, err := all(s, semantic.KindIndex)
	if err != nil {
		return nil, err
	}
	children := map[string][]*semantic.Index{}
	for _, it := range items {
		if x := it.Object.(*semantic.Index); x.Live() && x.Parent != "" {
			children[x.Parent] = append(children[x.Parent], x)
		}
	}
	tree := []*semantic.Index{root}
	for i := 0; i < len(tree); i++ {
		tree = append(tree, children[tree[i].ID]...)
	}
	return tree, nil
}

func (in *scope) node(id string) (*semantic.Node, error) {
	if n, ok := in.cache[id]; ok {
		return n, nil
	}
	n, err := in.s.Node(id)
	if err != nil {
		return nil, err
	}
	in.cache[id] = n
	return n, nil
}

// holdsNode reports whether the node with id is in the scope.
func (in *scope) holdsNode(id string) (bool, error) {
	if in.nodes != nil && !in.nodes[id] {
		return false, nil
	}
	if in.domain == "" && in.concept == "" {
		return true, nil
	}
	n, err := in.node(id)
	if err != nil {
		return false, err
	}
	return (in.domain == "" || n.Domain == in.domain) && (in.concept == "" || n.Concept == in.concept), nil
}

// holdsAny reports whether any of the nodes with ids is in the scope.
func (in *scope) holdsAny(ids ...string) (bool, error) {
	for _, id := range ids {
		if ok, err := in.holdsNode(id); ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// holds reports whether the object listed is in the scope.
func (in *scope) holds(it Item) (bool, error) {
	switch o := it.Object.(type) {
	case *semantic.Domain:
		return in.domain == "" || o.ID == in.domain, nil
	case *semantic.Concept:
		if in.domain != "" && o.Domain != in.domain || in.concept != "" && o.ID != in.concept {
			return false, nil
		}
		if in.indexes == nil {
			return true, nil
		}
		for _, x := range in.indexes {
			if slices.Contains(x.Concepts, o.ID) {
				return true, nil
			}
		}
		return false, nil
	case *semantic.RelationType:
		if in.concept == "" {
			return true, nil
		}
		c, err := in.s.Concept(in.concept)
		if err != nil {
			return false, err
		}
		return slices.Contains(c.Relations, o.ID), nil
	case *semantic.Index:
		return (in.indexes == nil || in.indexes[o.ID] != nil) && (in.domain == "" || o.Domain == in.domain) &&
			(in.concept == "" || slices.Contains(o.Concepts, in.concept)), nil
	case *semantic.Node:
		return in.holdsNode(o.ID)
	case *semantic.Relation:
		return in.holdsAny(o.From, o.To)
	case *semantic.Evidence:
		if in.nodes == nil && in.domain == "" && in.concept == "" {
			return true, nil // evidence linked to nothing yet is evidence too
		}
		links, err := in.s.LinksFrom(o.ID)
		if err != nil {
			return false, err
		}
		for _, l := range links {
			ends := []string{l.Node}
			if l.Relation != "" {
				r, err := in.s.Relation(l.Relation)
				if err != nil {
					return false, err
				}
				ends = []string{r.From, r.To}
			}
			if ok, err := in.holdsAny(ends...); ok || err != nil {
				return ok, err
			}
		}
		return false, nil
	case *semantic.Rule:
		return (in.domain == "" || o.Scope.Domain == in.domain) && (in.concept == "" || o.Scope.Concept == in.concept), nil
	case *semantic.Unresolved:
		if in.indexes != nil && in.indexes[o.Index] == nil {
			return false, nil
		}
		if in.domain == "" {
			return true, nil
		}
		x, err := in.s.Index(o.Index)
		if err != nil {
			return false, err
		}
		return x.Domain == in.domain, nil
	}
	return true, nil
}

// all returns the objects of kind at the snapshot, invalidated and merged
// ones included, in order.
func all(s runtime.Snapshot, kind semantic.ObjectKind) ([]Item, error) {
	ids, err := s.IDs(kind)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(ids))
	for _, id := range ids {
		it, err := item(s, kind, id)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, nil
}

// item returns the object of kind with id at the snapshot, as it is listed.
func item(s runtime.Snapshot, kind semantic.ObjectKind, id string) (Item, error) {
	it := Item{Kind: kind, ID: id}
	var err error
	switch kind {
	case semantic.KindDomain:
		var o *semantic.Domain
		if o, err = s.Domain(id); err == nil {
			it.Label, it.Domain, it.State, it.Object = o.Name, o.ID, string(o.State), o
		}
	case semantic.KindConcept:
		var o *semantic.Concept
		if o, err = s.Concept(id); err == nil {
			it.Label, it.Domain, it.State, it.Object = o.Name, o.Domain, string(o.State), o
		}
	case semantic.KindRelationType:
		var o *semantic.RelationType
		if o, err = s.RelationType(id); err == nil {
			it.Label, it.State, it.Object = o.Name, string(o.State), o
		}
	case semantic.KindIndex:
		var o *semantic.Index
		if o, err = s.Index(id); err == nil {
			it.Label, it.Domain, it.State, it.Object = o.Scope, o.Domain, string(o.State), o
		}
	case semantic.KindNode:
		var o *semantic.Node
		if o, err = s.Node(id); err == nil {
			it.Label, it.Domain, it.State, it.Object = o.Statement, o.Domain, string(o.State), o
		}
	case semantic.KindRelation:
		var o *semantic.Relation
		if o, err = s.Relation(id); err == nil {
			it.Label, it.State, it.Object = fmt.Sprintf("%s —%s→ %s", o.From, o.Type, o.To), string(o.State), o
		}
	case semantic.KindEvidence:
		var o *semantic.Evidence
		if o, err = s.Evidence(id); err == nil {
			it.Label, it.State, it.Object = o.Field.Source+"."+o.Field.Name, string(o.State), o
		}
	case semantic.KindEvidenceLink:
		var o *semantic.EvidenceLink
		if o, err = s.EvidenceLink(id); err == nil {
			it.Label, it.State, it.Object = fmt.Sprintf("%s %s %s", o.Evidence, o.Stance, cmp.Or(o.Node, o.Relation)), string(o.State), o
		}
	case semantic.KindRule:
		var o *semantic.Rule
		if o, err = s.Rule(id); err == nil {
			it.Label, it.State, it.Object = o.Statement, string(o.State), o
		}
	case semantic.KindUnresolved:
		var o *semantic.Unresolved
		if o, err = s.Unresolved(id); err == nil {
			it.Label, it.State, it.Object = o.Note, string(o.State), o
		}
	case semantic.KindRecheck:
		var o *semantic.Recheck
		if o, err = s.Recheck(id); err == nil {
			it.Label, it.State, it.Object = fmt.Sprintf("%s %s", o.Kind, o.Object), string(o.State), o
		}
	case semantic.KindDataSource:
		var o *semantic.DataSource
		if o, err = s.DataSource(id); err == nil {
			it.Label, it.Object = o.ID+"@"+o.Version, o
		}
	default:
		err = fmt.Errorf("%w: no objects of kind %q", ErrInvalid, kind)
	}
	return it, err
}

// Detail is an object at a version and what it takes to judge it: where it
// comes from, down to the fields of the work its evidence was read from;
// what it is tied to; what is left open on it; and how it came to be.
type Detail struct {
	Version runtime.Version
	Item
	// Trace follows a node back to the knowledge production layer: the
	// nodes merged into it, the candidates and work they come from, the
	// evidence linked to them with the field it was read from, and, for a
	// synthesis, the traces of what it is drawn from.
	Trace *runtime.Trace `json:",omitempty"`
	// RelationTrace follows a relation to its evidence and its two ends.
	RelationTrace *runtime.RelationTrace `json:",omitempty"`
	// Relations are a node's relations, either way, in order: its
	// neighbourhood, the local graph.
	Relations []Item `json:",omitempty"`
	// Members are what is organized under the object: a domain's concepts
	// and root indexes, a concept's nodes, an index's child indexes and
	// nodes.
	Members []Item `json:",omitempty"`
	// Links are an evidence's links, each with the node or relation it
	// supports or contradicts.
	Links []Link `json:",omitempty"`
	// Organization is an index's state of organization.
	Organization *Organization `json:",omitempty"`
	// Recheck is the object's record of being verified again, if it has
	// one.
	Recheck *semantic.Recheck `json:",omitempty"`
	// History is the object's changes up to the version, oldest first: each
	// with the request it came of.
	History []runtime.Change
}

// Link is an evidence link and what it links the evidence to.
type Link struct {
	Link *semantic.EvidenceLink
	To   Item
}

// Organization is how an index stands at a version: the live indexes right
// under it, the items left open on it, every item it has had, and, counted as
// Knowledge Runtime counts them (Runtime.IndexState), the different nodes it
// and the indexes under it organize, those of them unclassified, and the
// items they leave open.
type Organization struct {
	Children   []string
	Open       []*semantic.Unresolved
	Unresolved []*semantic.Unresolved
	Stats      runtime.IndexStats
}

// Object returns the object of kind with id as it was at version v, Latest
// for the latest, and what it takes to judge it.
func (p *Panel) Object(ctx context.Context, kind semantic.ObjectKind, id string, v runtime.Version) (Detail, error) {
	if _, ok := scopes[kind]; !ok && kind != semantic.KindEvidenceLink && kind != semantic.KindDataSource {
		return Detail{}, fmt.Errorf("%w: objects of kind %q are not shown", ErrInvalid, kind)
	}
	var d Detail
	err := p.rt.At(ctx, v, func(s runtime.Snapshot) error {
		d.Version = s.Version()
		var err error
		if d.Item, err = item(s, kind, id); err != nil {
			return err
		}
		if d.Recheck, err = s.Recheck(semantic.RecheckID(kind, id)); errors.Is(err, semantic.ErrNotFound) {
			d.Recheck, err = nil, nil
		}
		if err != nil {
			return err
		}
		return d.surround(s)
	})
	if err != nil {
		return Detail{}, err
	}
	switch kind {
	case semantic.KindNode:
		t, err := p.rt.TraceAt(ctx, d.Version, id)
		if err != nil {
			return Detail{}, err
		}
		d.Trace = &t
	case semantic.KindRelation:
		t, err := p.rt.TraceRelationAt(ctx, d.Version, id)
		if err != nil {
			return Detail{}, err
		}
		d.RelationTrace = &t
	}
	err = p.rt.View(ctx, func(r runtime.Reader) error {
		changes, err := r.Changes(runtime.ChangeFilter{Kind: kind, Object: id})
		for _, c := range changes {
			if c.Version <= d.Version {
				d.History = append(d.History, c)
			}
		}
		return err
	})
	return d, err
}

// surround reads what the object of the detail is tied to at the snapshot.
func (d *Detail) surround(s runtime.Snapshot) error {
	switch o := d.Object.(type) {
	case *semantic.Domain:
		concepts, err := where(s, semantic.KindConcept, func(c *semantic.Concept) bool { return c.Domain == o.ID })
		if err != nil {
			return err
		}
		roots, err := where(s, semantic.KindIndex, func(x *semantic.Index) bool { return x.Domain == o.ID && x.Parent == "" })
		d.Members = append(concepts, roots...)
		return err
	case *semantic.Concept:
		var err error
		d.Members, err = where(s, semantic.KindNode, func(n *semantic.Node) bool { return n.Concept == o.ID })
		return err
	case *semantic.Index:
		children, err := where(s, semantic.KindIndex, func(x *semantic.Index) bool { return x.Parent == o.ID })
		if err != nil {
			return err
		}
		d.Members = children
		for _, n := range o.Nodes {
			it, err := item(s, semantic.KindNode, n)
			if err != nil {
				return err
			}
			d.Members = append(d.Members, it)
		}
		d.Organization, err = organization(s, o)
		return err
	case *semantic.Node:
		var err error
		d.Relations, err = where(s, semantic.KindRelation, func(r *semantic.Relation) bool { return r.From == o.ID || r.To == o.ID })
		return err
	case *semantic.Evidence:
		links, err := s.LinksFrom(o.ID)
		if err != nil {
			return err
		}
		for _, l := range links {
			kind, id := semantic.KindNode, l.Node
			if l.Relation != "" {
				kind, id = semantic.KindRelation, l.Relation
			}
			to, err := item(s, kind, id)
			if err != nil {
				return err
			}
			d.Links = append(d.Links, Link{Link: l, To: to})
		}
	}
	return nil
}

// where returns the objects of kind at the snapshot that keep, in order.
func where[T any](s runtime.Snapshot, kind semantic.ObjectKind, keep func(T) bool) ([]Item, error) {
	items, err := all(s, kind)
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, it := range items {
		if keep(it.Object.(T)) {
			out = append(out, it)
		}
	}
	return out, nil
}

// organization returns how the index x stands at the snapshot. An index no
// longer live organizes nothing, and has no state of organization.
func organization(s runtime.Snapshot, x *semantic.Index) (*Organization, error) {
	items, err := all(s, semantic.KindUnresolved)
	if err != nil {
		return nil, err
	}
	org := &Organization{}
	for _, it := range items {
		if u := it.Object.(*semantic.Unresolved); u.Index == x.ID {
			org.Unresolved = append(org.Unresolved, u)
		}
	}
	if !x.Live() {
		return org, nil
	}
	tree, err := subtree(s, x.ID)
	if err != nil {
		return nil, err
	}
	inTree := map[string]bool{}
	nodes := map[string]bool{}
	for _, at := range tree {
		inTree[at.ID] = true
		if at.Parent == x.ID {
			org.Children = append(org.Children, at.ID)
		}
		for _, n := range at.Nodes {
			nodes[n] = true
		}
	}
	for _, it := range items {
		u := it.Object.(*semantic.Unresolved)
		if !inTree[u.Index] || u.State != semantic.ItemOpen {
			continue
		}
		org.Stats.Open++
		if u.Index == x.ID {
			org.Open = append(org.Open, u)
		}
	}
	org.Stats.Nodes = len(nodes)
	for n := range nodes {
		node, err := s.Node(n)
		if err != nil {
			return nil, err
		}
		if node.State == semantic.Unclassified {
			org.Stats.Unclassified++
		}
	}
	return org, nil
}
