package kcp

import (
	"context"
	"fmt"
	"slices"

	"knowledge/runtime"
	"knowledge/semantic"
)

// The knowledge graph a person looks at: the nodes in a scope, or around one
// node, the concepts they are classified under, and what ties them, read at
// one version. It is never the whole layer at once: a scope or a focus says
// which part, and a limit how much.

// DefaultGraphLimit is how many nodes a graph has at most when its query
// does not say.
const DefaultGraphLimit = 300

// MaxGraphDepth is how far from its focus a graph reaches at most.
const MaxGraphDepth = 3

// GraphQuery selects the part of the layer a graph shows, at a version,
// Latest for the latest: the nodes within a domain, an index and those under
// it, and a concept, as Objects finds them; or, given Focus, the node with
// that ID and those Depth steps from it (1 if 0), a step being a relation,
// a merge or what a synthesis is drawn from, either way. A scope and a focus
// are not given together. Limit is how many nodes at most,
// DefaultGraphLimit if 0.
type GraphQuery struct {
	Version runtime.Version
	Domain  string
	Index   string
	Concept string
	Focus   string
	Depth   int
	Limit   int
}

// EdgeKind is what an edge of the graph stands for.
type EdgeKind string

const (
	// EdgeRelation is a relation, of a type the ontology defines.
	EdgeRelation EdgeKind = "relation"
	// EdgeClassified ties a node to the concept it is classified under.
	EdgeClassified EdgeKind = "classified"
	// EdgeMerged ties a merged node to the node it was merged into.
	EdgeMerged EdgeKind = "merged"
	// EdgeDerived ties a synthesis to a node it is drawn from.
	EdgeDerived EdgeKind = "derived"
)

// Vertex is a node or a concept of the graph. Key is unique in the graph:
// IDs are unique only within a kind.
type Vertex struct {
	Key          string
	Kind         semantic.ObjectKind
	ID           string
	Label        string
	State        string
	Domain       string            `json:",omitempty"`
	NodeKind     semantic.NodeKind `json:",omitempty"`
	Verification string            `json:",omitempty"`
}

// Edge ties two vertices of the graph, by their keys. A relation's ID is
// the relation's.
type Edge struct {
	Kind  EdgeKind
	ID    string `json:",omitempty"`
	From  string
	To    string
	Label string `json:",omitempty"`
	State string `json:",omitempty"`
}

// Graph is the part of the layer a query selects, at the version it was
// read at; Truncated says the limit left nodes out.
type Graph struct {
	Version   runtime.Version
	Vertices  []Vertex
	Edges     []Edge
	Truncated bool
}

func vertexKey(kind semantic.ObjectKind, id string) string { return string(kind) + ":" + id }

// Graph returns the part of the layer q selects.
func (p *Panel) Graph(ctx context.Context, q GraphQuery) (Graph, error) {
	scoped := q.Domain != "" || q.Index != "" || q.Concept != ""
	switch {
	case q.Focus != "" && scoped:
		return Graph{}, fmt.Errorf("%w: a graph is of a scope or around a node, not both", ErrInvalid)
	case q.Depth < 0 || q.Depth > MaxGraphDepth || q.Limit < 0:
		return Graph{}, fmt.Errorf("%w: a graph reaches 1 to %d steps from its node, and its limit is not negative", ErrInvalid, MaxGraphDepth)
	}
	if q.Depth == 0 {
		q.Depth = 1
	}
	if q.Limit == 0 {
		q.Limit = DefaultGraphLimit
	}
	var g Graph
	err := p.rt.At(ctx, q.Version, func(s runtime.Snapshot) error {
		g.Version = s.Version()
		layer, err := readLayer(s)
		if err != nil {
			return err
		}
		var picked []*semantic.Node
		if q.Focus != "" {
			picked, err = layer.around(q.Focus, q.Depth)
		} else {
			picked, err = layer.within(s, Query{Kind: semantic.KindNode, Version: q.Version, Domain: q.Domain, Index: q.Index, Concept: q.Concept})
		}
		if err != nil {
			return err
		}
		if len(picked) > q.Limit {
			picked, g.Truncated = picked[:q.Limit], true
		}
		g.Vertices, g.Edges = layer.draw(picked)
		return nil
	})
	return g, err
}

// layer is what a graph is drawn from, read at a snapshot.
type layer struct {
	nodes     []*semantic.Node
	byID      map[string]*semantic.Node
	relations []*semantic.Relation
	concepts  map[string]*semantic.Concept
	types     map[string]*semantic.RelationType
}

