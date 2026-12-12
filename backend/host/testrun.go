package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"factory"
	"runner"
)

var (
	errInvalid = errors.New("invalid request")
	errEnded   = errors.New("the test run has ended")
	errRunning = errors.New("the test run is still running")
)

// testRun runs a collaboration on an assembly, starting with the input as a
// message from the user to one instance, in a copy of a workspace, with every
// warehouse it refers to starting empty. It reports the answer, the files the
// agents changed and what they put in the warehouses. The workspace it was
// given is never touched, and drafts accumulate nothing: what a run leaves
// stays with the run (see testRuns).
type testRun struct {
	ID       string `json:"id"`
	Assembly string `json:"assembly"`
	// Workspace is the absolute path of the directory the run copied.
	Workspace string `json:"workspace"`
	Harness   string `json:"harness"` // the instance the input goes to
	Input     string `json:"input"`
	State     string `json:"state"` // running, then succeeded, failed, cancelled or timed_out
	Output    string `json:"output"`
	Error     string `json:"error,omitempty"`
	// Changes and WarehouseChanges are set when the run has ended. Warehouse
	// paths start with the warehouse name.
	Changes          []change   `json:"changes"`
	WarehouseChanges []change   `json:"warehouse_changes"`
	StartedAt        time.Time  `json:"started_at"`
	EndedAt          *time.Time `json:"ended_at,omitempty"`
}

// event is something that happened in a test run: Task is the run's ID for an
// event of its collaboration, and a round's ID, with Agent the agent taking
// the round, for an event of the round.
type event struct {
	Task  string    `json:"task"`
	Agent string    `json:"agent,omitempty"`
	Kind  string    `json:"kind"`
	Data  string    `json:"data,omitempty"`
	Time  time.Time `json:"time"`
}

// The files of a test run's directory, besides its places.
const (
	runFile    = "run.json"     // the run as reported
	eventsFile = "events.jsonl" // its events, one JSON object a line, written as they happen
)

// testRuns keeps every test run in a directory of its own under dir, named by
// its ID: its places (the copy of the workspace, the warehouses and the
// agents' conversations), its events and its record. Nothing is discarded
// when a run ends, nor when the service stops: a run stays, and can be looked
// into, until it is deleted. A run the service stopped in the middle of is
// found failed on the next start.
type testRuns struct {
	dir  string
	mu   sync.Mutex
	runs map[string]*liveRun
	wg   sync.WaitGroup
}

type liveRun struct {
	run testRun // guarded by testRuns.mu
	// cancel and events are set while the run goes on.
	cancel context.CancelFunc
	events *eventLog
}

// loadTestRuns returns the test runs kept in dir, creating it if need be. A
// directory without a record is skipped: its run never started.
func loadTestRuns(dir string) (*testRuns, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	t := &testRuns{dir: dir, runs: map[string]*liveRun{}}
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name(), runFile))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var run testRun
		if err := json.Unmarshal(data, &run); err != nil {
			return nil, fmt.Errorf("test run %s: %w", entry.Name(), err)
		}
		if run.EndedAt == nil {
			now := time.Now().UTC()
			run.State, run.Error, run.EndedAt = "failed", "the service stopped before the run ended", &now
			if err := t.save(run); err != nil {
				return nil, err
			}
		}
		t.runs[run.ID] = &liveRun{run: run}
	}
	return t, nil
}

