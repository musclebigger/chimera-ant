package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"factory"
	"runner"
)

var (
	errBusy     = errors.New("the deployment has tasks queued or running")
	errDeployed = errors.New("the assembly is deployed: delete its deployments first")
)

// deployment puts a published assembly in a place of its own, where tasks run
// on it one after another, in the order they were given, all on the same
// workspace and warehouses: what one task leaves, the next finds.
type deployment struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Assembly string `json:"assembly"` // the published assembly it runs
	// Workspace is the directory the deployment's workspace was copied from
	// when it was created; "" for an empty one.
	Workspace string    `json:"workspace,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// task is a collaboration run in a deployment: the input goes, as a message
// from the user, to one instance, and the agents work on it together until
// that instance answers.
type task struct {
	ID         string `json:"id"`
	Deployment string `json:"deployment"`
	Harness    string `json:"harness"` // the instance the input goes to
	Input      string `json:"input"`
	// TimeoutSeconds caps how long the task may run once started; 0 means
	// no limit.
	TimeoutSeconds int        `json:"timeout_seconds,omitempty"`
	State          string     `json:"state"` // queued, running, then succeeded, failed, cancelled or timed_out
	Output         string     `json:"output"`
	Error          string     `json:"error,omitempty"`
	QueuedAt       time.Time  `json:"queued_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
}

// The files of a deployment's directory, besides its places and its tasks.
const (
	deploymentFile = "deployment.json" // the deployment
	taskFile       = "task.json"       // a task, in its own directory under tasks/
)

// deploymentTrees are the trees of a deployment's place that can be looked
// into, by name.
var deploymentTrees = []string{"workspace", "warehouses"}

// buildFunc assembles the published assembly with the given ID in the given
// places, and says how its rounds run.
type buildFunc func(assembly string, at places) (*factory.Unit, runner.Options, error)

// deployments keeps every deployment in a directory of its own under dir,
// named by its ID: the deployment, its places (workspace, warehouses and the
// agents' conversations) and its tasks, each in a directory of its own under
// tasks/ with its record and its events. Each deployment has a worker that
// runs its queued tasks one at a time. Queued tasks stay queued across
// restarts; a task the service stopped in the middle of is found failed on
// the next start.
type deployments struct {
	dir   string
	build buildFunc
	ctx   context.Context // done once the service stops: workers stop
	stop  context.CancelFunc
	wg    sync.WaitGroup

	mu  sync.Mutex
	all map[string]*liveDeployment
}

type liveDeployment struct {
	d     deployment
	tasks map[string]*liveTask // guarded by deployments.mu
	wake  chan struct{}        // has a value once a task is queued
	stop  context.CancelFunc   // stops its worker
}

type liveTask struct {
	task task // guarded by deployments.mu
	// cancel and events are set while the task runs.
	cancel context.CancelFunc
	events *eventLog
}

// loadDeployments returns the deployments kept in dir, creating it if need
// be, with their workers started.
func loadDeployments(dir string, build buildFunc) (*deployments, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	s := &deployments{dir: dir, build: build, ctx: ctx, stop: stop, all: map[string]*liveDeployment{}}
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		ld, err := s.load(entry.Name())
		if err != nil {
			stop()
			return nil, fmt.Errorf("deployment %s: %w", entry.Name(), err)
		}
		s.all[ld.d.ID] = ld
	}
	for _, ld := range s.all {
		s.start(ld)
	}
	return s, nil
}

