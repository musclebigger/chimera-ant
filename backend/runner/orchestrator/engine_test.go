package orchestrator_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"runner/orchestrator"
	"runner/orchestrator/internal/memstore"
)

const testTimeout = 5 * time.Second

// ---- helpers ---------------------------------------------------------------

func start(t *testing.T, h orchestrator.Harness, opts ...orchestrator.Option) *orchestrator.Engine {
	t.Helper()
	e, err := orchestrator.New(h, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shutdown(t, e) })
	return e
}

func shutdown(t *testing.T, e *orchestrator.Engine) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if err := e.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func submit(t *testing.T, o orchestrator.Orchestrator, task orchestrator.Task) string {
	t.Helper()
	id, err := o.Submit(task)
	if err != nil {
		t.Fatalf("submit %q: %v", task.ID, err)
	}
	return id
}

func wait(t *testing.T, o orchestrator.Orchestrator, id string) orchestrator.Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	snap, err := o.Wait(ctx, id)
	if err != nil {
		t.Fatalf("wait %s: %v (state %s)", id, err, snap.State)
	}
	return snap
}

func waitState(t *testing.T, o orchestrator.Orchestrator, id string, want orchestrator.State) orchestrator.Snapshot {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for {
		snap, ok := o.Get(id)
		if ok && snap.State == want {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s: state %s, want %s", id, snap.State, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func expectState(t *testing.T, snap orchestrator.Snapshot, want orchestrator.State) {
	t.Helper()
	if snap.State != want {
		t.Fatalf("task %s: state %s (err %q), want %s", snap.ID, snap.State, snap.Err, want)
	}
}

// succeed is a harness that echoes its input.
var succeed = orchestrator.HarnessFunc(func(_ context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	return orchestrator.Succeeded(run.Input), nil
})

// blocker blocks every attempt until its context is cancelled and records why.
type blocker struct {
	started chan string // receives the task ID as each attempt starts
	mu      sync.Mutex
	causes  []error
}

func newBlocker() *blocker { return &blocker{started: make(chan string, 64)} }

func (b *blocker) Run(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	b.started <- run.TaskID
	<-ctx.Done()
	b.mu.Lock()
	b.causes = append(b.causes, context.Cause(ctx))
	b.mu.Unlock()
	return orchestrator.Outcome{}, ctx.Err()
}

func (b *blocker) awaitStart(t *testing.T) string {
	t.Helper()
	select {
	case id := <-b.started:
		return id
	case <-time.After(testTimeout):
		t.Fatal("no attempt started")
		return ""
	}
}

func (b *blocker) lastCause() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.causes) == 0 {
		return nil
	}
	return b.causes[len(b.causes)-1]
}

// ---- basic execution -------------------------------------------------------

