package trace

import (
	"context"
	"errors"
	"slices"
)

// ErrConflict is wrapped by the error of adding an event under the ID of
// another, different one.
var ErrConflict = errors.New("trace: another event has the ID")

// Store keeps the events recorded.
type Store interface {
	// Add keeps e, once: it reports whether e was new. An event equal to
	// one kept is not kept again; a different one with its ID is refused
	// with an error wrapping ErrConflict.
	Add(ctx context.Context, e Event) (added bool, err error)
	// Events returns the events the filter selects, by when they happened,
	// and those that happened together in the order they were kept.
	Events(ctx context.Context, f Filter) ([]Event, error)
}

// Filter selects events: of an actor, a run, a plane, a kind, done to an
// object, or that made a formal record. Zero fields select all.
type Filter struct {
	Actor  string
	Run    string
	Plane  Plane
	Kind   Kind
	Target string
	Result string
}

// Unrecorded returns the formal records, of results, that no event kept in s
// names as what it made, at its version if it has one: what the probe missed, found against the records it
// cannot replace.
func Unrecorded(ctx context.Context, s Store, results []Ref) ([]Ref, error) {
	var missing []Ref
	for _, r := range results {
		found, err := s.Events(ctx, Filter{Result: r.ID})
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(found, func(e Event) bool {
			return e.Result.Kind == r.Kind && (r.Version == 0 || e.Result.Version == r.Version)
		}) {
			missing = append(missing, r)
		}
	}
	return missing, nil
}

// Unavailable returns a store that keeps nothing, failing every call with
// err: what is recorded to while the trace's own store cannot be opened, so
// that the service recording goes on, and every event lost is counted.
func Unavailable(err error) Store { return unavailable{err} }

type unavailable struct{ err error }

func (u unavailable) Add(context.Context, Event) (bool, error)        { return false, u.err }
func (u unavailable) Events(context.Context, Filter) ([]Event, error) { return nil, u.err }
