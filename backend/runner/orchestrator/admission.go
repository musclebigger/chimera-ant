package orchestrator

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Admission decides whether a queued task may start now, for resources the
// engine knows nothing about: Admit reserves what the task needs, Release
// gives it back when the task's run ends. It is the second plug point of the
// framework, next to Harness; without one, every task may start as soon as it
// gets a concurrency slot.
//
// Both methods are called under the engine's lock: they must be quick and
// must not call back into the engine.
type Admission interface {
	// Admit is called when task is next in line for a free slot, and again
	// each time the engine re-evaluates the queue for as long as it waits.
	//
	// nil admits the task and reserves its resources until Release. A
	// *Blocked error keeps it queued: the engine moves on to the tasks behind
	// it and retries later. Any other error fails the task permanently.
	//
	// ahead lists the queued tasks before task that are themselves waiting,
	// in queue order. Letting task take a resource one of them needs could
	// starve that task; a fair Admission returns Blocked instead.
	Admit(task Snapshot, ahead []Snapshot) error
	// Release frees what Admit reserved for the task. It is called once per
	// admitted run: when the task finishes, is paused or the engine stops.
	Release(taskID string)
}

// Blocked is the error Admission.Admit returns for a task that must wait.
type Blocked struct {
	// By lists the tasks it waits for: holders of what it needs, or tasks
	// ahead of it in the queue that need the same. The engine uses them to
	// detect deadlocks.
	By []string
	// Reason is shown in Snapshot.Blocked.
	Reason string
}

func (b *Blocked) Error() string { return "orchestrator: blocked: " + b.Reason }

// admitLocked asks the admission whether en may start.
func (e *Engine) admitLocked(en *entry, ahead []Snapshot) error {
	if e.cfg.admission == nil {
		return nil
	}
	return e.cfg.admission.Admit(en.snap.Clone(), ahead)
}

// blockLocked records why en has to wait, announcing a new reason.
func (e *Engine) blockLocked(en *entry, b *Blocked) {
	en.blockedBy = slices.Clone(b.By)
	if en.snap.Blocked != b.Reason {
		en.snap.Blocked = b.Reason
		e.saveLocked(en)
		e.emit(en.snap.ID, "blocked", []byte(b.Reason), time.Now())
	}
}

// Deadlocks.
//
// Tasks wait for each other in two ways: a queued task is blocked by the tasks
// its Admission named, and a running task's harness waits in Wait on other
// tasks. A cycle of such waits never resolves on its own. The engine breaks
// it: it fails the newest blocked task in the cycle with ErrDeadlock, which
// wakes whoever waited on it. A cycle of Waits alone has no blocked task to
// fail; then the Wait that would close it returns ErrDeadlock instead.

// waitsFor returns the tasks en is waiting for. Only edges from a complete
// dispatch pass are current, which is why cycles are searched right after one.
func (e *Engine) waitsFor(en *entry, waitsOnly bool) []string {
	switch {
	case en.active:
		return slices.Sorted(maps.Keys(en.awaiting))
	case en.queued && !waitsOnly:
		return en.blockedBy
	}
	return nil
}

// cycleLocked returns a cycle of waits through task id, or nil. With
// waitsOnly it follows Waits only.
func (e *Engine) cycleLocked(id string, waitsOnly bool) []string {
	visited := map[string]bool{}
	var path []string
	var walk func(string) bool
	walk = func(at string) bool {
		en, ok := e.tasks[at]
		if !ok {
			return false
		}
		path = append(path, at)
		for _, next := range e.waitsFor(en, waitsOnly) {
			if next == id {
				return true
			}
			if !visited[next] {
				visited[next] = true
				if walk(next) {
					return true
				}
			}
		}
		path = path[:len(path)-1]
		return false
	}
	if walk(id) {
		return path
	}
	return nil
}

// breakCycleLocked fails the newest blocked task of one wait cycle, if there
// is one, and reports whether it did. It must run right after a dispatch pass
// that evaluated every queued task.
func (e *Engine) breakCycleLocked() bool {
	for _, en := range e.queue {
		if len(en.blockedBy) == 0 {
			continue
		}
		cycle := e.cycleLocked(en.snap.ID, false)
		if cycle == nil {
			continue
		}
		var victim *entry
		for _, id := range cycle {
			if c := e.tasks[id]; c.queued && (victim == nil || c.seq > victim.seq) {
				victim = c
			}
		}
		e.dequeueLocked(victim)
		e.finishLocked(victim, StateFailed, victim.snap.Output, deadlock(cycle).Error())
		return true
	}
	return false
}

func deadlock(cycle []string) error {
	return fmt.Errorf("%w: %s -> %s", ErrDeadlock, strings.Join(cycle, " -> "), cycle[0])
}