func TestRunSucceeds(t *testing.T) {
	e := start(t, succeed)
	id := submit(t, e, orchestrator.Task{Input: []byte("hello")})
	snap := wait(t, e, id)
	expectState(t, snap, orchestrator.StateSucceeded)
	if string(snap.Output) != "hello" || snap.Attempt != 1 {
		t.Fatalf("output %q attempt %d", snap.Output, snap.Attempt)
	}
	if snap.StartedAt.IsZero() || snap.EndedAt.IsZero() || snap.EndedAt.Before(snap.StartedAt) {
		t.Fatalf("bad timestamps: started %v ended %v", snap.StartedAt, snap.EndedAt)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	var cur, peak atomic.Int32
	h := orchestrator.HarnessFunc(func(context.Context, orchestrator.Run) (orchestrator.Outcome, error) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		cur.Add(-1)
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(2))
	var ids []string
	for range 6 {
		ids = append(ids, submit(t, e, orchestrator.Task{}))
	}
	for _, id := range ids {
		expectState(t, wait(t, e, id), orchestrator.StateSucceeded)
	}
	if got := peak.Load(); got != 2 {
		t.Fatalf("peak concurrency %d, want 2", got)
	}
}

func TestPriorityOrder(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var order []string
	h := orchestrator.HarnessFunc(func(_ context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		mu.Lock()
		order = append(order, run.TaskID)
		mu.Unlock()
		if run.TaskID == "gate" {
			<-release
		}
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(1))
	submit(t, e, orchestrator.Task{ID: "gate"})
	waitState(t, e, "gate", orchestrator.StateRunning)
	for _, task := range []orchestrator.Task{
		{ID: "low", Priority: 5},
		{ID: "high1", Priority: 0},
		{ID: "mid", Priority: 1},
		{ID: "high2", Priority: 0},
	} {
		submit(t, e, task)
	}
	close(release)
	wait(t, e, "low")
	want := []string{"gate", "high1", "high2", "mid", "low"}
	if !slices.Equal(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
}

// ---- retries ---------------------------------------------------------------

func TestRetryThenSucceeds(t *testing.T) {
	var retries atomic.Int32
	h := orchestrator.HarnessFunc(func(_ context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		if run.Attempt < 3 {
			return orchestrator.Outcome{}, errors.New("flaky")
		}
		return orchestrator.Succeeded([]byte("ok")), nil
	})
	e := start(t, h,
		orchestrator.WithMaxAttempts(3),
		orchestrator.WithBackoff(func(int) time.Duration { return 0 }),
		orchestrator.WithEventSink(func(ev orchestrator.Event) {
			if ev.Kind == "retry" {
				retries.Add(1)
			}
		}))
	id := submit(t, e, orchestrator.Task{})
	snap := wait(t, e, id)
	expectState(t, snap, orchestrator.StateSucceeded)
	if snap.Attempt != 3 {
		t.Fatalf("attempt %d, want 3", snap.Attempt)
	}
	shutdown(t, e) // drain the event sink
	if got := retries.Load(); got != 2 {
		t.Fatalf("retry events %d, want 2", got)
	}
}

func TestPermanentErrorIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	h := orchestrator.HarnessFunc(func(context.Context, orchestrator.Run) (orchestrator.Outcome, error) {
		calls.Add(1)
		return orchestrator.Outcome{}, fmt.Errorf("bad input: %w", orchestrator.ErrPermanent)
	})
	e := start(t, h, orchestrator.WithMaxAttempts(5), orchestrator.WithBackoff(func(int) time.Duration { return 0 }))
	snap := wait(t, e, submit(t, e, orchestrator.Task{}))
	expectState(t, snap, orchestrator.StateFailed)
	if calls.Load() != 1 || !strings.Contains(snap.Err, "bad input") {
		t.Fatalf("calls %d err %q", calls.Load(), snap.Err)
	}
}

func TestNonRetryableOutcomeIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	h := orchestrator.HarnessFunc(func(context.Context, orchestrator.Run) (orchestrator.Outcome, error) {
		calls.Add(1)
		return orchestrator.Failed([]byte("nope"), false), nil
	})
	e := start(t, h, orchestrator.WithMaxAttempts(5))
	snap := wait(t, e, submit(t, e, orchestrator.Task{}))
	expectState(t, snap, orchestrator.StateFailed)
	if calls.Load() != 1 || string(snap.Output) != "nope" {
		t.Fatalf("calls %d output %q", calls.Load(), snap.Output)
	}
}

func TestTaskAttemptBudgetOverridesEngine(t *testing.T) {
	var calls atomic.Int32
	h := orchestrator.HarnessFunc(func(context.Context, orchestrator.Run) (orchestrator.Outcome, error) {
		calls.Add(1)
		return orchestrator.Failed(nil, true), nil
	})
	e := start(t, h, orchestrator.WithMaxAttempts(5), orchestrator.WithBackoff(func(int) time.Duration { return 0 }))
	snap := wait(t, e, submit(t, e, orchestrator.Task{MaxAttempts: 2}))
	expectState(t, snap, orchestrator.StateFailed)
	if calls.Load() != 2 || snap.Attempt != 2 {
		t.Fatalf("calls %d attempt %d, want 2 and 2", calls.Load(), snap.Attempt)
	}
}

func TestPanicFailsWithoutRetry(t *testing.T) {
	var calls atomic.Int32
	h := orchestrator.HarnessFunc(func(context.Context, orchestrator.Run) (orchestrator.Outcome, error) {
		calls.Add(1)
		panic("boom")
	})
	e := start(t, h, orchestrator.WithMaxAttempts(3))
	snap := wait(t, e, submit(t, e, orchestrator.Task{}))
	expectState(t, snap, orchestrator.StateFailed)
	if calls.Load() != 1 || !strings.Contains(snap.Err, "boom") {
		t.Fatalf("calls %d err %q", calls.Load(), snap.Err)
	}
}

// ---- pause / resume / cancel ----------------------------------------------

func TestPauseInterruptsAndResumeReinvokes(t *testing.T) {
	var calls atomic.Int32
	var pauseCause atomic.Value
	running := make(chan struct{}, 1)
	h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		if calls.Add(1) == 1 {
			running <- struct{}{}
			<-ctx.Done()
			pauseCause.Store(context.Cause(ctx))
			return orchestrator.Outcome{}, ctx.Err()
		}
		return orchestrator.Succeeded([]byte("attempt " + strconv.Itoa(run.Attempt))), nil
	})
	e := start(t, h)
	id := submit(t, e, orchestrator.Task{})
	<-running
	if err := e.Pause(id); err != nil {
		t.Fatal(err)
	}
	paused := waitState(t, e, id, orchestrator.StatePaused)
	if !errors.Is(pauseCause.Load().(error), orchestrator.CausePaused) {
		t.Fatalf("cause %v, want CausePaused", pauseCause.Load())
	}
	if paused.Attempt != 1 {
		t.Fatalf("attempt after pause %d, want 1", paused.Attempt)
	}
	if err := e.Resume(id); err != nil {
		t.Fatal(err)
	}
	snap := wait(t, e, id)
	expectState(t, snap, orchestrator.StateSucceeded)
	if string(snap.Output) != "attempt 1" || calls.Load() != 2 {
		t.Fatalf("output %q calls %d: a pause must not consume an attempt", snap.Output, calls.Load())
	}
}

