package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"harness"
)

const testTimeout = 10 * time.Second

// The test binary doubles as the agent: with HELPER set it acts as the agent
// process instead of running tests.
func TestMain(m *testing.M) {
	switch os.Getenv("HELPER") {
	case "edit": // add note.txt holding the input, delete remove.txt
		input, _ := io.ReadAll(os.Stdin)
		os.WriteFile("note.txt", input, 0o644)
		os.Remove("remove.txt")
		fmt.Print("done")
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "relay": // pass the input on to the instance "worker", then report its answer
		input, _ := io.ReadAll(os.Stdin)
		if strings.Contains(string(input), "<reply") {
			fmt.Printf("<done>relayed %s</done>", input)
		} else {
			fmt.Printf(`<send to="worker">%s</send>`, input)
		}
		os.Exit(0)
	case "stash": // count what is in the warehouse, then store the input there
		dir := os.Getenv("WAREHOUSE")
		found, _ := os.ReadDir(dir)
		input, _ := io.ReadAll(os.Stdin)
		os.WriteFile(filepath.Join(dir, "notes.txt"), input, 0o644)
		fmt.Printf("found %d", len(found))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// helperAgent runs the test binary as its agent process, telling it where its
// first writable warehouse is, and replies with the agent's output followed
// by the system prompt it was given, up to the collaboration guide: the guide
// shows the tags that end a reply, which the agent does not mean to use.
type helperAgent struct{ mode string }

func (h helperAgent) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	vars := map[string]string{"HELPER": h.mode}
	for _, d := range req.Dirs {
		if d.Write {
			vars["WAREHOUSE"] = d.Path
			break
		}
	}
	out, err := req.Env.Run(ctx, os.Args[0], nil, vars, req.Input, nil)
	if err != nil {
		return harness.Response{}, err
	}
	prompt, _, _ := strings.Cut(req.SystemPrompt, collaborationGuide)
	return harness.Response{Output: []byte(string(out) + "|" + strings.TrimSpace(prompt))}, nil
}

// collaborationGuide starts the guide every round of a collaboration gets.
const collaborationGuide = "# Collaboration"

var testKinds = map[string]kind{
	"editor":  {build: func(credential, string, map[string]string) harness.Harness { return helperAgent{"edit"} }},
	"relay":   {build: func(credential, string, map[string]string) harness.Harness { return helperAgent{"relay"} }},
	"sleeper": {build: func(credential, string, map[string]string) harness.Harness { return helperAgent{"sleep"} }},
	"stasher": {build: func(credential, string, map[string]string) harness.Harness { return helperAgent{"stash"} }},
	"tuned": {
		Options: []string{"level"},
		check: func(_, value string) error {
			_, err := positive(value)
			return err
		},
		build: func(credential, string, map[string]string) harness.Harness { return helperAgent{"edit"} },
	},
}

// fixture is a running service over a fresh data directory, and a workspace
// holding keep.txt and remove.txt.
type fixture struct {
	t         *testing.T
	url       string
	data      string // the service's data directory
	workspace string
	timeout   time.Duration // how long a test run may take
}

// newFixture serves the test kinds, with one credential "local".
func newFixture(t *testing.T) *fixture {
	t.Helper()
	return startFixture(t, testKinds, map[string]credential{"local": {BaseURL: "http://127.0.0.1:9", APIKey: "secret-key"}})
}

func startFixture(t *testing.T, kinds map[string]kind, creds map[string]credential) *fixture {
	t.Helper()
	data := t.TempDir()
	credsJSON, err := json.Marshal(creds)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "credentials.json"), credsJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	for name, text := range map[string]string{"keep.txt": "keep", "remove.txt": "remove me"} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := newServer(data, kinds)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.routes())
	t.Cleanup(func() {
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		if err := s.shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	return &fixture{t: t, url: srv.URL, data: data, workspace: workspace, timeout: testTimeout}
}

// call sends a JSON request and decodes a JSON response into out (if not
// nil), returning the status.
func (f *fixture) call(method, path string, body, out any) int {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, f.url+path, reader)
	if err != nil {
		f.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			f.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
	return resp.StatusCode
}

func (f *fixture) expect(want int, method, path string, body, out any) {
	f.t.Helper()
	if got := f.call(method, path, body, out); got != want {
		f.t.Fatalf("%s %s: status %d, want %d", method, path, got, want)
	}
}

// spec has one instance, "worker", of the given kind, alone.
func (f *fixture) spec(kind string, prompt ...string) spec {
	return spec{
		Collaboration: collaborationSpec{Type: "solo", Entry: "worker"},
		Harnesses: map[string]harnessSpec{
			"worker": {
				Kind: kind, Credential: "local", Model: "m", Prompt: prompt,
				Policy: policySpec{Files: []grantSpec{{Path: ".", Access: "write"}}},
			},
		},
	}
}

func (f *fixture) createAssembly(sp spec) assembly {
	f.t.Helper()
	var a assembly
	f.expect(http.StatusCreated, "POST", "/api/assemblies", assemblyBody{Name: "test", Spec: sp}, &a)
	return a
}

// startTest asks for a test run of the assembly with the given ID, in the
// fixture's workspace unless body names one, and expects the status want.
func (f *fixture) startTest(want int, id string, body map[string]any) testRun {
	f.t.Helper()
	body = maps.Clone(body)
	if _, ok := body["workspace"]; !ok {
		body["workspace"] = f.workspace
	}
	var run testRun
	f.expect(want, "POST", "/api/assemblies/"+id+"/test-runs", body, &run)
	return run
}

// testRunToEnd starts a test run and waits until it has ended.
func (f *fixture) testRunToEnd(id, input string) testRun {
	f.t.Helper()
	run := f.startTest(http.StatusCreated, id, map[string]any{"harness": "worker", "input": input})
	return f.awaitEnd(run.ID)
}

func (f *fixture) awaitEnd(runID string) testRun {
	f.t.Helper()
	deadline := time.Now().Add(f.timeout)
	for {
		var run testRun
		f.expect(http.StatusOK, "GET", "/api/test-runs/"+runID, nil, &run)
		if run.EndedAt != nil {
			return run
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("test run %s still %s", runID, run.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *fixture) putPrompt(name, text string) {
	f.t.Helper()
	f.expect(http.StatusOK, "PUT", "/api/prompts/"+name, map[string]string{"text": text}, nil)
}

func TestDraftTestPublish(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(f.spec("editor", "roles/worker"))
	if a.Status != statusDraft {
		t.Fatalf("new assembly is %s", a.Status)
	}

	// Not ready until its prompt fragment exists.
	var found struct{ Problems []string }
	f.expect(http.StatusOK, "GET", "/api/assemblies/"+a.ID+"/problems", nil, &found)
	if len(found.Problems) != 1 || !strings.Contains(found.Problems[0], `unknown fragment "roles/worker"`) {
		t.Fatalf("problems %v", found.Problems)
	}
	f.putPrompt("roles/worker", "Role v1")
	f.expect(http.StatusOK, "GET", "/api/assemblies/"+a.ID+"/problems", nil, &found)
	if len(found.Problems) != 0 {
		t.Fatalf("problems %v", found.Problems)
	}

	// The test run works on a copy: the result shows the edits, the real
	// workspace keeps its files.
	run := f.testRunToEnd(a.ID, "hello")
	if run.State != "succeeded" || run.Output != "done|Role v1" {
		t.Fatalf("state %s output %q error %q", run.State, run.Output, run.Error)
	}
	if len(run.Changes) != 2 {
		t.Fatalf("changes %+v", run.Changes)
	}
	note, removed := run.Changes[0], run.Changes[1]
	if note.Path != "note.txt" || note.Kind != "added" || !note.Text || note.After == nil || *note.After != "hello" || note.Before != nil {
		t.Fatalf("note.txt change %+v", note)
	}
	if removed.Path != "remove.txt" || removed.Kind != "deleted" || removed.Before == nil || *removed.Before != "remove me" {
		t.Fatalf("remove.txt change %+v", removed)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "note.txt")); !os.IsNotExist(err) {
		t.Fatal("the test run wrote to the real workspace")
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "remove.txt")); err != nil {
		t.Fatal("the test run deleted from the real workspace")
	}

	// Publishing freezes the assembly and the prompt text it uses.
	var published assembly
	f.expect(http.StatusOK, "POST", "/api/assemblies/"+a.ID+"/publish", nil, &published)
	if published.Status != statusPublished || published.PublishedAt == nil || published.Fragments["roles/worker"] != "Role v1" {
		t.Fatalf("published %+v", published)
	}
	f.expect(http.StatusConflict, "PUT", "/api/assemblies/"+a.ID, assemblyBody{Name: "x", Spec: f.spec("editor")}, nil)
	f.expect(http.StatusConflict, "POST", "/api/assemblies/"+a.ID+"/publish", nil, nil)

	f.putPrompt("roles/worker", "Role v2")
	if run := f.testRunToEnd(a.ID, "again"); run.Output != "done|Role v1" {
		t.Fatalf("published assembly ran with %q: its prompt must stay frozen", run.Output)
	}
}

func TestWarehousesStartEmptyInEveryTestRun(t *testing.T) {
	f := newFixture(t)
	sp := f.spec("stasher")
	worker := sp.Harnesses["worker"]
	worker.Warehouse = "mine"
	worker.Policy.Warehouses = []grantSpec{{Path: "theirs", Access: "read"}}
	sp.Harnesses["worker"] = worker
	sp.Harnesses["other"] = harnessSpec{Kind: "editor", Credential: "local", Model: "m", Warehouse: "theirs"}
	sp.Collaboration = collaborationSpec{Type: "custom", Entry: "worker"}
	a := f.createAssembly(sp)
	for range 2 {
		run := f.testRunToEnd(a.ID, "remember this")
		if run.State != "succeeded" || !strings.HasPrefix(run.Output, "found 0|") {
			t.Fatalf("state %s output %q error %q: want an empty warehouse", run.State, run.Output, run.Error)
		}
		if !strings.Contains(run.Output, `your own warehouse "mine", read-write`) ||
			!strings.Contains(run.Output, `warehouse "theirs", read-only`) {
			t.Fatalf("the agent was not told about its warehouses: %q", run.Output)
		}
		if len(run.WarehouseChanges) != 1 {
			t.Fatalf("warehouse changes %+v", run.WarehouseChanges)
		}
		if c := run.WarehouseChanges[0]; c.Path != "mine/notes.txt" || c.Kind != "added" || c.After == nil || *c.After != "remember this" {
			t.Fatalf("warehouse change %+v", c)
		}
		if len(run.Changes) != 0 {
			t.Fatalf("workspace changes %+v: the warehouse is not in the workspace", run.Changes)
		}
	}
}

func TestNotReadyIsRefused(t *testing.T) {
	f := newFixture(t)
	sp := spec{
		Concurrency: -1,
		MaxRounds:   -1,
		Harnesses: map[string]harnessSpec{
			"a": {
				Kind: "nope", Credential: "missing", Options: map[string]string{"x": "1"},
				Policy: policySpec{Files: []grantSpec{{Path: "../out", Access: "all"}}},
			},
			`say "hi"`: {Kind: "editor", Credential: "local", Model: "m"},
			"b": {
				Kind: "tuned", Credential: "local", Model: "m", Options: map[string]string{"bogus": "1", "level": "2"},
				Warehouse: "Shared",
				Policy: policySpec{Warehouses: []grantSpec{
					{Path: "c-wh/notes", Access: "read"},
					{Path: ".", Access: "all"},
					{Path: "elsewhere", Access: "read"},
				}},
			},
			"c": {Kind: "editor", Credential: "local", Model: "m", Warehouse: "c-wh"},
			"e": {Kind: "tuned", Credential: "local", Model: "m", Options: map[string]string{"level": "zero"}},
			"d": {Kind: "editor", Credential: "local", Model: "m", Warehouse: "c-wh"},
		},
	}
	a := f.createAssembly(sp)
	var body struct {
		Error    string
		Problems []string
	}
	f.expect(http.StatusUnprocessableEntity, "POST", "/api/assemblies/"+a.ID+"/publish", nil, &body)
	want := []string{
		"concurrency: must not be negative",
		"max_rounds: must not be negative",
		"collaboration.type: required",
		`harnesses: "say \"hi\"": names must not contain ", < or >`,
		`harnesses.a.kind: unknown kind "nope"`,
		`harnesses.a.credential: unknown credential "missing"`,
		"harnesses.a.model: required",
		`harnesses.a.policy.files[0].access: must be "read" or "write"`,
		`harnesses.b.options: "bogus" is not an option of tuned`,
		"harnesses.e.options.level: must be a whole number above 0",
		`harnesses.b.warehouse: "Shared" must consist of a-z, 0-9, _ and -`,
		`harnesses.b.policy.warehouses[0].path: "c-wh/notes" must name a whole warehouse: a-z, 0-9, _ and -`,
		`harnesses.b.policy.warehouses[1].access: must be "read" or "write"`,
		`harnesses.b.policy.warehouses[1].path: "." must name a whole warehouse: a-z, 0-9, _ and -`,
		`harnesses.b.policy.warehouses[2].path: no instance here has the warehouse "elsewhere"`,
		`harnesses.d.warehouse: "c-wh" is already the warehouse of c`,
	}
	for _, w := range want {
		if !slices.Contains(body.Problems, w) {
			t.Errorf("problems lack %q", w)
		}
	}
	if !slices.ContainsFunc(body.Problems, func(p string) bool { return strings.HasPrefix(p, "harnesses.a.policy.files[0].path:") }) {
		t.Error("problems lack the escaping path")
	}
	f.startTest(http.StatusUnprocessableEntity, a.ID, map[string]any{"harness": "b"})
	var still assembly
	f.expect(http.StatusOK, "GET", "/api/assemblies/"+a.ID, nil, &still)
	if still.Status != statusDraft {
		t.Fatal("a refused publish changed the assembly")
	}
}

func TestRequestValidation(t *testing.T) {
	f := newFixture(t)
	f.expect(http.StatusBadRequest, "POST", "/api/assemblies", map[string]any{"name": "x", "spec": map[string]any{"workspac": "/"}}, nil)
	f.expect(http.StatusBadRequest, "POST", "/api/assemblies", assemblyBody{Spec: f.spec("editor")}, nil)
	f.expect(http.StatusNotFound, "GET", "/api/assemblies/0123456789abcdef", nil, nil)
	f.expect(http.StatusNotFound, "GET", "/api/assemblies/..%2Fcredentials", nil, nil)
	a := f.createAssembly(f.spec("editor"))
	f.startTest(http.StatusBadRequest, a.ID, map[string]any{"harness": "nobody"})
	for _, workspace := range []string{"", "relative/dir", filepath.Join(f.workspace, "keep.txt"), filepath.Join(f.workspace, "missing")} {
		f.startTest(http.StatusBadRequest, a.ID, map[string]any{"harness": "worker", "workspace": workspace})
	}
	f.expect(http.StatusNotFound, "GET", "/api/test-runs/nope", nil, nil)
}

func TestPromptAPI(t *testing.T) {
	f := newFixture(t)
	f.putPrompt("roles/reviewer", "Review.")
	f.putPrompt("rules", "Be safe.")
	var names []string
	f.expect(http.StatusOK, "GET", "/api/prompts", nil, &names)
	if !slices.Equal(names, []string{"roles/reviewer", "rules"}) {
		t.Fatalf("names %v", names)
	}
	var got fragmentBody
	f.expect(http.StatusOK, "GET", "/api/prompts/roles/reviewer", nil, &got)
	if got.Text != "Review." {
		t.Fatalf("text %q", got.Text)
	}
	f.expect(http.StatusBadRequest, "PUT", "/api/prompts/rules", map[string]string{"text": "  "}, nil)
	f.expect(http.StatusBadRequest, "PUT", "/api/prompts/roles/x.md", map[string]string{"text": "x"}, nil)
	f.expect(http.StatusNoContent, "DELETE", "/api/prompts/rules", nil, nil)
	f.expect(http.StatusNotFound, "GET", "/api/prompts/rules", nil, nil)
	f.expect(http.StatusNotFound, "DELETE", "/api/prompts/rules", nil, nil)
}

func TestCredentialsAreListedByName(t *testing.T) {
	f := newFixture(t)
	var names []string
	f.expect(http.StatusOK, "GET", "/api/credentials", nil, &names)
	if !slices.Equal(names, []string{"local"}) {
		t.Fatalf("credentials %v", names)
	}
	var kinds map[string]kind
	f.expect(http.StatusOK, "GET", "/api/kinds", nil, &kinds)
	if !slices.Equal(kinds["tuned"].Options, []string{"level"}) {
		t.Fatalf("kinds %+v", kinds)
	}
}

func TestEmptyListsAreArrays(t *testing.T) {
	f := startFixture(t, testKinds, map[string]credential{})
	for path, want := range map[string]string{
		"/api/credentials": "[]",
		"/api/prompts":     "[]",
		"/api/assemblies":  "[]",
		"/api/test-runs":   "[]",
	} {
		var raw json.RawMessage
		f.expect(http.StatusOK, "GET", path, nil, &raw)
		if string(raw) != want {
			t.Errorf("%s = %s, want %s", path, raw, want)
		}
	}
	var kinds map[string]json.RawMessage
	f.expect(http.StatusOK, "GET", "/api/kinds", nil, &kinds)
	if string(kinds["editor"]) != `{"options":[]}` {
		t.Errorf("kind without options = %s", kinds["editor"])
	}
}

func TestCancelTestRun(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(f.spec("sleeper"))
	run := f.startTest(http.StatusCreated, a.ID, map[string]any{"harness": "worker"})
	f.expect(http.StatusNoContent, "POST", "/api/test-runs/"+run.ID+"/cancel", nil, nil)
	if ended := f.awaitEnd(run.ID); ended.State != "cancelled" {
		t.Fatalf("state %s", ended.State)
	}
	f.expect(http.StatusConflict, "POST", "/api/test-runs/"+run.ID+"/cancel", nil, nil)
}

func TestTestRunTimesOut(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(f.spec("sleeper"))
	run := f.startTest(http.StatusCreated, a.ID, map[string]any{"harness": "worker", "timeout_seconds": 1})
	if ended := f.awaitEnd(run.ID); ended.State != "timed_out" {
		t.Fatalf("state %s, error %q; want it timed out", ended.State, ended.Error)
	}
}

// TestTestRunIsKept: what a run leaves stays in its directory after it ends,
// and the run is still there after a restart, until it is deleted.
func TestTestRunIsKept(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(f.spec("editor"))
	run := f.testRunToEnd(a.ID, "kept")
	dir := filepath.Join(f.data, "test-runs", run.ID)
	if note, err := os.ReadFile(filepath.Join(dir, "workspace", "note.txt")); err != nil || string(note) != "kept" {
		t.Fatalf("the run's workspace holds %q, %v; want the agent's note", note, err)
	}
	events, err := os.ReadFile(filepath.Join(dir, eventsFile))
	if err != nil || !bytes.Contains(events, []byte(`"kind":"state.succeeded"`)) {
		t.Fatalf("events file %s, %v: want every event, the end included", events, err)
	}

	restarted, err := newServer(f.data, testKinds)
	if err != nil {
		t.Fatal(err)
	}
	again, log, err := restarted.runs.get(run.ID)
	if err != nil || again.State != "succeeded" || again.Output != run.Output || len(again.Changes) != len(run.Changes) {
		t.Fatalf("after a restart: %+v, %v; want the run as it ended", again, err)
	}
	if replayed, closed, _ := log.since(0); !closed || len(replayed) == 0 || replayed[len(replayed)-1].Kind != "state.succeeded" {
		t.Fatalf("after a restart the events are %v (closed %v); want them all", replayed, closed)
	}

	f.expect(http.StatusNoContent, "DELETE", "/api/test-runs/"+run.ID, nil, nil)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the run's directory is still there: %v", err)
	}
	f.expect(http.StatusNotFound, "GET", "/api/test-runs/"+run.ID, nil, nil)
	f.expect(http.StatusNotFound, "DELETE", "/api/test-runs/"+run.ID, nil, nil)
}

func TestRunningTestRunIsNotDeleted(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(f.spec("sleeper"))
	run := f.startTest(http.StatusCreated, a.ID, map[string]any{"harness": "worker"})
	f.expect(http.StatusConflict, "DELETE", "/api/test-runs/"+run.ID, nil, nil)
	f.expect(http.StatusNoContent, "POST", "/api/test-runs/"+run.ID+"/cancel", nil, nil)
	f.awaitEnd(run.ID)
	f.expect(http.StatusNoContent, "DELETE", "/api/test-runs/"+run.ID, nil, nil)
}

// TestInterruptedTestRunIsFoundFailed: a run the service stopped in the
// middle of is failed on the next start, and says why.
func TestInterruptedTestRunIsFoundFailed(t *testing.T) {
	data := t.TempDir()
	runs, err := loadTestRuns(filepath.Join(data, "test-runs"))
	if err != nil {
		t.Fatal(err)
	}
	cut := testRun{ID: newID(), State: "running", Changes: []change{}, WarehouseChanges: []change{}, StartedAt: time.Now().UTC()}
	if err := os.MkdirAll(runs.path(cut.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runs.save(cut); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(data, "test-runs", newID()), 0o755); err != nil { // never started
		t.Fatal(err)
	}
	s, err := newServer(data, testKinds)
	if err != nil {
		t.Fatal(err)
	}
	found := s.runs.list("")
	if len(found) != 1 || found[0].ID != cut.ID || found[0].State != "failed" || found[0].EndedAt == nil ||
		!strings.Contains(found[0].Error, "stopped") {
		t.Fatalf("runs %+v: want the cut run, failed", found)
	}
	// It stays failed.
	if reloaded, err := loadTestRuns(filepath.Join(data, "test-runs")); err != nil || reloaded.list("")[0].State != "failed" {
		t.Fatalf("reloaded: %v", err)
	}
}

func TestTestRunEvents(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(f.spec("editor"))
	run := f.testRunToEnd(a.ID, "x") // joining after the end still replays everything
	resp, err := http.Get(f.url + "/api/test-runs/" + run.ID + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	var own, round []string // the kinds of the run's own events, and of its round's
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		if line == "event: end" {
			break
		}
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var ev event
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Task == run.ID {
				own = append(own, ev.Kind)
			} else {
				round = append(round, ev.Kind)
				if ev.Agent != "worker" {
					t.Errorf("a %s event of the round names agent %q, want worker", ev.Kind, ev.Agent)
				}
			}
		}
	}
	if want := []string{"state.running", "a2a.status", "a2a.status", "state.succeeded"}; !slices.Equal(own, want) {
		t.Errorf("the run's events %v, want %v", own, want)
	}
	if want := []string{"state.running", "state.succeeded"}; !slices.Equal(round, want) {
		t.Errorf("its round's events %v, want %v", round, want)
	}
}

// TestTestRunCollaborates gives the input to a lead that passes it on to a
// worker and reports the worker's answer.
func TestTestRunCollaborates(t *testing.T) {
	f := newFixture(t)
	sp := f.spec("editor")
	sp.Harnesses["lead"] = harnessSpec{Kind: "relay", Credential: "local", Model: "m"}
	sp.Collaboration = collaborationSpec{Type: "supervisor", Entry: "lead"}
	a := f.createAssembly(sp)
	// With no instance named, the input goes to the entry.
	run := f.awaitEnd(f.startTest(http.StatusCreated, a.ID, map[string]any{"input": "hello"}).ID)
	if run.State != "succeeded" || !strings.HasPrefix(run.Output, "relayed <reply from=\"worker\" status=\"completed\">\ndone") {
		t.Fatalf("state %s output %q error %q: want the lead to report the worker's answer", run.State, run.Output, run.Error)
	}
	if len(run.Changes) != 2 || run.Changes[0].Path != "note.txt" || *run.Changes[0].After != "<message from=\"lead\">\nhello\n</message>" {
		t.Fatalf("changes %+v: want the worker's note of the lead's message", run.Changes)
	}
	if run.Harness != "lead" {
		t.Fatalf("the run went to %q, want the entry", run.Harness)
	}
}

func TestTestRunWithoutEntryNeedsAnInstance(t *testing.T) {
	f := newFixture(t)
	sp := f.spec("editor")
	sp.Collaboration = collaborationSpec{Type: "custom"}
	a := f.createAssembly(sp)
	f.startTest(http.StatusBadRequest, a.ID, map[string]any{"input": "x"})
	if run := f.testRunToEnd(a.ID, "x"); run.State != "succeeded" {
		t.Fatalf("naming the instance: state %s, error %q", run.State, run.Error)
	}
}

func TestListTestRunsByAssembly(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(f.spec("editor"))
	b := f.createAssembly(f.spec("editor"))
	f.testRunToEnd(a.ID, "1")
	f.testRunToEnd(b.ID, "2")
	var runs []testRun
	f.expect(http.StatusOK, "GET", "/api/test-runs?assembly="+a.ID, nil, &runs)
	if len(runs) != 1 || runs[0].Assembly != a.ID {
		t.Fatalf("runs %+v", runs)
	}
	f.expect(http.StatusOK, "GET", "/api/test-runs", nil, &runs)
	if len(runs) != 2 {
		t.Fatalf("%d runs", len(runs))
	}
}
