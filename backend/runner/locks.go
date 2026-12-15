package runner

import (
	"context"
	"slices"
	"sync"

	"permission"
)

// writeLocks keeps workspace write access exclusive among the rounds of a
// collaboration: a round whose writes overlap those of a running round waits
// until that round ends, and so does a round whose writes overlap those of a
// round queued before it that still waits, so that a round needing a wide
// area is not starved by narrower ones. Reading never conflicts. Warehouse
// access is not considered: concurrent writers there are the storage's
// concern.
type writeLocks struct {
	mu      sync.Mutex
	held    map[string]permission.Grants // the workspace access of each running round
	waiting []*waiter                    // in the order they were queued
}

// waiter is a round queued for write access.
type waiter struct {
	id      string
	files   permission.Grants
	granted chan struct{} // closed once the round holds its access
}

func newWriteLocks() *writeLocks {
	return &writeLocks{held: map[string]permission.Grants{}}
}

// queue queues round id for files, granting them at once if it may, and
// returns its place in the queue and, if it has to wait, the rounds it waits
// for.
func (l *writeLocks) queue(id string, files permission.Grants) (*waiter, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := &waiter{id: id, files: files, granted: make(chan struct{})}
	l.waiting = append(l.waiting, w)
	return w, l.grantLocked()[w]
}

// wait blocks until w holds its access, or fails with ctx's cause when ctx is
// done first, leaving the queue.
func (l *writeLocks) wait(ctx context.Context, w *waiter) error {
	select {
	case <-w.granted:
		return nil
	case <-ctx.Done():
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-w.granted: // granted meanwhile: give it back
		delete(l.held, w.id)
	default:
		l.waiting = slices.DeleteFunc(l.waiting, func(x *waiter) bool { return x == w })
	}
	l.grantLocked()
	return context.Cause(ctx)
}

// release gives back round id's access, letting the rounds waiting for it go.
func (l *writeLocks) release(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, id)
	l.grantLocked()
}

// grantLocked grants, in queue order, every waiting round whose writes overlap
// neither those of a running round nor those of a round still waiting before
// it, and returns, for each round still waiting, the rounds it waits for.
func (l *writeLocks) grantLocked() map[*waiter][]string {
	blocked := map[*waiter][]string{}
	var still []*waiter
	for _, w := range l.waiting {
		var by []string
		for holder, files := range l.held {
			if permission.Conflicts(w.files, files) {
				by = append(by, holder)
			}
		}
		slices.Sort(by)
		for _, ahead := range still {
			if permission.Conflicts(w.files, ahead.files) {
				by = append(by, ahead.id)
			}
		}
		if len(by) == 0 {
			l.held[w.id] = w.files
			close(w.granted)
			continue
		}
		blocked[w] = by
		still = append(still, w)
	}
	l.waiting = still
	return blocked
}
