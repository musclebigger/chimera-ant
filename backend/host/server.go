package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"factory"
	"runner"
)

// server is the backend service: it stores assemblies and prompt fragments,
// test-runs drafts, publishes them and deploys what is published.
type server struct {
	data        string // data directory
	kinds       map[string]kind
	assemblies  *assemblies
	fragments   *fragments
	runs        *testRuns
	deployments *deployments
}

func newServer(data string, kinds map[string]kind) (*server, error) {
	s := &server{
		data:       data,
		kinds:      kinds,
		assemblies: &assemblies{dir: filepath.Join(data, "assemblies")},
		fragments:  &fragments{dir: filepath.Join(data, "prompts")},
	}
	for _, dir := range []string{s.assemblies.dir, s.fragments.dir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	runs, err := loadTestRuns(filepath.Join(data, "test-runs"))
	if err != nil {
		return nil, err
	}
	s.runs = runs
	deployments, err := loadDeployments(filepath.Join(data, "deployments"), s.buildDeployed)
	if err != nil {
		return nil, err
	}
	s.deployments = deployments
	return s, nil
}

// shutdown cancels every test run and deployment task still going and waits
// until each has wound down, or ctx is done.
func (s *server) shutdown(ctx context.Context) error {
	return errors.Join(s.runs.shutdown(ctx), s.deployments.shutdown(ctx))
}

func (s *server) credentialsPath() string { return filepath.Join(s.data, "credentials.json") }

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				writeError(w, err)
			}
		})
	}
	handle("GET /api/kinds", s.listKinds)
	handle("GET /api/credentials", s.listCredentials)

	handle("GET /api/prompts", s.listPrompts)
	handle("GET /api/prompts/{name...}", s.getPrompt)
	handle("PUT /api/prompts/{name...}", s.putPrompt)
	handle("DELETE /api/prompts/{name...}", s.deletePrompt)

	handle("GET /api/assemblies", s.listAssemblies)
	handle("POST /api/assemblies", s.createAssembly)
	handle("GET /api/assemblies/{id}", s.getAssembly)
	handle("PUT /api/assemblies/{id}", s.updateAssembly)
	handle("DELETE /api/assemblies/{id}", s.deleteAssembly)
	handle("GET /api/assemblies/{id}/problems", s.getProblems)
	handle("POST /api/assemblies/{id}/publish", s.publish)
	handle("POST /api/assemblies/{id}/test-runs", s.startTest)

	handle("GET /api/test-runs", s.listTests)
	handle("GET /api/test-runs/{id}", s.getTest)
	handle("POST /api/test-runs/{id}/cancel", s.cancelTest)
	handle("DELETE /api/test-runs/{id}", s.deleteTest)
	handle("GET /api/test-runs/{id}/events", s.testEvents)

	handle("GET /api/deployments", s.listDeployments)
	handle("POST /api/deployments", s.createDeployment)
	handle("GET /api/deployments/{id}", s.getDeployment)
	handle("DELETE /api/deployments/{id}", s.deleteDeployment)
	handle("GET /api/deployments/{id}/tasks", s.listTasks)
	handle("POST /api/deployments/{id}/tasks", s.submitTask)
	handle("GET /api/deployments/{id}/tasks/{task}", s.getTask)
	handle("POST /api/deployments/{id}/tasks/{task}/cancel", s.cancelTask)
	handle("GET /api/deployments/{id}/tasks/{task}/events", s.taskEvents)
	handle("GET /api/deployments/{id}/files/{tree}", s.listFiles)
	handle("GET /api/deployments/{id}/files/{tree}/{path...}", s.getFile)
	return mux
}

// Agent kinds and credentials: read only; credentials are listed by name.

func (s *server) listKinds(w http.ResponseWriter, _ *http.Request) error {
	out := make(map[string]kind, len(s.kinds))
	for name, k := range s.kinds {
		k.Options = append([]string{}, k.Options...) // [] rather than null
		out[name] = k
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *server) listCredentials(w http.ResponseWriter, _ *http.Request) error {
	creds, err := loadCredentials(s.credentialsPath())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, append([]string{}, slices.Sorted(maps.Keys(creds))...))
}

// Prompt fragments.

type fragmentBody struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

func (s *server) listPrompts(w http.ResponseWriter, _ *http.Request) error {
	names, err := s.fragments.names()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, names)
}

