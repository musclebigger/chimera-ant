package semantic

import (
	"fmt"
	"slices"
)

// What an index leaves to organize later (#4). An open item is structured: of
// one index, of a kind, about objects of the semantic layer, with what became
// of it and why. It is the Semantic Agents' to take up, which the recursive
// organization (#8) reads; a person may correct it as well, but nothing waits
// for anyone to look at it.

// UnresolvedKind is what an index leaves unresolved.
type UnresolvedKind string

const (
	// UnclassifiedNodes: nodes left without a concept.
	UnclassifiedNodes UnresolvedKind = "unclassified"
	// DuplicateCandidates: objects that may be one and the same.
	DuplicateCandidates UnresolvedKind = "duplicate"
	// SemanticConflict: objects that say what cannot hold together.
	SemanticConflict UnresolvedKind = "conflict"
	// WeakEvidence: objects whose evidence does not suffice.
	WeakEvidence UnresolvedKind = "weak_evidence"
	// OtherUnresolved: anything else left to organize.
	OtherUnresolved UnresolvedKind = "other"
)

// UnresolvedState is what became of an open item.
type UnresolvedState string

const (
	// ItemOpen: left to organize.
	ItemOpen UnresolvedState = "open"
	// ItemResolved: organized, as its basis says.
	ItemResolved UnresolvedState = "resolved"
	// ItemDismissed: found to be nothing to organize, as its basis says.
	ItemDismissed UnresolvedState = "dismissed"
)

// Subject is an object of the semantic layer an open item is about.
type Subject struct {
	Kind ObjectKind
	ID   string
}

// Unresolved is what an index leaves to organize later: about Subjects, as
// Note says; once settled, Basis says why.
type Unresolved struct {
	ID       string
	Index    string
	Kind     UnresolvedKind
	Subjects []Subject
	Note     string
	State    UnresolvedState
	Basis    string `json:",omitempty"`
	Created  Stamp
	Updated  Stamp
}

// NewUnresolved returns an open item of index, a live index, about subjects,
// which exist: that they do, Knowledge Runtime checks.
func NewUnresolved(id string, index *Index, kind UnresolvedKind, subjects []Subject, note string, at Stamp) (*Unresolved, error) {
	if err := firstError(required("an open item's ID", id), required("what an open item is", note)); err != nil {
		return nil, err
	}
	switch {
	case !slices.Contains([]UnresolvedKind{UnclassifiedNodes, DuplicateCandidates, SemanticConflict, WeakEvidence, OtherUnresolved}, kind):
		return nil, fmt.Errorf("%w: an open item is unclassified, duplicate, conflict, weak_evidence or other, not %q", ErrInvalid, kind)
	case len(subjects) == 0:
		return nil, fmt.Errorf("%w: an open item is about objects of the semantic layer", ErrInvalid)
	case !index.Live():
		return nil, fmt.Errorf("%w: index %s is invalidated", ErrState, index.ID)
	}
	var about []Subject
	for _, s := range subjects {
		if err := required("the object an open item is about", s.ID); err != nil {
			return nil, err
		}
		if !slices.Contains(about, s) {
			about = append(about, s)
		}
	}
	return &Unresolved{ID: id, Index: index.ID, Kind: kind, Subjects: about, Note: note, State: ItemOpen, Created: at, Updated: at}, nil
}

// Settle records what became of the open item: resolved or dismissed, as
// basis says.
func (u *Unresolved) Settle(state UnresolvedState, basis string, at Stamp) error {
	switch {
	case state != ItemResolved && state != ItemDismissed:
		return fmt.Errorf("%w: an open item is settled as resolved or dismissed, not %q", ErrInvalid, state)
	case u.State != ItemOpen:
		return fmt.Errorf("%w: open item %s is %s", ErrState, u.ID, u.State)
	}
	if err := required("why open item "+u.ID+" is "+string(state), basis); err != nil {
		return err
	}
	u.State, u.Basis, u.Updated = state, basis, at
	return nil
}
