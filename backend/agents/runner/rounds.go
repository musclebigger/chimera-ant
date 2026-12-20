package runner

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"collaboration"
	"factory"
)

// rounds runs the rounds of one collaboration, each in a goroutine of its own.
type rounds struct {
	ctx    context.Context // the collaboration's: done stops every round
	u      *factory.Unit
	slots  chan struct{} // holds a token for every running round
	locks  *writeLocks
	report func(Event)
	wg     sync.WaitGroup

	mu  sync.Mutex
	all map[string]*round
}

type round struct {
	cancel context.CancelFunc
	done   chan struct{} // closed once result is set
	result collaboration.Result
}

// Start queues r for write access at once, so that rounds take turns in the
// order they are started, and runs it once it has its turn and a slot. Once
// the collaboration is done, it starts nothing and fails with the cause.
func (rs *rounds) Start(r collaboration.Round) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.ctx.Err() != nil {
		return context.Cause(rs.ctx)
	}
	if _, ok := rs.all[r.ID]; ok {
		return fmt.Errorf("runner: round %s started twice", r.ID)
	}
	ctx, cancel := context.WithCancel(rs.ctx)
	rd := &round{cancel: cancel, done: make(chan struct{})}
	rs.all[r.ID] = rd
	turn, by := rs.locks.queue(r.ID, rs.u.Files(r.Agent))
	if len(by) > 0 {
		rs.report(Event{Round: r.ID, Agent: r.Agent, Kind: "blocked", Data: []byte("waiting for write access held by " + strings.Join(by, ", "))})
	}
	rs.wg.Go(func() {
		defer cancel()
		rd.result = rs.run(ctx, r, turn)
		close(rd.done)
	})
	return nil
}

// run runs r once it has its turn and a slot, and returns how it ended. It
// reports the state the round ended in before giving back its access and its
// slot, so that a round ends before the rounds waiting for it start.
func (rs *rounds) run(ctx context.Context, r collaboration.Round, turn *waiter) collaboration.Result {
	end := func(state string, result collaboration.Result) collaboration.Result {
		rs.report(Event{Round: r.ID, Agent: r.Agent, Kind: "state." + state})
		return result
	}
	fail := func(err error) collaboration.Result {
		state := "failed"
		if ctx.Err() != nil {
			state, err = "cancelled", context.Cause(ctx)
		}
		return end(state, collaboration.Result{Failure: state + ": " + err.Error()})
	}
	if err := rs.locks.wait(ctx, turn); err != nil {
		return fail(err)
	}
	defer rs.locks.release(r.ID)
	select {
	case rs.slots <- struct{}{}:
		defer func() { <-rs.slots }()
	case <-ctx.Done():
		return fail(context.Cause(ctx))
	}
	if ctx.Err() != nil { // done as the turn or the slot came: start nothing more
		return fail(context.Cause(ctx))
	}
	rs.report(Event{Round: r.ID, Agent: r.Agent, Kind: "state.running"})
	out, err := rs.u.RunRound(ctx, r, func(kind string, data []byte) {
		rs.report(Event{Round: r.ID, Agent: r.Agent, Kind: kind, Data: data})
	})
	if err != nil {
		return fail(err)
	}
	return end("succeeded", collaboration.Result{Succeeded: true, Output: string(out)})
}

// Wait returns how the round with the given ID ended, unless the
// collaboration or ctx is done, which also stops the round: then it fails with
// the cause, so that the collaboration ends for that cause rather than going
// on with the round's failure.
func (rs *rounds) Wait(ctx context.Context, id string) (collaboration.Result, error) {
	rs.mu.Lock()
	rd, ok := rs.all[id]
	rs.mu.Unlock()
	if !ok {
		return collaboration.Result{}, fmt.Errorf("runner: no round %s", id)
	}
	select {
	case <-rd.done:
	case <-ctx.Done():
		return collaboration.Result{}, context.Cause(ctx)
	}
	if rs.ctx.Err() != nil {
		return collaboration.Result{}, context.Cause(rs.ctx)
	}
	return rd.result, nil
}

func (rs *rounds) Cancel(id string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rd, ok := rs.all[id]; ok {
		rd.cancel()
	}
}

// Resumable reports false: a collaboration runs once, and nothing picks it up
// after an interruption, so the rounds it has in flight are always cancelled.
func (*rounds) Resumable(error) bool { return false }