func TestPauseQueuedTaskHoldsIt(t *testing.T) {
	release := make(chan struct{})
	h := orchestrator.HarnessFunc(func(_ context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		if run.TaskID == "gate" {
			<-release
		}
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(1))
	submit(t, e, orchestrator.Task{ID: "gate"})
	waitState(t, e, "gate", orchestrator.StateRunning)
	submit(t, e, orchestrator.Task{ID: "held"})
	if err := e.Pause("held"); err != nil {
		t.Fatal(err)
	}
	expectState(t, mustGet(t, e, "held"), orchestrator.StatePaused)
	close(release)
	wait(t, e, "gate")
	expectState(t, mustGet(t, e, "held"), orchestrator.StatePaused) // the freed slot was not given to it
	if err := e.Resume("held"); err != nil {
		t.Fatal(err)
	}
	expectState(t, wait(t, e, "held"), orchestrator.StateSucceeded)
}

func TestResumeWhilePausePending(t *testing.T) {
	var calls atomic.Int32
	running := make(chan struct{}, 1)
	h := orchestrator.HarnessFunc(func(ctx context.Context, _ orchestrator.Run) (orchestrator.Outcome, error) {
		if calls.Add(1) == 1 {
			running <- struct{}{}
			<-ctx.Done()
			time.Sleep(30 * time.Millisecond) // slow to wind down
			return orchestrator.Outcome{}, ctx.Err()
		}
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h)
	id := submit(t, e, orchestrator.Task{})
	<-running
	if err := e.Pause(id); err != nil {
		t.Fatal(err)
	}
	if err := e.Resume(id); err != nil { // the attempt is still winding down
		t.Fatalf("resume during pending pause: %v", err)
	}
	expectState(t, wait(t, e, id), orchestrator.StateSucceeded)
	if calls.Load() != 2 {
		t.Fatalf("calls %d, want 2", calls.Load())
	}
}

func TestCancelRunning(t *testing.T) {
	b := newBlocker()
	e := start(t, b)
	id := submit(t, e, orchestrator.Task{})
	b.awaitStart(t)
	if err := e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	snap := wait(t, e, id)
	expectState(t, snap, orchestrator.StateCancelled)
	if !errors.Is(b.lastCause(), orchestrator.CauseCancelled) {
		t.Fatalf("cause %v, want CauseCancelled", b.lastCause())
	}
	if err := e.Cancel(id); !errors.Is(err, orchestrator.ErrTerminal) {
		t.Fatalf("second cancel: %v, want ErrTerminal", err)
	}
	if err := e.Resume(id); !errors.Is(err, orchestrator.ErrTerminal) {
		t.Fatalf("resume cancelled: %v, want ErrTerminal", err)
	}
}

func TestCancelAfterPauseRequestWins(t *testing.T) {
	b := newBlocker()
	e := start(t, b)
	id := submit(t, e, orchestrator.Task{})
	b.awaitStart(t)
	if err := e.Pause(id); err != nil {
		t.Fatal(err)
	}
	if err := e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	expectState(t, wait(t, e, id), orchestrator.StateCancelled)
}

func TestCancelQueuedNeverRuns(t *testing.T) {
	release := make(chan struct{})
	var ranHeld atomic.Bool
	h := orchestrator.HarnessFunc(func(_ context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		switch run.TaskID {
		case "gate":
			<-release
		case "held":
			ranHeld.Store(true)
		}
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(1))
	submit(t, e, orchestrator.Task{ID: "gate"})
	waitState(t, e, "gate", orchestrator.StateRunning)
	submit(t, e, orchestrator.Task{ID: "held"})
	if err := e.Cancel("held"); err != nil {
		t.Fatal(err)
	}
	expectState(t, wait(t, e, "held"), orchestrator.StateCancelled)
	close(release)
	wait(t, e, "gate")
	if ranHeld.Load() {
		t.Fatal("cancelled queued task ran")
	}
}

func TestFinishedWorkIsNeverDiscarded(t *testing.T) {
	started := make(chan struct{}, 1)
	h := orchestrator.HarnessFunc(func(ctx context.Context, _ orchestrator.Run) (orchestrator.Outcome, error) {
		started <- struct{}{}
		<-ctx.Done()
		return orchestrator.Succeeded([]byte("done anyway")), nil
	})
	e := start(t, h)
	id := submit(t, e, orchestrator.Task{})
	<-started
	if err := e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	expectState(t, wait(t, e, id), orchestrator.StateSucceeded)
}

// ---- deadlines -------------------------------------------------------------

func TestTimeoutSettlesThenTimesOut(t *testing.T) {
	var mu sync.Mutex
	var kinds []string
	b := newBlocker()
	e := start(t, b, orchestrator.WithEventSink(func(ev orchestrator.Event) {
		mu.Lock()
		kinds = append(kinds, ev.Kind)
		mu.Unlock()
	}))
	id := submit(t, e, orchestrator.Task{Timeout: 60 * time.Millisecond})
	snap := wait(t, e, id)
	expectState(t, snap, orchestrator.StateTimedOut)
	if !errors.Is(b.lastCause(), orchestrator.CauseTimeout) {
		t.Fatalf("cause %v, want CauseTimeout", b.lastCause())
	}
	if snap.DeadlineAt.Sub(snap.StartedAt) != 60*time.Millisecond {
		t.Fatalf("deadline not anchored on first start")
	}
	shutdown(t, e)
	want := []string{"state.queued", "state.running", "state.settling", "state.timed_out"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("events %v, want %v", kinds, want)
	}
}

func TestTimeoutSpansRetries(t *testing.T) {
	h := orchestrator.HarnessFunc(func(context.Context, orchestrator.Run) (orchestrator.Outcome, error) {
		return orchestrator.Outcome{}, errors.New("still failing")
	})
	e := start(t, h,
		orchestrator.WithMaxAttempts(1000),
		orchestrator.WithBackoff(func(int) time.Duration { return 15 * time.Millisecond }))
	snap := wait(t, e, submit(t, e, orchestrator.Task{Timeout: 100 * time.Millisecond}))
	expectState(t, snap, orchestrator.StateTimedOut)
	if snap.Attempt < 2 {
		t.Fatalf("attempt %d: expected several retries inside the deadline", snap.Attempt)
	}
}

func TestResumeAfterDeadlineTimesOut(t *testing.T) {
	b := newBlocker()
	e := start(t, b)
	id := submit(t, e, orchestrator.Task{Timeout: 50 * time.Millisecond})
	b.awaitStart(t)
	if err := e.Pause(id); err != nil {
		t.Fatal(err)
	}
	waitState(t, e, id, orchestrator.StatePaused)
	time.Sleep(80 * time.Millisecond)
	if err := e.Resume(id); err != nil {
		t.Fatal(err)
	}
	expectState(t, wait(t, e, id), orchestrator.StateTimedOut)
}

// ---- cross-task orchestration ----------------------------------------------

func TestCrossTaskSpawnAndWait(t *testing.T) {
	h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		n, _ := strconv.Atoi(string(run.Input))
		if run.Meta["role"] != "parent" {
			return orchestrator.Succeeded([]byte(strconv.Itoa(n * n))), nil
		}
		var children []string
		for i := 1; i <= n; i++ {
			id, err := run.Orchestrator.Submit(orchestrator.Task{Input: []byte(strconv.Itoa(i))})
			if err != nil {
				return orchestrator.Outcome{}, err
			}
			children = append(children, id)
		}
		sum := 0
		for _, id := range children {
			snap, err := run.Orchestrator.Wait(ctx, id)
			if err != nil {
				return orchestrator.Outcome{}, err
			}
			v, _ := strconv.Atoi(string(snap.Output))
			sum += v
		}
		return orchestrator.Succeeded([]byte(strconv.Itoa(sum))), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(4))
	parent := submit(t, e, orchestrator.Task{Input: []byte("3"), Meta: map[string]string{"role": "parent"}})
	snap := wait(t, e, parent)
	expectState(t, snap, orchestrator.StateSucceeded)
	if string(snap.Output) != "14" { // 1 + 4 + 9
		t.Fatalf("output %q, want 14", snap.Output)
	}
	var children int
	for _, s := range e.List() {
		if s.Parent == parent {
			children++
			expectState(t, s, orchestrator.StateSucceeded)
		}
	}
	if children != 3 {
		t.Fatalf("children %d, want 3", children)
	}
}

func TestCrossTaskControl(t *testing.T) {
	childStarted := make(chan struct{}, 1)
	h := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		if run.Meta["role"] == "worker" {
			childStarted <- struct{}{}
			<-ctx.Done()
			return orchestrator.Outcome{}, ctx.Err()
		}
		// supervisor: start a worker, then stop it
		id, err := run.Orchestrator.Submit(orchestrator.Task{Meta: map[string]string{"role": "worker"}})
		if err != nil {
			return orchestrator.Outcome{}, err
		}
		<-childStarted
		if err := run.Orchestrator.Cancel(id); err != nil {
			return orchestrator.Outcome{}, err
		}
		snap, err := run.Orchestrator.Wait(ctx, id)
		if err != nil {
			return orchestrator.Outcome{}, err
		}
		return orchestrator.Succeeded([]byte(snap.State.String())), nil
	})
	e := start(t, h, orchestrator.WithConcurrency(2))
	snap := wait(t, e, submit(t, e, orchestrator.Task{Meta: map[string]string{"role": "supervisor"}}))
	expectState(t, snap, orchestrator.StateSucceeded)
	if string(snap.Output) != "cancelled" {
		t.Fatalf("worker ended %q, want cancelled", snap.Output)
	}
}

