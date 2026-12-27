// Package runner runs collaborations of an assembled unit (see factory): it is
// what runs their rounds. A round runs as soon as its collaboration starts it,
// at most a set number at a time, and a round whose workspace writes overlap
// those of a running round, or of a round started before it that still waits,
// waits its turn. Rounds are not retried: harnesses retry their own transient
// failures, so a round that fails has failed.
package runner

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"time"

	"factory"
)

// Options say how the rounds of a collaboration run.
type Options struct {
	// Concurrency caps how many rounds run at once. 0 means 4.
	Concurrency int
}

const defaultConcurrency = 4

// Event is something that happened in a collaboration. Collaboration is the
// ID of the collaboration it happened in, for each of its events. Round and
// Agent are
// "" for the collaboration's own events, its A2A events
// (collaboration.EventA2A), and name the round and the agent taking it for a
// round's: "blocked" when it has to wait for write access (the data says for
// whom), "state.running" when it starts, "state.succeeded", "state.failed" or
// "state.cancelled" when it ends, and whatever its harness reports in
// between, such as harness.EventText and harness.EventTool.
type Event struct {
	Collaboration string
	Round         string
	Agent         string
	Kind          string
	Data          []byte
	Time          time.Time
}

// Collaborate runs the collaboration with the given ID of u's team (see
// factory.Unit.Collaborate) and returns entry's answer to input. Its events go
// to emit, one at a time, in the order they happen. Cancelling ctx, or its
// deadline passing, stops the rounds in flight and makes Collaborate fail with
// ctx's cause. Collaborate returns once no round runs any more.
func Collaborate(ctx context.Context, u *factory.Unit, id, entry, input string, opts Options, emit func(Event)) (string, error) {
	switch {
	case u == nil:
		return "", errors.New("runner: nil unit")
	case opts.Concurrency < 0:
		return "", errors.New("runner: negative concurrency")
	}
	var mu sync.Mutex
	report := func(ev Event) {
		mu.Lock()
		defer mu.Unlock()
		ev.Collaboration, ev.Time = id, time.Now().UTC()
		emit(ev)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	rs := &rounds{
		ctx:    ctx,
		u:      u,
		slots:  make(chan struct{}, cmp.Or(opts.Concurrency, defaultConcurrency)),
		locks:  newWriteLocks(),
		report: report,
		all:    map[string]*round{},
	}
	defer rs.wg.Wait()
	defer cancel(errors.New("runner: the collaboration is over"))
	return u.Collaborate(ctx, id, rs, func(kind string, data []byte) {
		report(Event{Kind: kind, Data: data})
	}, entry, input)
}
