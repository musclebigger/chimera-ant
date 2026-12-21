package semantic

import (
	"fmt"
	"slices"
)

// What depends on what, for telling what a change affects (#14). An object
// depends on another when it rests on it: a node or a relation on the
// evidence linked to it, a synthesis on the nodes it is drawn from, a
// relation on its ends, an index on the nodes it organizes, a canonical node
// on the nodes merged into it. A relation of a type that propagates makes its
// To depend on its From; any other relation, however related its ends are,
// does not carry a change from one to the other.

// SourceChange is what changed of a data source.
type SourceChange string

const (
	// Updated: the source is of a new version, which may have changed
	// anything in it.
	Updated SourceChange = "updated"
	// Corrected: some records, or places of it, were corrected.
	Corrected SourceChange = "corrected"
	// Restructured: some fields were renamed or changed their type.
	Restructured SourceChange = "restructured"
	// Gone: some of it, or all, can no longer be read.
	Gone SourceChange = "gone"
)

// Outcome is what verifying an object again found.
type Outcome string

const (
	// StillHolds: the object holds as it is.
	StillHolds Outcome = "still_holds"
	// Amended: the object was corrected.
	Amended Outcome = "amended"
	// Invalid: the object no longer holds, and was invalidated or refuted.
	Invalid Outcome = "invalid"
)

// RecheckState is whether a recheck waits for verifying its object.
type RecheckState string

const (
	Open     RecheckState = "open"
	Resolved RecheckState = "resolved"
	// Retired: its object, merged into another or invalidated, is no longer
	// verified itself.
	Retired RecheckState = "retired"
)

// Recheck is an object a change may have affected, waiting to be verified
// again: its being affected says nothing of whether it still holds, which
// the Semantic Agents judge, and its grounds stay as they are. There is one
// per object; affected again once resolved, it opens again, and the change
// log keeps what it was.
type Recheck struct {
	ID     string
	Kind   ObjectKind
	Object string
	// Causes are what affected it since it opened, such as a data source's
	// change, once for each time, however alike told; Paths are, for each,
	// the objects from what the change touched to it, as "kind ID".
	Causes []string
	Paths  [][]string
	// Direct is set when a change affected the object itself, rather than
	// through what it depends on.
	Direct bool
	// Impacts counts the times the object was affected, over every time
	// the recheck opened: each changes the recheck, opened again as it was
	// too, so that a resolution made before it is not taken.
	Impacts int
	State   RecheckState
	Outcome Outcome `json:",omitempty"`
	Updated Stamp
}

// RecheckID is the ID of the recheck of the object of kind with id.
func RecheckID(kind ObjectKind, id string) string { return string(kind) + ":" + id }

// NewRecheck returns an open recheck of the object of kind with id, affected
// by cause along path, from what the change touched to it: directly when it
// is next to it.
func NewRecheck(kind ObjectKind, id, cause string, path []string, at Stamp) (*Recheck, error) {
	if err := firstError(required("the object to recheck", id), required("what affected it", cause)); err != nil {
		return nil, err
	}
	return &Recheck{ID: RecheckID(kind, id), Kind: kind, Object: id, Causes: []string{cause}, Paths: [][]string{path},
		Direct: len(path) == 2, Impacts: 1, State: Open, Updated: at}, nil
}

// Affect takes in that cause affected the object again, along path: an
// impact of its own, however alike it is told to another. A recheck not
// open opens again, with this impact only; an open one keeps its impacts.
func (r *Recheck) Affect(cause string, path []string, at Stamp) {
	if r.State != Open {
		r.State, r.Outcome, r.Causes, r.Paths, r.Direct = Open, "", nil, nil, false
	}
	r.Impacts++
	r.Updated = at
	r.Causes = append(r.Causes, cause)
	r.Paths = append(r.Paths, path)
	r.Direct = r.Direct || len(path) == 2
}

// Retire takes in that the object is no longer verified itself: it was
// merged into another, or invalidated. A recheck not waiting stays as it is.
func (r *Recheck) Retire(at Stamp) {
	if r.State == Open {
		r.State, r.Updated = Retired, at
	}
}

// Resolve records what verifying the object again found: invalid when the
// object no longer holds, invalidated or refuted, which the caller knows, and
// only then. A recheck retired because its object was invalidated is
// resolved so too, which says why.
func (r *Recheck) Resolve(o Outcome, fallen bool, at Stamp) error {
	switch {
	case !slices.Contains([]Outcome{StillHolds, Amended, Invalid}, o):
		return fmt.Errorf("%w: a recheck is resolved as still holding, amended or invalid, not %q", ErrInvalid, o)
	case fallen && o != Invalid:
		return fmt.Errorf("%w: %s %s no longer holds: its recheck is resolved as invalid", ErrState, r.Kind, r.Object)
	case !fallen && o == Invalid:
		return fmt.Errorf("%w: %s %s holds: invalidate or refute it first", ErrState, r.Kind, r.Object)
	case r.State != Open && !(r.State == Retired && fallen):
		return fmt.Errorf("%w: recheck %s is %s", ErrState, r.ID, r.State)
	}
	r.State, r.Outcome, r.Updated = Resolved, o, at
	return nil
}
