package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"factory"
	"runner"
)

var (
	errInvalid = errors.New("invalid request")
	errEnded   = errors.New("the test run has ended")
)

// testRun runs a collaboration on an assembly, starting with the input as a
// message from the user to one instance, in a private copy of its workspace,
// with every warehouse it refers to starting empty. It reports the answer,
// the files the agents changed and what they put in the warehouses. The copy,
// the warehouses and the agents' conversations are discarded afterwards: the
// real workspace is never touched, and drafts accumulate nothing.
type testRun struct {
	ID       string `json:"id"`
	Assembly string `json:"assembly"`
	Harness  string `json:"harness"` // the instance the input goes to
	Input    string `json:"input"`
	State    string `json:"state"` // running, then succeeded, failed, cancelled or timed_out
	Output   string `json:"output"`
	Error    string `json:"error,omitempty"`
	// Changes and WarehouseChanges are set when the run has ended. Warehouse
	// paths start with the warehouse name.
	Changes          []change   `json:"changes"`
	WarehouseChanges []change   `json:"warehouse_changes"`
	StartedAt        time.Time  `json:"started_at"`
	EndedAt          *time.Time `json:"ended_at,omitempty"`
}

// event is something that happened in a test run: Task is the run's ID for an
// event of its collaboration, and a round's ID for an event of the round.
type event struct {
	Task string    `json:"task"`
	Kind string    `json:"kind"`
	Data string    `json:"data,omitempty"`
	Time time.Time `json:"time"`
}

// testRuns keeps the test runs of the service's lifetime in memory.
type testRuns struct {
	mu   sync.Mutex
	runs map[string]*liveRun
	wg   sync.WaitGroup
}

type liveRun struct {
	run    testRun // guarded by testRuns.mu
	cancel context.CancelFunc
	events *eventLog
}

// startTestRun starts a test run of a, giving the input to the named
// instance, or to the collaboration's entry for none. The run's collaboration
// has the run's ID.
func (s *server) startTestRun(a assembly, instance, input string, timeout time.Duration) (testRun, error) {
	if err := s.ready(a); err != nil {
		return testRun{}, err
	}
	if instance == "" {
		instance = a.Spec.Collaboration.Entry
	}
	if instance == "" {
		return testRun{}, fmt.Errorf("%w: the collaboration has no entry: choose the instance the input goes to", errInvalid)
	}
	if _, ok := a.Spec.Harnesses[instance]; !ok {
		return testRun{}, fmt.Errorf("%w: unknown instance %q", errInvalid, instance)
	}
	if timeout < 0 {
		return testRun{}, fmt.Errorf("%w: negative timeout", errInvalid)
	}
	tmp, err := os.MkdirTemp("", "fuwalls-test-")
	if err != nil {
		return testRun{}, err
	}
	at := places{
		workspace:     filepath.Join(tmp, "workspace"),
		warehouses:    filepath.Join(tmp, "warehouses"),
		conversations: filepath.Join(tmp, "conversations"),
	}
	started := false
	defer func() {
		if !started {
			os.RemoveAll(tmp)
		}
	}()
	if err := copyTree(a.Spec.Workspace, at.workspace); err != nil {
		return testRun{}, fmt.Errorf("copy the workspace: %w", err)
	}
	for _, dir := range []string{at.warehouses, at.conversations} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return testRun{}, err
		}
	}
	// Every warehouse exists, empty, so that read-only ones can be opened too.
	for _, w := range a.Spec.warehouses() {
		if err := os.MkdirAll(filepath.Join(at.warehouses, w), 0o755); err != nil {
			return testRun{}, err
		}
	}
	u, err := s.unit(a, at)
	if err != nil {
		return testRun{}, err
	}
	ctx, cancel := runContext(timeout)
	live := &liveRun{
		run: testRun{
			ID: newID(), Assembly: a.ID, Harness: instance, Input: input, State: "running",
			Changes: []change{}, WarehouseChanges: []change{}, StartedAt: time.Now().UTC(),
		},
		cancel: cancel,
		events: newEventLog(),
	}
	started = true
	run := s.runs.add(live)
	opts := runner.Options{Concurrency: a.Spec.Concurrency}
	s.runs.wg.Go(func() { s.runs.conduct(ctx, live, u, opts, a.Spec.Workspace, at, tmp) })
	return run, nil
}

