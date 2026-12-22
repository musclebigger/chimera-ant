package trace

import (
	"context"
	"slices"
	"sync"
)

// lossesKept is how many of the latest losses Health lists.
const lossesKept = 100

// Recorder takes events in where they happen and keeps them in a Store in
// the background. Recording never waits on the store and never fails the
// one who records: an event the store could not take, or that found no room
// to wait in, is lost, counted and listed in Health, and found again with
// Unrecorded.
type Recorder struct {
	store Store
	queue chan Event
	done  chan struct{}

	mu     sync.RWMutex // closed, and sending on queue
	closed bool

	healthMu sync.Mutex
	health   Health
}

// Health is what came of the events recorded so far: kept, already kept,
// lost for want of room or as the recorder had stopped, lost as the store
// failed, and the latest losses.
type Health struct {
	Kept       int    `json:"kept"`
	Duplicates int    `json:"duplicates"`
	Dropped    int    `json:"dropped"`
	Failed     int    `json:"failed"`
	Losses     []Loss `json:"losses"`
}

// Loss is an event that was not kept, and why.
type Loss struct {
	Event string `json:"event"`
	Why   string `json:"why"`
}

// NewRecorder returns a recorder keeping events in s, with room for capacity
// events waiting to be kept.
func NewRecorder(s Store, capacity int) *Recorder {
	r := &Recorder{store: s, queue: make(chan Event, capacity), done: make(chan struct{})}
	go r.keep()
	return r
}

// Record takes e in to be kept, without waiting. It fails only as e breaks
// the contract, with an error wrapping ErrInvalid.
func (r *Recorder) Record(e Event) error {
	if err := e.Check(); err != nil {
		return err
	}
	// What waits to be kept is the event as recorded, whatever the one who
	// recorded it does with its slices and pointers after.
	e.Context = slices.Clone(e.Context)
	if e.Result != nil {
		result := *e.Result
		e.Result = &result
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		r.lost(e, "the recorder had stopped", &r.health.Dropped)
		return nil
	}
	select {
	case r.queue <- e:
	default:
		r.lost(e, "no room to wait to be kept", &r.health.Dropped)
	}
	return nil
}

// Health reports what came of the events recorded so far.
func (r *Recorder) Health() Health {
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	h := r.health
	h.Losses = append([]Loss{}, h.Losses...) // [] rather than null
	return h
}

// Close stops taking events in and waits until those waiting are kept, or
// ctx is done.
func (r *Recorder) Close(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.queue)
	}
	r.mu.Unlock()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Recorder) keep() {
	defer close(r.done)
	for e := range r.queue {
		added, err := r.store.Add(context.Background(), e)
		switch {
		case err != nil:
			r.lost(e, err.Error(), &r.health.Failed)
		case added:
			r.count(&r.health.Kept)
		default:
			r.count(&r.health.Duplicates)
		}
	}
}

func (r *Recorder) count(n *int) {
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	*n++
}

func (r *Recorder) lost(e Event, why string, n *int) {
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	*n++
	r.health.Losses = append(r.health.Losses, Loss{Event: e.ID, Why: why})
	if len(r.health.Losses) > lossesKept {
		r.health.Losses = r.health.Losses[len(r.health.Losses)-lossesKept:]
	}
}
