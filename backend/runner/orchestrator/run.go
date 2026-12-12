package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// enqueueLocked inserts en into the wait queue behind every entry of equal or
// higher priority (lower Priority value) that was queued before it.
func (e *Engine) enqueueLocked(en *entry) {
	e.seq++
	en.seq = e.seq
	en.queued = true
	i, _ := slices.BinarySearchFunc(e.queue, en, func(q, target *entry) int {
		if q.snap.Priority != target.snap.Priority {
			return q.snap.Priority - target.snap.Priority
		}
		if q.seq < target.seq {
			return -1
		}
		return 1
	})
	e.queue = slices.Insert(e.queue, i, en)
}

// dequeueLocked removes en from the wait queue, dropping why it was waiting.
func (e *Engine) dequeueLocked(en *entry) {
	if !en.queued {
		return
	}
	en.queued = false
	en.blockedBy = nil
	en.snap.Blocked = ""
	if i := slices.Index(e.queue, en); i >= 0 {
		e.queue = slices.Delete(e.queue, i, i+1)
	}
}

// dispatchLocked fills free concurrency slots: first for running tasks taking
// back a lent slot, then from the queue. Whenever a pass has evaluated every
// queued task, the wait graph is current, so a deadlock found then is real;
// breaking it can unblock others, hence another pass.
func (e *Engine) dispatchLocked() {
	e.grantReclaimsLocked()
	for e.phase == phaseRunning && e.dispatchPassLocked() && e.breakCycleLocked() {
	}
}

// dispatchPassLocked walks the queue in order and starts every task that
// Admission admits while slots last; a task that must wait stays queued and
// the walk moves on, so it holds up only tasks competing for the same
// resources. It reports whether it evaluated the whole queue.
func (e *Engine) dispatchPassLocked() bool {
	var ahead []Snapshot // waiting tasks before the one being evaluated
	for i := 0; i < len(e.queue); {
		if e.running >= e.cfg.concurrency {
			return false
		}
		en := e.queue[i]
		if !en.snap.DeadlineAt.IsZero() && !time.Now().Before(en.snap.DeadlineAt) {
			e.dequeueLocked(en)
			e.finishLocked(en, StateTimedOut, en.snap.Output, CauseTimeout.Error())
			continue
		}
		if err := e.admitLocked(en, ahead); err != nil {
			var blocked *Blocked
			if errors.As(err, &blocked) {
				e.blockLocked(en, blocked)
				ahead = append(ahead, en.snap.Clone())
				i++
				continue
			}
			e.dequeueLocked(en)
			e.finishLocked(en, StateFailed, en.snap.Output, err.Error())
			continue
		}
		e.dequeueLocked(en)
		e.startLocked(en)
	}
	return true
}

// startLocked gives en a slot and starts driving it.
func (e *Engine) startLocked(en *entry) {
	if en.snap.StartedAt.IsZero() {
		en.snap.StartedAt = time.Now()
		if en.snap.Timeout > 0 {
			en.snap.DeadlineAt = en.snap.StartedAt.Add(en.snap.Timeout)
		}
	}
	if en.snap.Attempt == 0 {
		en.snap.Attempt = 1
	}

	ctx, cancel := context.WithCancelCause(e.root)
	en.active = true
	en.cancel = cancel
	en.gen++
	en.intent = intentNone
	en.resumeOnPark = false
	e.running++
	e.setStateLocked(en, StateRunning)

	gen := en.gen
	e.wg.Go(func() { e.drive(ctx, en, gen) })
}

// releaseLocked ends en's drive after its state has been settled and frees its
// slot, unless the slot is lent out, in which case it was freed when lent.
// State change and release happen in one critical section so a concurrent
// Resume can never see a half-released entry.
func (e *Engine) releaseLocked(en *entry) {
	en.active = false
	en.cancel(nil)
	en.cancel = nil
	if en.grant != nil {
		e.withdrawLocked(en)
	}
	if !en.lent {
		e.running--
	}
	en.lent = false
	en.waiters = 0
	en.awaiting = nil
	if e.cfg.admission != nil {
		e.cfg.admission.Release(en.snap.ID)
	}
	e.dispatchLocked()
}

