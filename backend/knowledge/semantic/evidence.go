package semantic

import "fmt"

// Evidence is what a node or a relation rests on: a field of a candidate in
// the knowledge production layer, where in its source it is, the quote or
// the hash of what it says, and the version of the source it was read from,
// so that it can be traced and verified again. Evidence is never changed:
// what it says stays as it was read; when it no longer holds it is
// invalidated, and stays.
type Evidence struct {
	ID string
	// Node or Relation is what the evidence is attached to: one of them.
	Node     string `json:",omitempty"`
	Relation string `json:",omitempty"`
	Source   Source
	// Field is the field of the source the evidence is, such as a column of
	// a table.
	Field string
	// Location is where in the source, such as a record's key or a line.
	Location      string `json:",omitempty"`
	Quote         string `json:",omitempty"`
	Hash          string `json:",omitempty"`
	SourceVersion string
	lifecycle
}

// NewEvidence returns new evidence attached to node or to relation, one of
// them live, taken from a candidate's field. Knowledge Runtime checks that
// the candidate exists.
func NewEvidence(id string, node *Node, relation *Relation, source Source, field, location, quote, hash, sourceVersion string, at Stamp) (*Evidence, error) {
	if err := firstError(required("evidence's ID", id), required("evidence's field", field),
		required("the version of evidence's source", sourceVersion)); err != nil {
		return nil, err
	}
	switch {
	case source.Work == "" || source.Candidate == "":
		return nil, fmt.Errorf("%w: evidence's source names a work and a candidate", ErrInvalid)
	case quote == "" && hash == "":
		return nil, fmt.Errorf("%w: evidence quotes what it says or gives its hash", ErrInvalid)
	case (node == nil) == (relation == nil):
		return nil, fmt.Errorf("%w: evidence is attached to a node or to a relation", ErrInvalid)
	case node != nil && !node.Live():
		return nil, fmt.Errorf("%w: node %s is %s", ErrState, node.ID, node.State)
	case relation != nil && !relation.Live():
		return nil, fmt.Errorf("%w: relation %s is invalidated", ErrState, relation.ID)
	}
	e := &Evidence{ID: id, Source: source, Field: field, Location: location, Quote: quote, Hash: hash,
		SourceVersion: sourceVersion, lifecycle: newLifecycle(at)}
	if node != nil {
		e.Node = node.ID
	} else {
		e.Relation = relation.ID
	}
	return e, nil
}

// Invalidate marks the evidence as no longer holding; it stays attached.
func (e *Evidence) Invalidate(inv Invalidation) error { return e.invalidate("evidence "+e.ID, inv) }
