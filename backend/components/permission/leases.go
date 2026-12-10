package permission

import (
	"slices"
	"strings"
	"sync"
)

// Leases tracks the access held by running tasks and keeps write access
// exclusive: two running tasks may not both write overlapping paths, unless
// they are Related — a delegate writes with authority its ancestor handed
// down, and the ancestor is responsible for not touching what it delegated.
// Reading never conflicts.
//
// A task is identified by an ID and its lineage: the IDs of its ancestors,
// root first. Leases is safe for concurrent use.
type Leases struct {
	mu   sync.Mutex
	held map[string]lease
}

type lease struct {
	lineage []string
	grants  Grants
}

// ConflictError is returned by Acquire when the access overlaps the write
// access of running tasks. It matches ErrConflict.
type ConflictError struct {
	Holders []string // the conflicting tasks, sorted
}

func (e *ConflictError) Error() string {
	return "permission: conflicting access: overlapping write access held by " + strings.Join(e.Holders, ", ")
}

func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

// Related reports whether two tasks are on one delegation chain, that is, one
// is an ancestor of the other.
func Related(a string, aLineage []string, b string, bLineage []string) bool {
	return slices.Contains(aLineage, b) || slices.Contains(bLineage, a)
}

// NewLeases returns an empty Leases.
func NewLeases() *Leases {
	return &Leases{held: map[string]lease{}}
}

// Acquire records that task holds g, or fails with a *ConflictError naming
// every running task whose write access g overlaps.
func (l *Leases) Acquire(task string, lineage []string, g Grants) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var holders []string
	for holder, h := range l.held {
		if holder != task && !Related(task, lineage, holder, h.lineage) && Conflicts(g, h.grants) {
			holders = append(holders, holder)
		}
	}
	if len(holders) > 0 {
		slices.Sort(holders)
		return &ConflictError{Holders: holders}
	}
	l.held[task] = lease{lineage: slices.Clone(lineage), grants: slices.Clone(g)}
	return nil
}

// Release drops task's access.
func (l *Leases) Release(task string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, task)
}
