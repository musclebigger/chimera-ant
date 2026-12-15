package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// publishAssembly creates the assembly sp describes and publishes it.
func (f *fixture) publishAssembly(sp spec) assembly {
	f.t.Helper()
	a := f.createAssembly(sp)
	f.expect(http.StatusOK, "POST", "/api/assemblies/"+a.ID+"/publish", nil, &a)
	return a
}

// deploy deploys the published assembly a, its workspace a copy of the
// fixture's.
func (f *fixture) deploy(a assembly) deployment {
	f.t.Helper()
	var d deployment
	f.expect(http.StatusCreated, "POST", "/api/deployments",
		map[string]any{"name": "d", "assembly": a.ID, "workspace": f.workspace}, &d)
	return d
}

func (f *fixture) submit(d deployment, input string) task {
	f.t.Helper()
	var t task
	f.expect(http.StatusCreated, "POST", "/api/deployments/"+d.ID+"/tasks", map[string]any{"input": input}, &t)
	return t
}

// awaitTask waits until a deployment's task has ended.
func (f *fixture) awaitTask(t task) task {
	f.t.Helper()
	deadline := time.Now().Add(f.timeout)
	for {
		var got task
		f.expect(http.StatusOK, "GET", "/api/deployments/"+t.Deployment+"/tasks/"+t.ID, nil, &got)
		if got.EndedAt != nil {
			return got
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("task %s still %s", t.ID, got.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// awaitState waits until a deployment's task is in the given state.
func (f *fixture) awaitState(t task, state string) {
	f.t.Helper()
	deadline := time.Now().Add(f.timeout)
	for {
		var got task
		f.expect(http.StatusOK, "GET", "/api/deployments/"+t.Deployment+"/tasks/"+t.ID, nil, &got)
		if got.State == state {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("task %s is %s, want %s", t.ID, got.State, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// stashing has one instance, "worker", that counts what its warehouse holds,
// then stores its input there.
func (f *fixture) stashing() spec {
	sp := f.spec("stasher")
	worker := sp.Harnesses["worker"]
	worker.Warehouse = "notes"
	sp.Harnesses["worker"] = worker
	return sp
}

// TestTasksBuildOnEachOther: a deployment's tasks run one after another on
// the same warehouses, so the second finds what the first stored, and on a
// copy of the workspace it was given, which is never touched.
func TestTasksBuildOnEachOther(t *testing.T) {
	f := newFixture(t)
	d := f.deploy(f.publishAssembly(f.stashing()))
	first, second := f.submit(d, "first"), f.submit(d, "second")
	if first.State != "queued" || first.Harness != "worker" {
		t.Fatalf("submitted %+v: want it queued for the entry", first)
	}
	first, second = f.awaitTask(first), f.awaitTask(second)
	if first.State != "succeeded" || !strings.HasPrefix(first.Output, "found 0") {
		t.Fatalf("first: %s %q %q: want it to find an empty warehouse", first.State, first.Output, first.Error)
	}
	if second.State != "succeeded" || !strings.HasPrefix(second.Output, "found 1") {
		t.Fatalf("second: %s %q %q: want it to find what the first stored", second.State, second.Output, second.Error)
	}
	if second.StartedAt.Before(*first.EndedAt) {
		t.Fatalf("the second task started at %v, before the first ended at %v", second.StartedAt, first.EndedAt)
	}
	var tasks []task
	f.expect(http.StatusOK, "GET", "/api/deployments/"+d.ID+"/tasks", nil, &tasks)
	if len(tasks) != 2 || tasks[0].ID != first.ID || tasks[1].ID != second.ID {
		t.Fatalf("tasks %+v: want both, in the order they were given", tasks)
	}

	var files []file
	f.expect(http.StatusOK, "GET", "/api/deployments/"+d.ID+"/files/warehouses", nil, &files)
	if len(files) != 1 || files[0].Path != "notes/notes.txt" || files[0].Text != nil {
		t.Fatalf("warehouse files %+v: want the stored note, listed without its content", files)
	}
	var note file
	f.expect(http.StatusOK, "GET", "/api/deployments/"+d.ID+"/files/warehouses/notes/notes.txt", nil, &note)
	if note.Text == nil || *note.Text != "second" {
		t.Fatalf("note %+v: want what the second task stored", note)
	}
	f.expect(http.StatusOK, "GET", "/api/deployments/"+d.ID+"/files/workspace/keep.txt", nil, &note)
	if note.Text == nil || *note.Text != "keep" {
		t.Fatalf("workspace file %+v: want the copy of the given workspace", note)
	}
}

func TestQueuedTaskWaitsAndCanBeCancelled(t *testing.T) {
	f := newFixture(t)
	d := f.deploy(f.publishAssembly(f.spec("sleeper")))
	busy, waiting := f.submit(d, "busy"), f.submit(d, "waiting")
	f.awaitState(busy, "running")
	var got task
	f.expect(http.StatusOK, "GET", "/api/deployments/"+d.ID+"/tasks/"+waiting.ID, nil, &got)
	if got.State != "queued" || got.StartedAt != nil {
		t.Fatalf("second task %+v: want it queued behind the running one", got)
	}
	f.expect(http.StatusConflict, "DELETE", "/api/deployments/"+d.ID, nil, nil)
	f.expect(http.StatusNoContent, "POST", "/api/deployments/"+d.ID+"/tasks/"+waiting.ID+"/cancel", nil, nil)
	if got = f.awaitTask(waiting); got.State != "cancelled" || got.StartedAt != nil {
		t.Fatalf("cancelled while queued: %+v: want it never started", got)
	}
	f.expect(http.StatusNoContent, "POST", "/api/deployments/"+d.ID+"/tasks/"+busy.ID+"/cancel", nil, nil)
	if got = f.awaitTask(busy); got.State != "cancelled" {
		t.Fatalf("cancelled while running: state %s", got.State)
	}
	f.expect(http.StatusConflict, "POST", "/api/deployments/"+d.ID+"/tasks/"+busy.ID+"/cancel", nil, nil)

	f.expect(http.StatusNoContent, "DELETE", "/api/deployments/"+d.ID, nil, nil)
	if _, err := os.Stat(filepath.Join(f.data, "deployments", d.ID)); !os.IsNotExist(err) {
		t.Fatalf("the deployment's directory is still there: %v", err)
	}
	f.expect(http.StatusNotFound, "GET", "/api/deployments/"+d.ID, nil, nil)
}

// TestDeploymentsSurviveARestart: on start, a deployment's tasks are back as
// they were: a task the service stopped in the middle of is failed, and a
// queued one runs.
func TestDeploymentsSurviveARestart(t *testing.T) {
	f := newFixture(t)
	d := f.deploy(f.publishAssembly(f.stashing()))
	done := f.awaitTask(f.submit(d, "kept"))

	data := t.TempDir()
	if err := copyTree(f.data, data); err != nil {
		t.Fatal(err)
	}
	stored := &deployments{dir: filepath.Join(data, "deployments")}
	cut := task{ID: newID(), Deployment: d.ID, Harness: "worker", Input: "cut", State: "running", QueuedAt: time.Now().UTC()}
	queued := task{ID: newID(), Deployment: d.ID, Harness: "worker", Input: "queued", State: "queued", QueuedAt: time.Now().UTC()}
	for _, tk := range []task{cut, queued} {
		if err := os.MkdirAll(stored.taskPath(d.ID, tk.ID), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := stored.save(tk); err != nil {
			t.Fatal(err)
		}
	}

	s, err := newServer(data, testKinds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.shutdown(t.Context()) })
	again, log, err := s.deployments.task(d.ID, done.ID)
	if err != nil || again.State != "succeeded" || again.Output != done.Output {
		t.Fatalf("after a restart: %+v, %v; want the ended task as it was", again, err)
	}
	if events, closed, _ := log.since(0); !closed || len(events) == 0 || events[len(events)-1].Kind != "state.succeeded" {
		t.Fatalf("after a restart the events are %v (closed %v); want them all", events, closed)
	}
	if got, _, _ := s.deployments.task(d.ID, cut.ID); got.State != "failed" || !strings.Contains(got.Error, "stopped") {
		t.Fatalf("the cut task: %+v: want it failed, saying why", got)
	}
	deadline := time.Now().Add(testTimeout)
	for {
		got, _, err := s.deployments.task(d.ID, queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.EndedAt != nil {
			if got.State != "succeeded" || !strings.HasPrefix(got.Output, "found 1") {
				t.Fatalf("the queued task: %+v: want it run on the kept warehouse", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the queued task is still %s", got.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDeploymentValidation(t *testing.T) {
	f := newFixture(t)
	draft := f.createAssembly(f.spec("editor"))
	published := f.publishAssembly(f.spec("editor"))
	for name, body := range map[string]map[string]any{
		"a draft":            {"name": "d", "assembly": draft.ID},
		"no assembly":        {"name": "d", "assembly": "0123456789abcdef"},
		"no name":            {"name": " ", "assembly": published.ID},
		"relative workspace": {"name": "d", "assembly": published.ID, "workspace": "relative"},
		"missing workspace":  {"name": "d", "assembly": published.ID, "workspace": filepath.Join(f.workspace, "missing")},
	} {
		if got := f.call("POST", "/api/deployments", body, nil); got != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, got)
		}
	}
	var empty deployment
	f.expect(http.StatusCreated, "POST", "/api/deployments", map[string]any{"name": "d", "assembly": published.ID}, &empty)
	var files []file
	f.expect(http.StatusOK, "GET", "/api/deployments/"+empty.ID+"/files/workspace", nil, &files)
	if len(files) != 0 {
		t.Fatalf("a deployment given no workspace has files %+v", files)
	}

	d := f.deploy(published)
	f.expect(http.StatusBadRequest, "POST", "/api/deployments/"+d.ID+"/tasks", map[string]any{"harness": "nobody"}, nil)
	f.expect(http.StatusBadRequest, "POST", "/api/deployments/"+d.ID+"/tasks", map[string]any{"timeout_seconds": -1}, nil)
	f.expect(http.StatusNotFound, "POST", "/api/deployments/0123456789abcdef/tasks", map[string]any{}, nil)
	f.expect(http.StatusNotFound, "GET", "/api/deployments/"+d.ID+"/tasks/0123456789abcdef", nil, nil)
	f.expect(http.StatusBadRequest, "GET", "/api/deployments/"+d.ID+"/files/conversations", nil, nil)
	// The router cleans a path of dot segments; encoded slashes reach the handler.
	f.expect(http.StatusBadRequest, "GET", "/api/deployments/"+d.ID+"/files/workspace/a%2F..%2F..%2Fdeployment.json", nil, nil)
	f.expect(http.StatusNotFound, "GET", "/api/deployments/"+d.ID+"/files/workspace/missing.txt", nil, nil)
}

// TestDeletingAnAssembly: a draft or a published assembly can be deleted,
// with its test runs, but not while a deployment runs it or a test run of it
// is running.
func TestDeletingAnAssembly(t *testing.T) {
	f := newFixture(t)
	published := f.publishAssembly(f.spec("editor"))
	run := f.testRunToEnd(published.ID, "x")
	d := f.deploy(published)
	f.expect(http.StatusConflict, "DELETE", "/api/assemblies/"+published.ID, nil, nil)
	f.expect(http.StatusNoContent, "DELETE", "/api/deployments/"+d.ID, nil, nil)
	f.expect(http.StatusNoContent, "DELETE", "/api/assemblies/"+published.ID, nil, nil)
	f.expect(http.StatusNotFound, "GET", "/api/assemblies/"+published.ID, nil, nil)
	f.expect(http.StatusNotFound, "GET", "/api/test-runs/"+run.ID, nil, nil)
	if _, err := os.Stat(filepath.Join(f.data, "test-runs", run.ID)); !os.IsNotExist(err) {
		t.Fatalf("the deleted assembly's test run is still on disk: %v", err)
	}

	draft := f.createAssembly(f.spec("sleeper"))
	going := f.startTest(http.StatusCreated, draft.ID, map[string]any{"harness": "worker"})
	f.expect(http.StatusConflict, "DELETE", "/api/assemblies/"+draft.ID, nil, nil)
	f.expect(http.StatusNoContent, "POST", "/api/test-runs/"+going.ID+"/cancel", nil, nil)
	f.awaitEnd(going.ID)
	f.expect(http.StatusNoContent, "DELETE", "/api/assemblies/"+draft.ID, nil, nil)
	f.expect(http.StatusNotFound, "GET", "/api/test-runs/"+going.ID, nil, nil)
}
