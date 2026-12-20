package semantic

import "fmt"

// Relation is a relation between two nodes, of a type the ontology defines.
// Its ends may be of different domains.
type Relation struct {
	ID   string
	Type string
	From string
	To   string
	// Basis is what the relation was found on, in words, beside the evidence
	// attached to it.
	Basis []string `json:",omitempty"`
	lifecycle
}

// NewRelation returns a new relation of type t from one live node to
// another. A merged node is not an end: its canonical node is.
func NewRelation(id string, t *RelationType, from, to *Node, basis []string, at Stamp) (*Relation, error) {
	if err := required("a relation's ID", id); err != nil {
		return nil, err
	}
	switch {
	case !t.Live():
		return nil, fmt.Errorf("%w: relation type %s is invalidated", ErrState, t.ID)
	case from.ID == to.ID:
		return nil, fmt.Errorf("%w: a relation's ends are two nodes", ErrInvalid)
	}
	for _, end := range []*Node{from, to} {
		if !end.Live() {
			hint := ""
			if end.State == Merged {
				hint = fmt.Sprintf(": relate %s, its canonical node", end.MergedInto)
			}
			return nil, fmt.Errorf("%w: node %s is %s%s", ErrState, end.ID, end.State, hint)
		}
	}
	return &Relation{ID: id, Type: t.ID, From: from.ID, To: to.ID, Basis: basis, lifecycle: newLifecycle(at)}, nil
}

// Invalidate ends the relation; its evidence stays attached, for history.
func (r *Relation) Invalidate(inv Invalidation) error { return r.invalidate("relation "+r.ID, inv) }