// runContext returns the context of a run, which can be cancelled, and is done
// after timeout unless timeout is 0.
func runContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(context.Background(), timeout)
	}
	return context.WithCancel(context.Background())
}

func (t *testRuns) add(live *liveRun) testRun {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.runs[live.run.ID] = live
	return live.run
}

// conduct runs the run's collaboration, records the result and the changes,
// and deletes the copy, the warehouses and the conversations. The run's own
// events say it runs, then how it ended.
func (t *testRuns) conduct(ctx context.Context, live *liveRun, u *factory.Unit, opts runner.Options, workspace string, at places, tmp string) {
	defer live.cancel()
	id := live.run.ID // never changes, so it is read without the lock
	live.events.add(event{Task: id, Kind: "state.running", Time: live.run.StartedAt})
	answer, err := runner.Collaborate(ctx, u, id, live.run.Harness, live.run.Input, opts, func(ev runner.Event) {
		task := id
		if ev.Round != "" {
			task = ev.Round
		}
		live.events.add(event{Task: task, Kind: ev.Kind, Data: string(ev.Data), Time: ev.Time})
	})
	state := endState(err)
	changes, diffErr := diffTrees(workspace, at.workspace)
	stored, storedErr := addedFiles(at.warehouses)
	os.RemoveAll(tmp)

	now := time.Now().UTC()
	t.mu.Lock()
	live.run.State, live.run.Output = state, answer
	if err := errors.Join(err, diffErr, storedErr); err != nil {
		live.run.Error = err.Error()
	}
	if changes != nil {
		live.run.Changes = changes
	}
	if stored != nil {
		live.run.WarehouseChanges = stored
	}
	live.run.EndedAt = &now
	t.mu.Unlock()
	live.events.add(event{Task: id, Kind: "state." + state, Time: now})
	live.events.close()
}

// endState is the state a run ends in when its collaboration ends with err.
func endState(err error) string {
	switch {
	case err == nil:
		return "succeeded"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "failed"
	}
}

func (t *testRuns) get(id string) (testRun, *eventLog, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	live, ok := t.runs[id]
	if !ok {
		return testRun{}, nil, errNotFound
	}
	return live.run, live.events, nil
}

// list returns the test runs, of one assembly if given, oldest first.
func (t *testRuns) list(assemblyID string) []testRun {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []testRun{}
	for _, live := range t.runs {
		if assemblyID == "" || live.run.Assembly == assemblyID {
			out = append(out, live.run)
		}
	}
	slices.SortFunc(out, func(a, b testRun) int { return a.StartedAt.Compare(b.StartedAt) })
	return out
}

func (t *testRuns) cancel(id string) error {
	t.mu.Lock()
	live, ok := t.runs[id]
	ended := ok && live.run.EndedAt != nil
	t.mu.Unlock()
	switch {
	case !ok:
		return errNotFound
	case ended:
		return errEnded
	}
	live.cancel()
	return nil
}

// shutdown cancels every test run still going and waits until each has
// cleaned up, or ctx is done. Cleaning up stays with conduct, so a run is
// always wound down the same way.
func (t *testRuns) shutdown(ctx context.Context) error {
	t.mu.Lock()
	var going []*liveRun
	for _, live := range t.runs {
		if live.run.EndedAt == nil {
			going = append(going, live)
		}
	}
	t.mu.Unlock()
	for _, live := range going {
		live.cancel()
	}
	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// eventLog keeps every event of a run, so a subscriber can join at any time
// and still see the run from the start.
type eventLog struct {
	mu      sync.Mutex
	events  []event
	closed  bool
	changed chan struct{} // closed, and replaced, whenever the log changes
}

func newEventLog() *eventLog { return &eventLog{changed: make(chan struct{})} }

func (l *eventLog) add(e event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.events = append(l.events, e)
	close(l.changed)
	l.changed = make(chan struct{})
}

func (l *eventLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed {
		l.closed = true
		close(l.changed)
	}
}

// since returns the events from index i on, whether the log is closed, and a
// channel closed when the log next changes.
func (l *eventLog) since(i int) ([]event, bool, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events[min(i, len(l.events)):]), l.closed, l.changed
}