// ---- events ----------------------------------------------------------------

func TestEventStream(t *testing.T) {
	var mu sync.Mutex
	var got []string
	h := orchestrator.HarnessFunc(func(_ context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		run.Emit("progress", []byte("50%"))
		return orchestrator.Succeeded(nil), nil
	})
	e := start(t, h, orchestrator.WithEventSink(func(ev orchestrator.Event) {
		mu.Lock()
		got = append(got, ev.Kind+":"+string(ev.Data))
		mu.Unlock()
	}))
	wait(t, e, submit(t, e, orchestrator.Task{}))
	shutdown(t, e)
	want := []string{"state.queued:", "state.running:", "progress:50%", "state.succeeded:"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

// ---- triggers --------------------------------------------------------------

// eventSource is a fake external event log with monotonically numbered events.
type eventSource struct {
	mu     sync.Mutex
	events int
}

func (s *eventSource) publish(n int) {
	s.mu.Lock()
	s.events += n
	s.mu.Unlock()
}

func (s *eventSource) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events
}

// watermarkTrigger fires one task per new event, tracking a watermark cursor.
// With honorCursor false it replays every event on each poll, as if each
// cursor write were lost, to prove ID-based idempotency.
type watermarkTrigger struct {
	src         *eventSource
	honorCursor bool
}

func (w watermarkTrigger) Name() string            { return "events" }
func (w watermarkTrigger) Interval() time.Duration { return 5 * time.Millisecond }

func (w watermarkTrigger) Poll(_ context.Context, _ time.Time, cursor string) ([]orchestrator.Task, string, error) {
	from := 0
	if w.honorCursor && cursor != "" {
		var err error
		if from, err = strconv.Atoi(cursor); err != nil {
			return nil, "", err
		}
	}
	latest := w.src.count()
	var tasks []orchestrator.Task
	for i := from + 1; i <= latest; i++ {
		tasks = append(tasks, orchestrator.Task{ID: "evt-" + strconv.Itoa(i)})
	}
	if !w.honorCursor {
		return tasks, cursor, nil
	}
	return tasks, strconv.Itoa(latest), nil
}

// counting is a harness that counts invocations per task ID.
type counting struct {
	mu    sync.Mutex
	calls map[string]int
}

func newCounting() *counting { return &counting{calls: map[string]int{}} }

func (c *counting) Run(_ context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
	c.mu.Lock()
	c.calls[run.TaskID]++
	c.mu.Unlock()
	return orchestrator.Succeeded(nil), nil
}

func (c *counting) snapshot() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.calls)
}

