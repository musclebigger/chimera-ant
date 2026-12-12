package permission

import (
	"slices"
	"strings"
	"sync"
)

// Leases tracks the access held by running tasks and keeps write access
// exclusive: two running tasks may not both write overlapping paths. Reading
// never conflicts. Leases is safe for concurrent use.
type Leases struct {
	mu   sync.Mutex
	held map[string]Grants // by task ID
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

// NewLeases returns an empty Leases.
func NewLeases() *Leases {
	return &Leases{held: map[string]Grants{}}
}

// Acquire records that task holds g, or fails with a *ConflictError naming
// every running task whose write access g overlaps.
func (l *Leases) Acquire(task string, g Grants) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var holders []string
	for holder, h := range l.held {
		if holder != task && Conflicts(g, h) {
			holders = append(holders, holder)
		}
	}
	if len(holders) > 0 {
		slices.Sort(holders)
		return &ConflictError{Holders: holders}
	}
	l.held[task] = slices.Clone(g)
	return nil
}

// Release drops task's access.
func (l *Leases) Release(task string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, task)
}
