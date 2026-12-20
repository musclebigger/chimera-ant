package semantic

import (
	"fmt"
	"slices"
)

// Index is a semantic index: the state of organization of part of a domain,
// never full text. It refers to the nodes it organizes and to its parent
// index; what else it holds, such as the concepts it covers, its open items
// and its statistics, is #4's.
type Index struct {
	ID     string
	Domain string
	Parent string `json:",omitempty"`
	// Scope says what the index covers, in words.
	Scope string
	Nodes []string `json:",omitempty"`
	lifecycle
	Updated Stamp
}

// NewIndex returns a new index of domain under parent, a live index of the
// same domain, or under none.
func NewIndex(id string, domain *Domain, parent *Index, scope string, at Stamp) (*Index, error) {
	if err := firstError(required("an index's ID", id), required("an index's scope", scope)); err != nil {
		return nil, err
	}
	if !domain.Live() {
		return nil, fmt.Errorf("%w: domain %s is invalidated", ErrState, domain.ID)
	}
	x := &Index{ID: id, Domain: domain.ID, Scope: scope, lifecycle: newLifecycle(at), Updated: at}
	if parent != nil {
		switch {
		case !parent.Live():
			return nil, fmt.Errorf("%w: index %s is invalidated", ErrState, parent.ID)
		case parent.Domain != domain.ID:
			return nil, fmt.Errorf("%w: index %s is of domain %s", ErrInvalid, parent.ID, parent.Domain)
		}
		x.Parent = parent.ID
	}
	return x, nil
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