// startTestRun starts a test run of a in a copy of workspace, giving the
// input to the named instance, or to the collaboration's entry for none. The
// run's collaboration has the run's ID.
func (s *server) startTestRun(a assembly, workspace, instance, input string, timeout time.Duration) (testRun, error) {
	if err := s.ready(a); err != nil {
		return testRun{}, err
	}
	switch info, err := os.Stat(workspace); {
	case workspace == "":
		return testRun{}, fmt.Errorf("%w: workspace: required", errInvalid)
	case !filepath.IsAbs(workspace):
		return testRun{}, fmt.Errorf("%w: workspace: must be an absolute path", errInvalid)
	case err != nil || !info.IsDir():
		return testRun{}, fmt.Errorf("%w: workspace: %q is not a directory", errInvalid, workspace)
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
	run := testRun{
		ID: newID(), Assembly: a.ID, Workspace: workspace, Harness: instance, Input: input, State: "running",
		Changes: []change{}, WarehouseChanges: []change{}, StartedAt: time.Now().UTC(),
	}
	dir := s.runs.path(run.ID)
	at := places{
		workspace:     filepath.Join(dir, "workspace"),
		warehouses:    filepath.Join(dir, "warehouses"),
		conversations: filepath.Join(dir, "conversations"),
	}
	started := false
	defer func() {
		if !started {
			os.RemoveAll(dir)
		}
	}()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return testRun{}, err
	}
	if err := s.runs.save(run); err != nil {
		return testRun{}, err
	}
	if err := copyTree(workspace, at.workspace); err != nil {
		return testRun{}, fmt.Errorf("copy the workspace: %w", err)
	}
	for _, d := range []string{at.warehouses, at.conversations} {
		if err := os.MkdirAll(d, 0o755); err != nil {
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
	events, err := newEventLog(filepath.Join(dir, eventsFile))
	if err != nil {
		return testRun{}, err
	}
	ctx, cancel := runContext(timeout)
	live := &liveRun{run: run, cancel: cancel, events: events}
	started = true
	s.runs.add(live)
	opts := runner.Options{Concurrency: a.Spec.Concurrency}
	s.runs.wg.Go(func() { s.runs.conduct(ctx, live, u, opts, at) })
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

// path is the directory of the run with the given ID.
func (t *testRuns) path(id string) string { return filepath.Join(t.dir, id) }

// save writes run's record.
func (t *testRuns) save(run testRun) error {
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(t.path(run.ID), runFile), data)
}

func (t *testRuns) add(live *liveRun) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.runs[live.run.ID] = live
}

// conduct runs the run's collaboration, then records the result and the
// changes. The run's own events say it runs, then how it ended.
func (t *testRuns) conduct(ctx context.Context, live *liveRun, u *factory.Unit, opts runner.Options, at places) {
	defer live.cancel()
	// The ID, the workspace, the instance and the input never change, so
	// they are read without the lock.
	id := live.run.ID
	live.events.add(event{Task: id, Kind: "state.running", Time: live.run.StartedAt})
	answer, err := runner.Collaborate(ctx, u, id, live.run.Harness, live.run.Input, opts, func(ev runner.Event) {
		task := id
		if ev.Round != "" {
			task = ev.Round
		}
		live.events.add(event{Task: task, Agent: ev.Agent, Kind: ev.Kind, Data: string(ev.Data), Time: ev.Time})
	})
	state := endState(err)
	changes, diffErr := diffTrees(live.run.Workspace, at.workspace)
	stored, storedErr := addedFiles(at.warehouses)
	now := time.Now().UTC()
	live.events.add(event{Task: id, Kind: "state." + state, Time: now})
	logErr := live.events.close()

	t.mu.Lock()
	live.run.State, live.run.Output = state, answer
	if err := errors.Join(err, diffErr, storedErr, logErr); err != nil {
		live.run.Error = err.Error()
	}
	if changes != nil {
		live.run.Changes = changes
	}
	if stored != nil {
		live.run.WarehouseChanges = stored
	}
	live.run.EndedAt = &now
	run := live.run
	t.mu.Unlock()
	if err := t.save(run); err != nil {
		t.mu.Lock()
		live.run.Error = strings.TrimSpace(live.run.Error + "\nsave the run: " + err.Error())
		t.mu.Unlock()
	}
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

// get returns the run with the given ID and its events: those so far while
// it goes on, all of them, read from its directory, once it has ended.
func (t *testRuns) get(id string) (testRun, *eventLog, error) {
	t.mu.Lock()
	live, ok := t.runs[id]
	var run testRun
	var events *eventLog
	if ok {
		run, events = live.run, live.events
	}
	t.mu.Unlock()
	if !ok {
		return testRun{}, nil, errNotFound
	}
	if events == nil {
		var err error
		if events, err = loadEventLog(filepath.Join(t.path(id), eventsFile)); err != nil {
			return testRun{}, nil, err
		}
	}
	return run, events, nil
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

// delete deletes an ended run and everything it left.
func (t *testRuns) delete(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	live, ok := t.runs[id]
	switch {
	case !ok:
		return errNotFound
	case live.run.EndedAt == nil:
		return errRunning
	}
	if err := os.RemoveAll(t.path(id)); err != nil {
		return err
	}
	delete(t.runs, id)
	return nil
}

// shutdown cancels every test run still going and waits until each has
// wound down, or ctx is done. Winding down stays with conduct, so a run is
// always ended the same way.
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
// and still see the run from the start. While the run goes on, each event is
// also appended to the run's events file as it comes.
type eventLog struct {
	mu      sync.Mutex
	events  []event
	file    *os.File // nil once closed
	err     error    // the first failure to write the file
	closed  bool
	changed chan struct{} // closed, and replaced, whenever the log changes
}

// newEventLog returns an empty log writing to a new file at path.
func newEventLog(path string) (*eventLog, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	return &eventLog{file: f, changed: make(chan struct{})}, nil
}

// loadEventLog returns the closed log of the events in the file at path; a
// missing file holds none.
func loadEventLog(path string) (*eventLog, error) {
	l := &eventLog{closed: true, changed: make(chan struct{})}
	close(l.changed)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var e event
		if err := dec.Decode(&e); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		l.events = append(l.events, e)
	}
	return l, nil
}

func (l *eventLog) add(e event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.events = append(l.events, e)
	if l.err == nil {
		data, _ := json.Marshal(e) // an event always marshals
		_, l.err = l.file.Write(append(data, '\n'))
	}
	close(l.changed)
	l.changed = make(chan struct{})
}

// close ends the log, and returns the first failure to write its file.
func (l *eventLog) close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	close(l.changed)
	if err := l.file.Close(); l.err == nil {
		l.err = err
	}
	l.file = nil
	if l.err != nil {
		return fmt.Errorf("write the events: %w", l.err)
	}
	return nil
}

// since returns the events from index i on, whether the log is closed, and a
// channel closed when the log next changes.
func (l *eventLog) since(i int) ([]event, bool, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events[min(i, len(l.events)):]), l.closed, l.changed
}
