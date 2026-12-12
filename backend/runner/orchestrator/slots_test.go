package orchestrator_test

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"runner/orchestrator"
)

// fanOut spawns `width` children one level shallower than run.Input (a depth),
// waits for them and returns the number of tasks in its subtree. A depth of 0
// is a leaf.
func fanOut(width int) orchestrator.Harness {
	return orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		depth, _ := strconv.Atoi(string(run.Input))
		if depth == 0 {
			return orchestrator.Succeeded([]byte("1")), nil
		}
		var ids []string
		for range width {
			id, err := run.Orchestrator.Submit(orchestrator.Task{Input: []byte(strconv.Itoa(depth - 1))})
			if err != nil {
				return orchestrator.Outcome{}, err
			}
			ids = append(ids, id)
		}
		total := 1
		for _, id := range ids {
			snap, err := run.Orchestrator.Wait(ctx, id)
			if err != nil {
				return orchestrator.Outcome{}, err
			}
			n, _ := strconv.Atoi(string(snap.Output))
			total += n
		}
		return orchestrator.Succeeded([]byte(strconv.Itoa(total))), nil
	})
}

func TestWaitingParentLendsItsSlot(t *testing.T) {
	e := start(t, fanOut(3), orchestrator.WithConcurrency(1))
	snap := wait(t, e, submit(t, e, orchestrator.Task{Input: []byte("1")}))
	expectState(t, snap, orchestrator.StateSucceeded)
	if string(snap.Output) != "4" {
		t.Fatalf("subtree size %s, want 4", snap.Output)
	}
}

func TestNestedDelegationWithOneSlot(t *testing.T) {
	e := start(t, fanOut(2), orchestrator.WithConcurrency(1))
	snap := wait(t, e, submit(t, e, orchestrator.Task{Input: []byte("3")}))
	expectState(t, snap, orchestrator.StateSucceeded)
	if string(snap.Output) != "15" { // 1 + 2 + 4 + 8
		t.Fatalf("tree size %s, want 15", snap.Output)
	}
}

// gauge tracks how many tasks are doing work at once.
type gauge struct{ cur, peak atomic.Int32 }

func (g *gauge) enter() {
	n := g.cur.Add(1)
	for {
		p := g.peak.Load()
		if n <= p || g.peak.CompareAndSwap(p, n) {
			return
		}
	}
}

func (g *gauge) leave() { g.cur.Add(-1) }

func TestWorkingTasksStayWithinLimit(t *testing.T) {
	var g gauge
	h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		g.enter()
		defer g.leave()
		time.Sleep(5 * time.Millisecond)
		if run.Meta["role"] != "parent" {
			return orchestrator.Succeeded(nil), nil
		}
		var ids []string
		for range 3 {
			id, err := run.Orchestrator.Submit(orchestrator.Task{})
			if err != nil {
				return orchestrator.Outcome{}, err
			}
			ids = append(ids, id)
		}
		for _, id := range ids {
			g.leave() // waiting is not working
			_, err := run.Orchestrator.Wait(ctx, id)
			g.enter()
			if err != nil {
				return orchestrator.Outcome{}, err
			}
			time.Sleep(5 * time.Millisecond)
		}
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(2))
	var parents []string
	for range 4 {
		parents = append(parents, submit(t, e, orchestrator.Task{Meta: map[string]string{"role": "parent"}}))
	}
	for _, id := range parents {
		expectState(t, wait(t, e, id), orchestrator.StateSucceeded)
	}
	if p := g.peak.Load(); p > 2 {
		t.Fatalf("%d tasks worked at once under a limit of 2", p)
	}
}

// TestInterruptedWaitKeepsSlotAccounting interrupts a parent while it is
// waiting with its slot lent out, then checks that exactly one slot exists:
// a leaked slot would block the probes, a double-freed one would let two run.
func TestInterruptedWaitKeepsSlotAccounting(t *testing.T) {
	for _, tc := range []struct {
		name      string
		interrupt func(e *orchestrator.Engine, parent string) error
		timeout   time.Duration
		final     orchestrator.State
		cause     error
	}{
		{"pause", (*orchestrator.Engine).Pause, 0, orchestrator.StatePaused, orchestrator.CausePaused},
		{"cancel", (*orchestrator.Engine).Cancel, 0, orchestrator.StateCancelled, orchestrator.CauseCancelled},
		{"timeout", nil, 80 * time.Millisecond, orchestrator.StateTimedOut, orchestrator.CauseTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var g gauge
			childRunning := make(chan string, 1)
			waitErr := make(chan error, 1)
			h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
				switch run.Meta["role"] {
				case "parent":
					id, err := run.Orchestrator.Submit(orchestrator.Task{Meta: map[string]string{"role": "child"}})
					if err != nil {
						return orchestrator.Outcome{}, err
					}
					_, err = run.Orchestrator.Wait(ctx, id)
					waitErr <- err
					return orchestrator.Outcome{}, err
				case "child": // holds the only slot until cancelled
					childRunning <- run.TaskID
					<-ctx.Done()
					return orchestrator.Outcome{}, ctx.Err()
				default: // probe
					g.enter()
					defer g.leave()
					time.Sleep(10 * time.Millisecond)
					return orchestrator.Succeeded(nil), nil
				}
			})
			e := start(t, h, orchestrator.WithConcurrency(1))

			parent := submit(t, e, orchestrator.Task{Timeout: tc.timeout, Meta: map[string]string{"role": "parent"}})
			child := <-childRunning // the parent lent its slot to the child
			if tc.interrupt != nil {
				if err := tc.interrupt(e, parent); err != nil {
					t.Fatal(err)
				}
			}
			if err := <-waitErr; !errors.Is(err, tc.cause) {
				t.Fatalf("parent's Wait returned %v, want %v", err, tc.cause)
			}
			waitState(t, e, parent, tc.final)
			if err := e.Cancel(child); err != nil {
				t.Fatal(err)
			}
			wait(t, e, child)

			var probes []string
			for range 3 {
				probes = append(probes, submit(t, e, orchestrator.Task{}))
			}
			for _, id := range probes {
				expectState(t, wait(t, e, id), orchestrator.StateSucceeded)
			}
			if p := g.peak.Load(); p != 1 {
				t.Fatalf("probes peaked at %d concurrent, want 1", p)
			}
		})
	}
}

func TestWaitOnFinishedTaskReturnsAtOnce(t *testing.T) {
	h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		if run.Meta["role"] != "parent" {
			return orchestrator.Succeeded([]byte("child")), nil
		}
		id, err := run.Orchestrator.Submit(orchestrator.Task{})
		if err != nil {
			return orchestrator.Outcome{}, err
		}
		if _, err := run.Orchestrator.Wait(ctx, id); err != nil {
			return orchestrator.Outcome{}, err
		}
		snap, err := run.Orchestrator.Wait(ctx, id) // already finished
		return orchestrator.Succeeded(snap.Output), err
	})
	e := start(t, h, orchestrator.WithConcurrency(1))
	snap := wait(t, e, submit(t, e, orchestrator.Task{Meta: map[string]string{"role": "parent"}}))
	expectState(t, snap, orchestrator.StateSucceeded)
	if string(snap.Output) != "child" {
		t.Fatalf("output %q", snap.Output)
	}
}
