package semantic

import "fmt"

// The ontology is the concepts and the relation types in effect. The system
// presets none: the Semantic Agents define them from what the Workers
// produced, and they evolve by version (#7). Defined concepts and relation
// types are never overwritten: a new definition is a new version.

// Concept is a concept of the ontology, in a domain.
type Concept struct {
	ID         string
	Domain     string
	Name       string
	Definition string
	// Version is the concept's version, from 1.
	Version int
	lifecycle
}

// NewConcept returns a new concept of domain, at its first version.
func NewConcept(id string, domain *Domain, name, definition string, at Stamp) (*Concept, error) {
	if err := firstError(required("a concept's ID", id), required("a concept's name", name),
		required("a concept's definition", definition)); err != nil {
		return nil, err
	}
	if !domain.Live() {
		return nil, fmt.Errorf("%w: domain %s is invalidated", ErrState, domain.ID)
	}
	return &Concept{ID: id, Domain: domain.ID, Name: name, Definition: definition, Version: 1, lifecycle: newLifecycle(at)}, nil
}

// Invalidate ends the concept. Knowledge Runtime refuses it while live nodes
// are classified under it.
func (c *Concept) Invalidate(inv Invalidation) error { return c.invalidate("concept "+c.ID, inv) }

// RelationType is a type of relation the ontology defines, such as one
// thing supporting or contradicting another: the system presets none.
// Propagates says that a relation of it makes its To depend on its From, as
// one thing derived from another does: a change of the From affects the To.
// A relation of any other type carries no change between its ends.
type RelationType struct {
	ID         string
	Name       string
	Definition string
	Propagates bool `json:",omitempty"`
	Version    int
	lifecycle
}

// NewRelationType returns a new relation type, at its first version.
func NewRelationType(id, name, definition string, propagates bool, at Stamp) (*RelationType, error) {
	if err := firstError(required("a relation type's ID", id), required("a relation type's name", name),
		required("a relation type's definition", definition)); err != nil {
		return nil, err
	}
	return &RelationType{ID: id, Name: name, Definition: definition, Propagates: propagates, Version: 1, lifecycle: newLifecycle(at)}, nil
}

// Invalidate ends the relation type. Knowledge Runtime refuses it while live
// relations are of it.
func (t *RelationType) Invalidate(inv Invalidation) error {
	return t.invalidate("relation type "+t.ID, inv)
}