// drive runs attempts for en until it finishes, is paused, or the engine stops.
func (e *Engine) drive(ctx context.Context, en *entry, gen uint64) {
	e.mu.Lock()
	deadline := en.snap.DeadlineAt
	e.mu.Unlock()
	if !deadline.IsZero() {
		timer := time.AfterFunc(time.Until(deadline), func() { e.expire(en, gen) })
		defer timer.Stop()
	}

	for {
		e.mu.Lock()
		if ctx.Err() != nil {
			e.interruptLocked(en, en.snap.Output)
			e.mu.Unlock()
			return
		}
		run := e.runFor(ctx, en)
		e.mu.Unlock()

		out, err := e.invoke(ctx, run)

		e.mu.Lock()
		if err == nil && out.State == StateSucceeded {
			e.finishLocked(en, StateSucceeded, out.Output, "")
			e.releaseLocked(en)
			e.mu.Unlock()
			return
		}
		if ctx.Err() != nil {
			e.interruptLocked(en, out.Output)
			e.mu.Unlock()
			return
		}

		retryable, msg := out.Retryable, ""
		if err != nil {
			retryable, msg = !errors.Is(err, ErrPermanent), err.Error()
		}
		if !retryable || en.snap.Attempt >= e.attemptBudget(en) {
			e.finishLocked(en, StateFailed, out.Output, msg)
			e.releaseLocked(en)
			e.mu.Unlock()
			return
		}
		failed := en.snap.Attempt
		en.snap.Attempt++
		en.snap.Output, en.snap.Err = out.Output, msg
		e.saveLocked(en)
		e.emit(en.snap.ID, "retry", nil, time.Now())
		e.mu.Unlock()

		sleep(ctx, e.cfg.backoff(failed))
	}
}

// interruptLocked settles an entry whose attempt context was cancelled. The
// recorded intent decides the outcome; with no intent the cancellation came
// from Shutdown and the task is left queued for a future engine to pick up.
func (e *Engine) interruptLocked(en *entry, output []byte) {
	switch en.intent {
	case intentPause:
		en.snap.Output = output
		if en.resumeOnPark {
			e.enqueueLocked(en)
			e.setStateLocked(en, StateQueued)
		} else {
			e.setStateLocked(en, StatePaused)
		}
	case intentCancel:
		e.finishLocked(en, StateCancelled, output, CauseCancelled.Error())
	case intentTimeout:
		e.finishLocked(en, StateTimedOut, output, CauseTimeout.Error())
	default:
		en.snap.Output = output
		e.setStateLocked(en, StateQueued)
	}
	e.releaseLocked(en)
}

// expire fires at a task's deadline. gen fences off timers left over from an
// earlier drive of the same entry.
func (e *Engine) expire(en *entry, gen uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !en.active || en.gen != gen || en.intent == intentCancel || en.intent == intentTimeout {
		return
	}
	en.intent = intentTimeout
	e.setStateLocked(en, StateSettling)
	en.cancel(CauseTimeout)
}

func (e *Engine) attemptBudget(en *entry) int {
	if en.snap.MaxAttempts > 0 {
		return en.snap.MaxAttempts
	}
	return e.cfg.maxAttempts
}

func (e *Engine) runFor(ctx context.Context, en *entry) Run {
	id := en.snap.ID
	return Run{
		TaskID:  id,
		Attempt: en.snap.Attempt,
		Input:   slices.Clone(en.snap.Input),
		Meta:    en.snap.clone().Meta,
		Emit: func(kind string, data []byte) {
			e.emit(id, kind, slices.Clone(data), time.Now())
		},
		Orchestrator: scoped{e: e, en: en, gen: en.gen, run: ctx},
	}
}

// invoke calls the harness, converting a panic into a permanent failure.
func (e *Engine) invoke(ctx context.Context, run Run) (out Outcome, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = Outcome{State: StateFailed}, fmt.Errorf("harness panic: %v: %w", r, ErrPermanent)
		}
	}()
	return e.h.Run(ctx, run)
}

func sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}