func (s *server) getPrompt(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	text, err := s.fragments.get(name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, fragmentBody{Name: name, Text: text})
}

func (s *server) putPrompt(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Text string `json:"text"`
	}
	if err := decode(w, r, &body); err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := s.fragments.put(name, body.Text); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, fragmentBody{Name: name, Text: body.Text})
}

func (s *server) deletePrompt(w http.ResponseWriter, r *http.Request) error {
	if err := s.fragments.delete(r.PathValue("name")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// Assemblies.

type assemblyBody struct {
	Name string `json:"name"`
	Spec spec   `json:"spec"`
}

func decodeAssembly(w http.ResponseWriter, r *http.Request) (assemblyBody, error) {
	var body assemblyBody
	if err := decode(w, r, &body); err != nil {
		return body, err
	}
	if body.Name == "" {
		return body, fmt.Errorf("%w: name is required", errInvalid)
	}
	return body, nil
}

func (s *server) listAssemblies(w http.ResponseWriter, _ *http.Request) error {
	list, err := s.assemblies.list()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, list)
}

func (s *server) createAssembly(w http.ResponseWriter, r *http.Request) error {
	body, err := decodeAssembly(w, r)
	if err != nil {
		return err
	}
	a, err := s.assemblies.create(body.Name, body.Spec)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, a)
}

