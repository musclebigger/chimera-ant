package main

import (
	"context"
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

// runFile is the record of a test run, as reported, in its directory, beside
// its places and its events file.
const runFile = "run.json"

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
		var run testRun
		err := loadJSON(filepath.Join(dir, entry.Name(), runFile), &run)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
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
	if workspace == "" {
		return testRun{}, fmt.Errorf("%w: workspace: required", errInvalid)
	}
	if err := checkWorkspace(workspace); err != nil {
		return testRun{}, err
	}
	instance, err := a.Spec.instance(instance)
	if err != nil {
		return testRun{}, err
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
	ctx, cancel := runContext(context.Background(), timeout)
	live := &liveRun{run: run, cancel: cancel, events: events}
	started = true
	s.runs.add(live)
	opts := runner.Options{Concurrency: a.Spec.Concurrency}
	s.runs.wg.Go(func() { s.runs.conduct(ctx, live, u, opts, at) })
	return run, nil
}

// checkWorkspace fails unless dir is the absolute path of a directory.
func checkWorkspace(dir string) error {
	switch info, err := os.Stat(dir); {
	case !filepath.IsAbs(dir):
		return fmt.Errorf("%w: workspace: must be an absolute path", errInvalid)
	case err != nil || !info.IsDir():
		return fmt.Errorf("%w: workspace: %q is not a directory", errInvalid, dir)
	}
	return nil
}

// path is the directory of the run with the given ID.
func (t *testRuns) path(id string) string { return filepath.Join(t.dir, id) }

// save writes run's record.
func (t *testRuns) save(run testRun) error {
	return saveJSON(filepath.Join(t.path(run.ID), runFile), run)
}

func (t *testRuns) add(live *liveRun) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.runs[live.run.ID] = live
}

// conduct runs the run's collaboration, then records the result and the
// changes.
func (t *testRuns) conduct(ctx context.Context, live *liveRun, u *factory.Unit, opts runner.Options, at places) {
	defer live.cancel()
	// The ID, the workspace, the instance, the input and the start never
	// change, so they are read without the lock.
	answer, state, ended, err := collaborate(ctx, u, live.run.ID, live.run.Harness, live.run.Input, opts, live.events, live.run.StartedAt)
	changes, diffErr := diffTrees(live.run.Workspace, at.workspace)
	stored, storedErr := addedFiles(at.warehouses)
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
	live.run.EndedAt = &ended
	run := live.run
	t.mu.Unlock()
	if err := t.save(run); err != nil {
		t.mu.Lock()
		live.run.Error = strings.TrimSpace(live.run.Error + "\nsave the run: " + err.Error())
		t.mu.Unlock()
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

// deleteOf deletes every test run of the assembly with the given ID and
// everything they left, unless one of them is running.
func (t *testRuns) deleteOf(assembly string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	var of []string
	for id, live := range t.runs {
		if live.run.Assembly != assembly {
			continue
		}
		if live.run.EndedAt == nil {
			return errRunning
		}
		of = append(of, id)
	}
	for _, id := range of {
		if err := os.RemoveAll(t.path(id)); err != nil {
			return err
		}
		delete(t.runs, id)
	}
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