// load reads the deployment with the given ID and its tasks.
func (s *deployments) load(id string) (*liveDeployment, error) {
	var d deployment
	if err := loadJSON(filepath.Join(s.path(id), deploymentFile), &d); err != nil {
		return nil, err
	}
	ld := &liveDeployment{d: d, tasks: map[string]*liveTask{}, wake: make(chan struct{}, 1)}
	entries, err := os.ReadDir(filepath.Join(s.path(id), "tasks"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		var t task
		if err := loadJSON(filepath.Join(s.taskPath(id, entry.Name()), taskFile), &t); err != nil {
			return nil, fmt.Errorf("task %s: %w", entry.Name(), err)
		}
		if t.State == "running" {
			now := time.Now().UTC()
			t.State, t.Error, t.EndedAt = "failed", "the service stopped before the task ended", &now
			if err := s.save(t); err != nil {
				return nil, err
			}
		}
		ld.tasks[t.ID] = &liveTask{task: t}
	}
	return ld, nil
}

// start starts ld's worker, waking it for the tasks already queued.
func (s *deployments) start(ld *liveDeployment) {
	ctx, stop := context.WithCancel(s.ctx)
	ld.stop = stop
	ld.wake <- struct{}{}
	s.wg.Go(func() { s.work(ctx, ld) })
}

func (s *deployments) path(id string) string { return filepath.Join(s.dir, id) }

func (s *deployments) taskPath(deployment, id string) string {
	return filepath.Join(s.path(deployment), "tasks", id)
}

// places are where a deployment's agents keep their data.
func (s *deployments) places(id string) places {
	return places{
		workspace:     filepath.Join(s.path(id), "workspace"),
		warehouses:    filepath.Join(s.path(id), "warehouses"),
		conversations: filepath.Join(s.path(id), "conversations"),
	}
}

// create stores d, its workspace a copy of d.Workspace unless that is "",
// and starts its worker.
func (s *deployments) create(d deployment) error {
	at := s.places(d.ID)
	if err := os.MkdirAll(s.path(d.ID), 0o755); err != nil {
		return err
	}
	created := false
	defer func() {
		if !created {
			os.RemoveAll(s.path(d.ID))
		}
	}()
	if d.Workspace != "" {
		if err := copyTree(d.Workspace, at.workspace); err != nil {
			return fmt.Errorf("copy the workspace: %w", err)
		}
	}
	for _, dir := range []string{at.workspace, at.warehouses, at.conversations} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := saveJSON(filepath.Join(s.path(d.ID), deploymentFile), d); err != nil {
		return err
	}
	created = true
	ld := &liveDeployment{d: d, tasks: map[string]*liveTask{}, wake: make(chan struct{}, 1)}
	s.mu.Lock()
	s.all[d.ID] = ld
	s.mu.Unlock()
	s.start(ld)
	return nil
}

// list returns the deployments, oldest first.
func (s *deployments) list() []deployment {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []deployment{}
	for _, ld := range s.all {
		out = append(out, ld.d)
	}
	slices.SortFunc(out, func(a, b deployment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

func (s *deployments) get(id string) (deployment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ld, ok := s.all[id]
	if !ok {
		return deployment{}, errNotFound
	}
	return ld.d, nil
}

// uses reports whether a deployment runs the assembly with the given ID.
func (s *deployments) uses(assembly string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ld := range s.all {
		if ld.d.Assembly == assembly {
			return true
		}
	}
	return false
}

// delete deletes a deployment and everything in it, unless a task of it is
// queued or running.
func (s *deployments) delete(id string) error {
	s.mu.Lock()
	ld, ok := s.all[id]
	if !ok {
		s.mu.Unlock()
		return errNotFound
	}
	for _, lt := range ld.tasks {
		if lt.task.EndedAt == nil {
			s.mu.Unlock()
			return errBusy
		}
	}
	delete(s.all, id)
	s.mu.Unlock()
	ld.stop()
	return os.RemoveAll(s.path(id))
}

// submit queues a task for the deployment's worker.
func (s *deployments) submit(t task) (task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ld, ok := s.all[t.Deployment]
	if !ok {
		return task{}, errNotFound
	}
	if err := os.MkdirAll(s.taskPath(t.Deployment, t.ID), 0o755); err != nil {
		return task{}, err
	}
	if err := s.save(t); err != nil {
		os.RemoveAll(s.taskPath(t.Deployment, t.ID))
		return task{}, err
	}
	ld.tasks[t.ID] = &liveTask{task: t}
	select {
	case ld.wake <- struct{}{}:
	default: // already woken
	}
	return t, nil
}

// tasks returns a deployment's tasks, in the order they were queued.
func (s *deployments) tasks(id string) ([]task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ld, ok := s.all[id]
	if !ok {
		return nil, errNotFound
	}
	out := make([]task, 0, len(ld.tasks))
	for _, lt := range ld.tasks {
		out = append(out, lt.task)
	}
	slices.SortFunc(out, func(a, b task) int { return a.QueuedAt.Compare(b.QueuedAt) })
	return out, nil
}

// task returns a deployment's task and its events: those so far while it
// runs, all of them, read from its directory, otherwise.
func (s *deployments) task(deployment, id string) (task, *eventLog, error) {
	s.mu.Lock()
	ld, ok := s.all[deployment]
	var lt *liveTask
	if ok {
		lt = ld.tasks[id]
	}
	var t task
	var events *eventLog
	if lt != nil {
		t, events = lt.task, lt.events
	}
	s.mu.Unlock()
	if lt == nil {
		return task{}, nil, errNotFound
	}
	if events == nil {
		var err error
		if events, err = loadEventLog(filepath.Join(s.taskPath(deployment, id), eventsFile)); err != nil {
			return task{}, nil, err
		}
	}
	return t, events, nil
}

// cancel cancels a queued task, which will not run, or stops a running one.
func (s *deployments) cancel(deployment, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ld, ok := s.all[deployment]
	var lt *liveTask
	if ok {
		lt = ld.tasks[id]
	}
	switch {
	case lt == nil:
		return errNotFound
	case lt.task.EndedAt != nil:
		return errEnded
	case lt.cancel != nil:
		lt.cancel()
		return nil
	}
	now := time.Now().UTC()
	lt.task.State, lt.task.EndedAt = "cancelled", &now
	return s.save(lt.task)
}

// save writes t's record.
func (s *deployments) save(t task) error {
	return saveJSON(filepath.Join(s.taskPath(t.Deployment, t.ID), taskFile), t)
}

// work runs ld's queued tasks one at a time, oldest first, until ctx is done.
func (s *deployments) work(ctx context.Context, ld *liveDeployment) {
	for {
		select {
		case <-ld.wake:
		case <-ctx.Done():
			return
		}
		for ctx.Err() == nil {
			lt, ctxTask := s.next(ctx, ld)
			if lt == nil {
				break
			}
			s.run(ctxTask, ld, lt)
		}
	}
}

// next marks the oldest queued task of ld running and returns it with the
// context it runs in, or returns nil when none is queued.
func (s *deployments) next(ctx context.Context, ld *liveDeployment) (*liveTask, context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var oldest *liveTask
	for _, lt := range ld.tasks {
		if lt.task.State == "queued" && (oldest == nil || lt.task.QueuedAt.Before(oldest.task.QueuedAt)) {
			oldest = lt
		}
	}
	if oldest == nil {
		return nil, nil
	}
	now := time.Now().UTC()
	oldest.task.State, oldest.task.StartedAt = "running", &now
	taskCtx, cancel := runContext(ctx, time.Duration(oldest.task.TimeoutSeconds)*time.Second)
	oldest.cancel = cancel
	return oldest, taskCtx
}

// run runs a task its worker has just marked running, and records how it
// ended.
func (s *deployments) run(ctx context.Context, ld *liveDeployment, lt *liveTask) {
	s.mu.Lock()
	t := lt.task
	s.mu.Unlock()
	defer lt.cancel()

	var answer, state string
	var ended time.Time
	err := s.save(t)
	var events *eventLog
	if err == nil {
		events, err = newEventLog(filepath.Join(s.taskPath(t.Deployment, t.ID), eventsFile))
	}
	if err == nil {
		s.mu.Lock()
		lt.events = events
		s.mu.Unlock()
		answer, state, ended, err = s.collaborate(ctx, ld.d, t, events)
		if logErr := events.close(); err == nil {
			err = logErr
		}
	}
	if state == "" { // it never started
		state, ended = "failed", time.Now().UTC()
	}

	s.mu.Lock()
	lt.task.State, lt.task.Output, lt.task.EndedAt = state, answer, &ended
	if err != nil {
		lt.task.Error = err.Error()
	}
	lt.cancel, lt.events = nil, nil
	t = lt.task
	s.mu.Unlock()
	if err := s.save(t); err != nil {
		s.mu.Lock()
		lt.task.Error = strings.TrimSpace(lt.task.Error + "\nsave the task: " + err.Error())
		s.mu.Unlock()
	}
}

// collaborate assembles the deployment's assembly in its places and runs the
// task's collaboration on it, logging its events.
func (s *deployments) collaborate(ctx context.Context, d deployment, t task, events *eventLog) (answer, state string, ended time.Time, err error) {
	at := s.places(d.ID)
	u, opts, err := s.build(d.Assembly, at)
	if err != nil {
		return "", "", time.Time{}, err
	}
	return collaborate(ctx, u, t.ID, t.Harness, t.Input, opts, events, *t.StartedAt)
}

// shutdown stops every worker, cancelling the tasks running, and waits until
// each has recorded how its task ended, or ctx is done.
func (s *deployments) shutdown(ctx context.Context) error {
	s.stop()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// file is a file in a tree of a deployment's place. Text holds the content of
// a text file of up to maxTextSize bytes, and is nil for any other.
type file struct {
	Path     string    `json:"path"` // slash-separated, relative to the tree
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Text     *string   `json:"text,omitempty"`
}

// files lists the files of a tree of the deployment's place, in path order,
// without their content.
func (s *deployments) files(id, tree string) ([]file, error) {
	root, err := s.tree(id, tree)
	if err != nil {
		return nil, err
	}
	paths, err := regularFiles(root)
	if err != nil {
		return nil, err
	}
	out := []file{}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		info, err := os.Stat(paths[p])
		if err != nil {
			return nil, err
		}
		out = append(out, file{Path: p, Size: info.Size(), Modified: info.ModTime().UTC()})
	}
	return out, nil
}

// file returns a file of a tree of the deployment's place, with its content
// when it is text.
func (s *deployments) file(id, tree, name string) (file, error) {
	root, err := s.tree(id, tree)
	if err != nil {
		return file{}, err
	}
	clean := path.Clean(name)
	if name == "" || clean != name || !fs.ValidPath(clean) || clean == "." {
		return file{}, fmt.Errorf("%w: %q is not a file path in the tree", errInvalid, name)
	}
	full := filepath.Join(root, filepath.FromSlash(clean))
	info, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return file{}, errNotFound
	}
	if err != nil {
		return file{}, err
	}
	text, _, err := readText(full)
	if err != nil {
		return file{}, err
	}
	return file{Path: clean, Size: info.Size(), Modified: info.ModTime().UTC(), Text: text}, nil
}

// tree returns the directory of a tree of the deployment's place.
func (s *deployments) tree(id, tree string) (string, error) {
	if _, err := s.get(id); err != nil {
		return "", err
	}
	if !slices.Contains(deploymentTrees, tree) {
		return "", fmt.Errorf("%w: no tree %q: there are %s", errInvalid, tree, strings.Join(deploymentTrees, " and "))
	}
	return filepath.Join(s.path(id), tree), nil
}
