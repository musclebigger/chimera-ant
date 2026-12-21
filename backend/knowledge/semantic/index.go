package semantic

import (
	"fmt"
	"slices"
)

// Index is a semantic index: the state of organization of part of a domain,
// never full text, which the Semantic Agents set up as the knowledge calls
// for, not one for each concept. Indexes form trees: an index is under one
// parent index of its domain, or none, a root; a domain may have several.
// An index refers to the nodes it organizes, which other indexes may refer
// to as well, and to the concepts it covers. Its open items are Unresolved
// objects of their own; its statistics and the version it last changed at,
// Knowledge Runtime tells as they are, rather than keep them.
type Index struct {
	ID     string
	Domain string
	Parent string `json:",omitempty"`
	// Scope says what the index covers, in words; Concepts are the concepts
	// of its domain it covers.
	Scope    string
	Concepts []string `json:",omitempty"`
	Nodes    []string `json:",omitempty"`
	lifecycle
	Updated Stamp
}

// NewIndex returns a new index of domain under parent, a live index of the
// same domain, or under none, covering concepts, live concepts of the domain.
func NewIndex(id string, domain *Domain, parent *Index, scope string, concepts []*Concept, at Stamp) (*Index, error) {
	if err := firstError(required("an index's ID", id), required("an index's scope", scope)); err != nil {
		return nil, err
	}
	if !domain.Live() {
		return nil, fmt.Errorf("%w: domain %s is invalidated", ErrState, domain.ID)
	}
	x := &Index{ID: id, Domain: domain.ID, Scope: scope, lifecycle: newLifecycle(at), Updated: at}
	if err := x.under(parent); err != nil {
		return nil, err
	}
	var err error
	x.Concepts, err = x.covered(concepts)
	return x, err
}

// under puts the index under parent, or under none.
func (x *Index) under(parent *Index) error {
	x.Parent = ""
	if parent == nil {
		return nil
	}
	switch {
	case !parent.Live():
		return fmt.Errorf("%w: index %s is invalidated", ErrState, parent.ID)
	case parent.Domain != x.Domain:
		return fmt.Errorf("%w: index %s is of domain %s, index %s of domain %s", ErrInvalid, parent.ID, parent.Domain, x.ID, x.Domain)
	case parent.ID == x.ID:
		return fmt.Errorf("%w: index %s cannot be under itself", ErrInvalid, x.ID)
	}
	x.Parent = parent.ID
	return nil
}

// covered returns the IDs of concepts, live concepts of the index's domain,
// each once, in order: covering the same concepts told otherwise is covering
// them as before.
func (x *Index) covered(concepts []*Concept) ([]string, error) {
	var ids []string
	for _, c := range concepts {
		// A concept covered before it was deprecated may stay covered.
		if err := c.Usable(); err != nil && (!c.Live() || !slices.Contains(x.Concepts, c.ID)) {
			return nil, err
		}
		switch {
		case c.Domain != x.Domain:
			return nil, fmt.Errorf("%w: concept %s is of domain %s, index %s of domain %s", ErrInvalid, c.ID, c.Domain, x.ID, x.Domain)
		}
		if !slices.Contains(ids, c.ID) {
			ids = append(ids, c.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// Move puts the index under parent, a live index of its domain, or makes it
// a root if parent is nil; what it organizes moves with it. That parent is
// not under the index, Knowledge Runtime checks. Moving it where it is
// changes nothing.
func (x *Index) Move(parent *Index, at Stamp) error {
	if !x.Live() {
		return fmt.Errorf("%w: index %s is invalidated", ErrState, x.ID)
	}
	was := x.Parent
	if err := x.under(parent); err != nil {
		x.Parent = was
		return err
	}
	if x.Parent != was {
		x.Updated = at
	}
	return nil
}

// Rescope makes scope what the index covers, in words, and concepts, live
// concepts of its domain, the concepts it covers. Rescoping it as it is
// changes nothing.
func (x *Index) Rescope(scope string, concepts []*Concept, at Stamp) error {
	if !x.Live() {
		return fmt.Errorf("%w: index %s is invalidated", ErrState, x.ID)
	}
	if err := required("an index's scope", scope); err != nil {
		return err
	}
	ids, err := x.covered(concepts)
	if err != nil {
		return err
	}
	if scope == x.Scope && slices.Equal(ids, x.Concepts) {
		return nil
	}
	x.Scope, x.Concepts, x.Updated = scope, ids, at
	return nil
}

// SetNodes makes nodes, live nodes of the index's domain, the nodes it
// organizes. Setting the nodes it organizes changes nothing.
func (x *Index) SetNodes(nodes []*Node, at Stamp) error {
	if !x.Live() {
		return fmt.Errorf("%w: index %s is invalidated", ErrState, x.ID)
	}
	var ids []string
	for _, n := range nodes {
		switch {
		case !n.Live():
			return fmt.Errorf("%w: node %s is %s", ErrState, n.ID, n.State)
		case n.Domain != x.Domain:
			return fmt.Errorf("%w: node %s is of domain %s, index %s of domain %s", ErrInvalid, n.ID, n.Domain, x.ID, x.Domain)
		}
		if !slices.Contains(ids, n.ID) {
			ids = append(ids, n.ID)
		}
	}
	if slices.Equal(ids, x.Nodes) {
		return nil
	}
	x.Nodes, x.Updated = ids, at
	return nil
}

// ReplaceNode makes the index organize canonical, a live node of its domain,
// in place of the node old, as when old is merged into canonical; canonical
// is organized once.
func (x *Index) ReplaceNode(old string, canonical *Node, at Stamp) error {
	switch {
	case !x.Live():
		return fmt.Errorf("%w: index %s is invalidated", ErrState, x.ID)
	case !canonical.Live():
		return fmt.Errorf("%w: index %s cannot organize node %s, which is %s", ErrState, x.ID, canonical.ID, canonical.State)
	case canonical.Domain != x.Domain:
		return fmt.Errorf("%w: index %s of domain %s cannot organize node %s of domain %s", ErrState, x.ID, x.Domain, canonical.ID, canonical.Domain)
	}
	var nodes []string
	for _, n := range x.Nodes {
		if n == old {
			n = canonical.ID
		}
		if !slices.Contains(nodes, n) {
			nodes = append(nodes, n)
		}
	}
	x.Nodes, x.Updated = nodes, at
	return nil
}

// Invalidate ends the index. Knowledge Runtime refuses it while live indexes
// are under it.
func (x *Index) Invalidate(inv Invalidation) error { return x.invalidate("index "+x.ID, inv) }
