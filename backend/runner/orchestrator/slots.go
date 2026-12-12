package orchestrator

import (
	"context"
	"slices"
)

// Slot lending keeps waiting tasks from starving the tasks they wait for.
//
// The concurrency limit counts tasks that are doing work. A running task whose
// harness is blocked in Wait (through Run.Orchestrator) does no work, so it
// lends its slot to the queue for as long as at least one of its Waits is in
// progress, and takes a slot back before the last one returns. Without this, a
// parent waiting on its children could hold every slot and leave the children
// queued forever.
//
// Reclaims are served before the queue, so work already under way finishes
// first. An interrupted run (pause, cancel, timeout, shutdown) stops waiting
// for a slot and ends with it still lent; releaseLocked accounts for that.

// lend records the start of a Wait on target by en's drive gen, lending en's
// slot on the first one. It reports whether the Wait counts, so that reclaim is
// paired with it; Waits from a stale drive do not. It fails with ErrDeadlock
// when waiting on target would close a cycle of Waits.
func (e *Engine) lend(en *entry, gen uint64, target string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !en.active || en.gen != gen {
		return false, nil
	}
	if en.awaiting == nil {
		en.awaiting = map[string]int{}
	}
	en.awaiting[target]++
	if cycle := e.cycleLocked(en.snap.ID, true); cycle != nil {
		e.unawaitLocked(en, target)
		return false, deadlock(cycle)
	}
	en.waiters++
	switch {
	case en.waiters > 1:
	case en.grant != nil:
		// A reclaim is still pending: drop it; the slot simply stays lent.
		e.withdrawLocked(en)
	case !en.lent:
		en.lent = true
		e.running--
	}
	// The lent slot may let a task start, and the new wait may close a
	// deadlock through a blocked task.
	e.dispatchLocked()
	return true, nil
}

// reclaim records the end of a Wait on target by en's drive gen. When it was
// the last one, it blocks until en has a slot again or run is done.
func (e *Engine) reclaim(en *entry, gen uint64, run context.Context, target string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !en.active || en.gen != gen {
		return
	}
	e.unawaitLocked(en, target)
	en.waiters--
	for en.waiters == 0 && en.lent && run.Err() == nil {
		if en.grant == nil {
			if e.running < e.cfg.concurrency && len(e.reclaims) == 0 {
				en.lent = false
				e.running++
				return
			}
			en.grant = make(chan struct{})
			e.reclaims = append(e.reclaims, en)
		}
		grant := en.grant
		e.mu.Unlock()
		select {
		case <-grant:
		case <-run.Done():
		}
		e.mu.Lock()
		if !en.active || en.gen != gen {
			return
		}
	}
	if en.grant != nil && run.Err() != nil {
		e.withdrawLocked(en)
	}
}

// grantReclaimsLocked hands free slots to entries waiting to take theirs back.
func (e *Engine) grantReclaimsLocked() {
	for e.running < e.cfg.concurrency && len(e.reclaims) > 0 {
		en := e.reclaims[0]
		e.reclaims = slices.Delete(e.reclaims, 0, 1)
		en.lent = false
		e.running++
		close(en.grant)
		en.grant = nil
	}
}

// unawaitLocked drops one Wait by en on target.
func (e *Engine) unawaitLocked(en *entry, target string) {
	if en.awaiting[target]--; en.awaiting[target] <= 0 {
		delete(en.awaiting, target)
	}
}

// withdrawLocked cancels en's pending reclaim, waking its waiters.
func (e *Engine) withdrawLocked(en *entry) {
	if i := slices.Index(e.reclaims, en); i >= 0 {
		e.reclaims = slices.Delete(e.reclaims, i, i+1)
	}
	close(en.grant)
	en.grant = nil
}
