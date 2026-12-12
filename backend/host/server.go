package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// server is the backend service: it stores assemblies and prompt fragments,
// test-runs drafts and publishes them.
type server struct {
	data       string // data directory
	kinds      map[string]kind
	assemblies *assemblies
	fragments  *fragments
	runs       *testRuns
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
	return s, nil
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

func (s *server) deleteAssembly(w http.ResponseWriter, r *http.Request) error {
	if err := s.assemblies.delete(r.PathValue("id")); err != nil {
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

// testEvents streams a test run's events as server-sent events: everything
// so far, then each new one as it happens, then an "end" event once the run
// has ended.
func (s *server) testEvents(w http.ResponseWriter, r *http.Request) error {
	_, log, err := s.runs.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		return errors.New("streaming is not supported")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	for next := 0; ; {
		events, closed, changed := log.since(next)
		for _, ev := range events {
			data, _ := json.Marshal(ev) // an event always marshals
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		next += len(events)
		if closed {
			fmt.Fprint(w, "event: end\ndata: {}\n\n")
		}
		flusher.Flush()
		if closed {
			return nil
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return nil
		}
	}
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
	case errors.Is(err, errPublished), errors.Is(err, errEnded), errors.Is(err, errRunning):
		status = http.StatusConflict
	}
	writeJSON(w, status, body)
}