func (s *server) getAssembly(w http.ResponseWriter, r *http.Request) error {
	a, err := s.assemblies.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

func (s *server) updateAssembly(w http.ResponseWriter, r *http.Request) error {
	body, err := decodeAssembly(w, r)
	if err != nil {
		return err
	}
	a, err := s.assemblies.update(r.PathValue("id"), body.Name, body.Spec)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

// deleteAssembly deletes an assembly, a draft or a published one, with its
// test runs, unless a deployment runs it or a test run of it is running.
func (s *server) deleteAssembly(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if _, err := s.assemblies.get(id); err != nil {
		return err
	}
	if s.deployments.uses(id) {
		return errDeployed
	}
	if err := s.runs.deleteOf(id); err != nil {
		return err
	}
	if err := s.assemblies.delete(id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) getProblems(w http.ResponseWriter, r *http.Request) error {
	a, err := s.assemblies.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	found, err := s.check(a)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string][]string{"problems": append([]string{}, found...)})
}

func (s *server) publish(w http.ResponseWriter, r *http.Request) error {
	a, err := s.assemblies.publish(r.PathValue("id"), s.freeze)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

// Test runs.

func (s *server) startTest(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Workspace      string `json:"workspace"`
		Harness        string `json:"harness"`
		Input          string `json:"input"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := decode(w, r, &body); err != nil {
		return err
	}
	a, err := s.assemblies.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	run, err := s.startTestRun(a, body.Workspace, body.Harness, body.Input, time.Duration(body.TimeoutSeconds)*time.Second)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, run)
}

func (s *server) listTests(w http.ResponseWriter, r *http.Request) error {
	return writeJSON(w, http.StatusOK, s.runs.list(r.URL.Query().Get("assembly")))
}

func (s *server) getTest(w http.ResponseWriter, r *http.Request) error {
	run, _, err := s.runs.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, run)
}

func (s *server) cancelTest(w http.ResponseWriter, r *http.Request) error {
	if err := s.runs.cancel(r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) deleteTest(w http.ResponseWriter, r *http.Request) error {
	if err := s.runs.delete(r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testEvents streams a test run's events (see streamEvents).
func (s *server) testEvents(w http.ResponseWriter, r *http.Request) error {
	_, log, err := s.runs.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	return streamEvents(w, r, log)
}

// Deployments.

// buildDeployed assembles the published assembly with the given ID in the
// given places, where it makes every warehouse the assembly refers to.
func (s *server) buildDeployed(id string, at places) (*factory.Unit, runner.Options, error) {
	a, err := s.assemblies.get(id)
	if err != nil {
		return nil, runner.Options{}, err
	}
	if err := s.ready(a); err != nil {
		return nil, runner.Options{}, err
	}
	for _, w := range a.Spec.warehouses() {
		if err := os.MkdirAll(filepath.Join(at.warehouses, w), 0o755); err != nil {
			return nil, runner.Options{}, err
		}
	}
	u, err := s.unit(a, at)
	return u, runner.Options{Concurrency: a.Spec.Concurrency}, err
}

func (s *server) listDeployments(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, s.deployments.list())
}

func (s *server) createDeployment(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Name      string `json:"name"`
		Assembly  string `json:"assembly"`
		Workspace string `json:"workspace"`
	}
	if err := decode(w, r, &body); err != nil {
		return err
	}
	if strings.TrimSpace(body.Name) == "" {
		return fmt.Errorf("%w: name is required", errInvalid)
	}
	a, err := s.assemblies.get(body.Assembly)
	if errors.Is(err, errNotFound) {
		return fmt.Errorf("%w: no assembly %q", errInvalid, body.Assembly)
	}
	if err != nil {
		return err
	}
	if a.Status != statusPublished {
		return fmt.Errorf("%w: only a published assembly can be deployed", errInvalid)
	}
	if body.Workspace != "" {
		if err := checkWorkspace(body.Workspace); err != nil {
			return err
		}
	}
	d := deployment{
		ID: newID(), Name: strings.TrimSpace(body.Name), Assembly: a.ID, Workspace: body.Workspace,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.deployments.create(d); err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, d)
}

func (s *server) getDeployment(w http.ResponseWriter, r *http.Request) error {
	d, err := s.deployments.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, d)
}

func (s *server) deleteDeployment(w http.ResponseWriter, r *http.Request) error {
	if err := s.deployments.delete(r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) listTasks(w http.ResponseWriter, r *http.Request) error {
	tasks, err := s.deployments.tasks(r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, tasks)
}

func (s *server) submitTask(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Harness        string `json:"harness"`
		Input          string `json:"input"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := decode(w, r, &body); err != nil {
		return err
	}
	d, err := s.deployments.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	a, err := s.assemblies.get(d.Assembly)
	if err != nil {
		return err
	}
	instance, err := a.Spec.instance(body.Harness)
	if err != nil {
		return err
	}
	if body.TimeoutSeconds < 0 {
		return fmt.Errorf("%w: negative timeout", errInvalid)
	}
	t, err := s.deployments.submit(task{
		ID: newID(), Deployment: d.ID, Harness: instance, Input: body.Input, TimeoutSeconds: body.TimeoutSeconds,
		State: "queued", QueuedAt: time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, t)
}

func (s *server) getTask(w http.ResponseWriter, r *http.Request) error {
	t, _, err := s.deployments.task(r.PathValue("id"), r.PathValue("task"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, t)
}

func (s *server) cancelTask(w http.ResponseWriter, r *http.Request) error {
	if err := s.deployments.cancel(r.PathValue("id"), r.PathValue("task")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// taskEvents streams a deployment task's events (see streamEvents).
func (s *server) taskEvents(w http.ResponseWriter, r *http.Request) error {
	_, log, err := s.deployments.task(r.PathValue("id"), r.PathValue("task"))
	if err != nil {
		return err
	}
	return streamEvents(w, r, log)
}

func (s *server) listFiles(w http.ResponseWriter, r *http.Request) error {
	files, err := s.deployments.files(r.PathValue("id"), r.PathValue("tree"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, files)
}

func (s *server) getFile(w http.ResponseWriter, r *http.Request) error {
	f, err := s.deployments.file(r.PathValue("id"), r.PathValue("tree"), r.PathValue("path"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, f)
}

// Helpers.

const maxBody = 8 << 20

// decode reads a JSON request body into v, refusing unknown fields.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", errInvalid, err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err = w.Write(data)
	return err
}

// writeError answers with {"error": ...}, plus "problems" for an assembly
// that is not ready.
func writeError(w http.ResponseWriter, err error) {
	body := map[string]any{"error": err.Error()}
	status := http.StatusInternalServerError
	var notReady *problemsError
	switch {
	case errors.As(err, &notReady):
		status, body["problems"] = http.StatusUnprocessableEntity, notReady.problems
	case errors.Is(err, errInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, errNotFound):
		status = http.StatusNotFound
	case errors.Is(err, errPublished), errors.Is(err, errEnded), errors.Is(err, errRunning), errors.Is(err, errBusy),
		errors.Is(err, errDeployed):
		status = http.StatusConflict
	}
	writeJSON(w, status, body)
}