func readLayer(s runtime.Snapshot) (*layer, error) {
	l := &layer{byID: map[string]*semantic.Node{}, concepts: map[string]*semantic.Concept{}, types: map[string]*semantic.RelationType{}}
	for _, read := range []struct {
		kind semantic.ObjectKind
		keep func(any)
	}{
		{semantic.KindNode, func(o any) { n := o.(*semantic.Node); l.nodes = append(l.nodes, n); l.byID[n.ID] = n }},
		{semantic.KindRelation, func(o any) { l.relations = append(l.relations, o.(*semantic.Relation)) }},
		{semantic.KindConcept, func(o any) { c := o.(*semantic.Concept); l.concepts[c.ID] = c }},
		{semantic.KindRelationType, func(o any) { t := o.(*semantic.RelationType); l.types[t.ID] = t }},
	} {
		items, err := all(s, read.kind)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			read.keep(it.Object)
		}
	}
	return l, nil
}

// within returns the nodes in the scope of q, in order.
func (l *layer) within(s runtime.Snapshot, q Query) ([]*semantic.Node, error) {
	in, err := newScope(s, q)
	if err != nil {
		return nil, err
	}
	var out []*semantic.Node
	for _, n := range l.nodes {
		ok, err := in.holdsNode(n.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, n)
		}
	}
	return out, nil
}

// around returns the node with id and those up to depth steps from it, the
// nearer first.
func (l *layer) around(id string, depth int) ([]*semantic.Node, error) {
	focus, ok := l.byID[id]
	if !ok {
		return nil, fmt.Errorf("%w: node %s", semantic.ErrNotFound, id)
	}
	next := map[string][]string{}
	tie := func(a, b string) {
		next[a] = append(next[a], b)
		next[b] = append(next[b], a)
	}
	for _, r := range l.relations {
		tie(r.From, r.To)
	}
	for _, n := range l.nodes {
		if n.MergedInto != "" {
			tie(n.ID, n.MergedInto)
		}
		for _, d := range n.DerivedFrom {
			tie(n.ID, d)
		}
	}
	seen := map[string]bool{id: true}
	out := []*semantic.Node{focus}
	for ring, step := []string{id}, 0; step < depth && len(ring) > 0; step++ {
		var outer []string
		for _, at := range ring {
			for _, n := range next[at] {
				if seen[n] || l.byID[n] == nil {
					continue
				}
				seen[n] = true
				outer = append(outer, n)
				out = append(out, l.byID[n])
			}
		}
		ring = outer
	}
	return out, nil
}

// draw returns the vertices and edges of the graph of the nodes picked: the
// nodes, the concepts they are classified under, and the relations, merges
// and derivations among them.
func (l *layer) draw(picked []*semantic.Node) ([]Vertex, []Edge) {
	in := map[string]bool{}
	for _, n := range picked {
		in[n.ID] = true
	}
	var vertices []Vertex
	var edges []Edge
	var concepts []string
	for _, n := range picked {
		vertices = append(vertices, Vertex{Key: vertexKey(semantic.KindNode, n.ID), Kind: semantic.KindNode, ID: n.ID, Label: n.Statement,
			State: string(n.State), Domain: n.Domain, NodeKind: n.Kind, Verification: string(n.Verification)})
		node := vertexKey(semantic.KindNode, n.ID)
		if c := l.concepts[n.Concept]; c != nil {
			if !slices.Contains(concepts, c.ID) {
				concepts = append(concepts, c.ID)
			}
			edges = append(edges, Edge{Kind: EdgeClassified, From: node, To: vertexKey(semantic.KindConcept, c.ID)})
		}
		if in[n.MergedInto] {
			edges = append(edges, Edge{Kind: EdgeMerged, From: node, To: vertexKey(semantic.KindNode, n.MergedInto)})
		}
		for _, d := range n.DerivedFrom {
			if in[d] {
				edges = append(edges, Edge{Kind: EdgeDerived, From: node, To: vertexKey(semantic.KindNode, d)})
			}
		}
	}
	for _, id := range concepts {
		c := l.concepts[id]
		vertices = append(vertices, Vertex{Key: vertexKey(semantic.KindConcept, c.ID), Kind: semantic.KindConcept, ID: c.ID, Label: c.Name,
			State: string(c.State), Domain: c.Domain})
	}
	for _, r := range l.relations {
		if !in[r.From] || !in[r.To] {
			continue
		}
		label := r.Type
		if t := l.types[r.Type]; t != nil {
			label = t.Name
		}
		edges = append(edges, Edge{Kind: EdgeRelation, ID: r.ID, From: vertexKey(semantic.KindNode, r.From), To: vertexKey(semantic.KindNode, r.To),
			Label: label, State: string(r.State)})
	}
	return vertices, edges
}