func expectEachOnce(t *testing.T, calls map[string]int, n int) {
	t.Helper()
	if len(calls) != n {
		t.Fatalf("ran %d distinct tasks %v, want %d", len(calls), calls, n)
	}
	for id, c := range calls {
		if c != 1 {
			t.Fatalf("task %s ran %d times", id, c)
		}
	}
}

func TestEventTriggerWatermark(t *testing.T) {
	src := &eventSource{}
	h := newCounting()
	store := memstore.New()
	e := start(t, h, orchestrator.WithStore(store))
	if err := e.AddTrigger(watermarkTrigger{src: src, honorCursor: true}); err != nil {
		t.Fatal(err)
	}
	src.publish(3)
	eventually(t, "3 events handled", func() bool { return len(h.snapshot()) == 3 })
	src.publish(1)
	eventually(t, "4th event handled", func() bool { return len(h.snapshot()) == 4 })
	time.Sleep(30 * time.Millisecond) // several more polls with nothing new
	expectEachOnce(t, h.snapshot(), 4)
	cursor, _ := store.GetCursor(context.Background(), "trigger/events")
	if cursor != "4" {
		t.Fatalf("persisted cursor %q, want 4", cursor)
	}
}

func TestTriggerIdempotentByID(t *testing.T) {
	src := &eventSource{}
	h := newCounting()
	e := start(t, h)
	if err := e.AddTrigger(watermarkTrigger{src: src, honorCursor: false}); err != nil {
		t.Fatal(err)
	}
	src.publish(3)
	eventually(t, "3 events handled", func() bool { return len(h.snapshot()) == 3 })
	time.Sleep(40 * time.Millisecond) // every poll replays all 3
	expectEachOnce(t, h.snapshot(), 3)
}

func TestTriggerResumesAcrossRestart(t *testing.T) {
	src := &eventSource{}
	h := newCounting()
	store := memstore.New()

	e1, _ := orchestrator.New(h, orchestrator.WithStore(store))
	if err := e1.AddTrigger(watermarkTrigger{src: src, honorCursor: true}); err != nil {
		t.Fatal(err)
	}
	if err := e1.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	src.publish(2)
	eventually(t, "first engine handled 2", func() bool { return len(h.snapshot()) == 2 })
	shutdown(t, e1)

	src.publish(1)
	e2 := start(t, h, orchestrator.WithStore(store))
	if err := e2.AddTrigger(watermarkTrigger{src: src, honorCursor: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "second engine handled the new event", func() bool { return len(h.snapshot()) == 3 })
	time.Sleep(30 * time.Millisecond)
	expectEachOnce(t, h.snapshot(), 3)
}

// intervalTrigger fires at most once per period, keeping the last fire time in
// its cursor so the cadence survives restarts.
type intervalTrigger struct{ period time.Duration }

func (i intervalTrigger) Name() string            { return "interval" }
func (i intervalTrigger) Interval() time.Duration { return 5 * time.Millisecond }

func (i intervalTrigger) Poll(_ context.Context, now time.Time, cursor string) ([]orchestrator.Task, string, error) {
	last, _ := strconv.ParseInt(cursor, 10, 64)
	if cursor != "" && now.Sub(time.Unix(0, last)) < i.period {
		return nil, cursor, nil
	}
	stamp := strconv.FormatInt(now.UnixNano(), 10)
	return []orchestrator.Task{{ID: "tick-" + stamp}}, stamp, nil
}

func TestIntervalTrigger(t *testing.T) {
	h := newCounting()
	e := start(t, h)
	if err := e.AddTrigger(intervalTrigger{period: 40 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := e.RemoveTrigger("interval"); err != nil {
		t.Fatal(err)
	}
	for _, s := range e.List() { // let already-submitted ticks finish
		wait(t, e, s.ID)
	}
	n := len(h.snapshot())
	if n < 3 || n > 6 {
		t.Fatalf("interval trigger fired %d times in 200ms at a 40ms period", n)
	}
	time.Sleep(60 * time.Millisecond)
	if after := len(h.snapshot()); after != n {
		t.Fatalf("fired %d more times after removal", after-n)
	}
}

// ---- persistence -----------------------------------------------------------

func TestPersistenceRestoresUnfinishedWork(t *testing.T) {
	store := memstore.New()
	b := newBlocker()
	h1 := orchestrator.HarnessFunc(func(ctx context.Context, run orchestrator.Run) (orchestrator.Outcome, error) {
		if run.Meta["block"] == "yes" {
			return b.Run(ctx, run)
		}
		return orchestrator.Succeeded([]byte("first engine")), nil
	})
	e1, _ := orchestrator.New(h1, orchestrator.WithStore(store), orchestrator.WithConcurrency(1))
	if err := e1.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	submit(t, e1, orchestrator.Task{ID: "done"})
	wait(t, e1, "done")
	submit(t, e1, orchestrator.Task{ID: "inflight", Meta: map[string]string{"block": "yes"}})
	b.awaitStart(t)
	submit(t, e1, orchestrator.Task{ID: "waiting"})
	submit(t, e1, orchestrator.Task{ID: "held"})
	if err := e1.Pause("held"); err != nil {
		t.Fatal(err)
	}
	shutdown(t, e1)

	if !errors.Is(b.lastCause(), orchestrator.CauseShutdown) {
		t.Fatalf("in-flight cause %v, want CauseShutdown", b.lastCause())
	}
	for id, want := range map[string]orchestrator.State{
		"done":     orchestrator.StateSucceeded,
		"inflight": orchestrator.StateQueued,
		"waiting":  orchestrator.StateQueued,
		"held":     orchestrator.StatePaused,
	} {
		rec, ok := store.Task(id)
		if !ok || rec.State != want {
			t.Fatalf("stored %s: %s, want %s", id, rec.State, want)
		}
	}

	e2 := start(t, succeed, orchestrator.WithStore(store))
	inflight := wait(t, e2, "inflight")
	expectState(t, inflight, orchestrator.StateSucceeded)
	if inflight.Attempt != 1 {
		t.Fatalf("restored attempt %d, want 1: a restart must not consume an attempt", inflight.Attempt)
	}
	expectState(t, wait(t, e2, "waiting"), orchestrator.StateSucceeded)
	expectState(t, mustGet(t, e2, "held"), orchestrator.StatePaused)
	if err := e2.Resume("held"); err != nil {
		t.Fatal(err)
	}
	expectState(t, wait(t, e2, "held"), orchestrator.StateSucceeded)
	if string(mustGet(t, e2, "done").Output) != "first engine" {
		t.Fatal("finished task history lost")
	}
	if _, err := e2.Submit(orchestrator.Task{ID: "done"}); !errors.Is(err, orchestrator.ErrDuplicateID) {
		t.Fatalf("resubmit finished id: %v, want ErrDuplicateID", err)
	}
}

func TestMemoryModeKeepsNothing(t *testing.T) {
	e1 := start(t, succeed)
	wait(t, e1, submit(t, e1, orchestrator.Task{ID: "x"}))
	shutdown(t, e1)
	e2 := start(t, succeed)
	if _, ok := e2.Get("x"); ok {
		t.Fatal("memory-only engine saw a previous engine's task")
	}
}

func TestForget(t *testing.T) {
	store := memstore.New()
	b := newBlocker()
	e := start(t, b, orchestrator.WithStore(store))
	id := submit(t, e, orchestrator.Task{ID: "t"})
	b.awaitStart(t)
	if err := e.Forget(id); !errors.Is(err, orchestrator.ErrNotTerminal) {
		t.Fatalf("forget running: %v, want ErrNotTerminal", err)
	}
	if err := e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	wait(t, e, id)
	if err := e.Forget(id); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Get(id); ok {
		t.Fatal("forgotten task still visible")
	}
	if _, ok := store.Task(id); ok {
		t.Fatal("forgotten task still stored")
	}
	submit(t, e, orchestrator.Task{ID: "t"}) // the ID is free again
}

// ---- lifecycle -------------------------------------------------------------

func TestLifecycleErrors(t *testing.T) {
	if _, err := orchestrator.New(nil); err == nil {
		t.Fatal("New(nil) succeeded")
	}
	if _, err := orchestrator.New(succeed, orchestrator.WithConcurrency(0)); err == nil {
		t.Fatal("zero concurrency accepted")
	}
	e, err := orchestrator.New(succeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Submit(orchestrator.Task{}); !errors.Is(err, orchestrator.ErrNotStarted) {
		t.Fatalf("submit before start: %v", err)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(context.Background()); !errors.Is(err, orchestrator.ErrStarted) {
		t.Fatalf("double start: %v", err)
	}
	if _, err := e.Submit(orchestrator.Task{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Submit(orchestrator.Task{ID: "a"}); !errors.Is(err, orchestrator.ErrDuplicateID) {
		t.Fatalf("duplicate id: %v", err)
	}
	if _, err := e.Submit(orchestrator.Task{Timeout: -1}); err == nil {
		t.Fatal("negative timeout accepted")
	}
	if err := e.Pause("missing"); !errors.Is(err, orchestrator.ErrNotFound) {
		t.Fatalf("pause missing: %v", err)
	}
	shutdown(t, e)
	if _, err := e.Submit(orchestrator.Task{}); !errors.Is(err, orchestrator.ErrStopped) {
		t.Fatalf("submit after shutdown: %v", err)
	}
	if err := e.Start(context.Background()); !errors.Is(err, orchestrator.ErrStopped) {
		t.Fatalf("restart: %v", err)
	}
	if err := e.Shutdown(context.Background()); err != nil {
		t.Fatalf("second shutdown: %v", err)
	}
}

func TestShutdownReleasesWaiters(t *testing.T) {
	b := newBlocker()
	e, _ := orchestrator.New(b)
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := submit(t, e, orchestrator.Task{})
	b.awaitStart(t)
	result := make(chan error, 1)
	go func() {
		_, err := e.Wait(context.Background(), id)
		result <- err
	}()
	shutdown(t, e)
	select {
	case err := <-result:
		if !errors.Is(err, orchestrator.ErrStopped) {
			t.Fatalf("wait: %v, want ErrStopped", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("Wait still blocked after Shutdown")
	}
}

func mustGet(t *testing.T, o orchestrator.Orchestrator, id string) orchestrator.Snapshot {
	t.Helper()
	snap, ok := o.Get(id)
	if !ok {
		t.Fatalf("task %s not found", id)
	}
	return snap
}
