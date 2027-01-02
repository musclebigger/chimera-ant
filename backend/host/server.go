package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"entry/taskboard"
	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"oversight/kcp"
	"oversight/trace"
	tracesql "oversight/trace/sqlite"
)

// server is the backend service: it stores assemblies and prompt fragments,
// test-runs drafts and publishes them, and serves Knowledge Control Plane over
// a knowledge database.
type server struct {
	data       string // data directory
	kinds      map[string]kind
	assemblies *assemblies
	fragments  *fragments
	runs       *testRuns
	traceStore trace.Store
	trace      *trace.Recorder
	// traceDown says why the trace's store could not be opened, if it
	// could not: the service runs on, the trace keeping nothing.
	traceDown  error
	traceClose func() error
	// kcp is Knowledge Control Plane over the knowledge database, nil if
	// it could not be opened, kcpDown saying why: the service runs on.
	kcp      *kcp.Panel
	kcpDown  error
	kcpClose func() error
	// origins are the origins, beside this machine's, a correction is taken
	// from: those the panel is served from elsewhere.
	origins []string
	// knowledgePath is the knowledge database's absolute path, which the
	// assistant's tools open; assistant keeps its conversations, run as
	// assistantConfig says.
	knowledgePath   string
	assistant       *assistant
	assistantConfig assistantConfig
	// board is the Task Board, nil if it could not be opened, boardDown
	// saying why: the service runs on.
	board       *taskboard.Board
	boardDown   error
	boardLimits boardLimits
	// records holds, by its ID, the event log of each Evaluation answering
	// now, which is watched as it is written (see evaluations.go).
	recordsMu sync.Mutex
	records   map[string]*eventLog
	// handing, while the board hands its tasks over to an Evaluation, is
	// closed once it stops; nil when it hands none over.
	handing chan struct{}
}

// newServer returns the service keeping its data in data and serving
// Knowledge Control Plane over the knowledge database at knowledge, the one in
// data if that is empty.
func newServer(data, knowledge string, kinds map[string]kind) (*server, error) {
	// Absolute, as the agents are given paths in it while they work
	// elsewhere.
	data, err := filepath.Abs(data)
	if err != nil {
		return nil, err
	}
	s := &server{
		data:        data,
		kinds:       kinds,
		assemblies:  &assemblies{dir: filepath.Join(data, "assemblies")},
		fragments:   &fragments{dir: filepath.Join(data, "prompts")},
		boardLimits: defaultBoardLimits,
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
	if store, err := tracesql.Open(filepath.Join(data, "trace.db")); err != nil {
		s.traceDown = err
		s.traceStore = trace.Unavailable(fmt.Errorf("%w: %v", errTraceUnavailable, err))
		log.Printf("the behavior trace is unavailable, the service runs on without it: %v", err)
	} else {
		s.traceStore, s.traceClose = store, store.Close
	}
	s.trace = trace.NewRecorder(s.traceStore, traceCapacity)
	if knowledge == "" {
		knowledge = filepath.Join(data, "knowledge.db")
	}
	if s.knowledgePath, err = filepath.Abs(knowledge); err != nil {
		return nil, err
	}
	if s.board, err = taskboard.Open(filepath.Join(data, "taskboard"), http.DefaultClient); err != nil {
		s.boardDown = err
		log.Printf("the task board is unavailable, the service runs on without it: %v", err)
	}
	if s.assistant, err = newAssistant(filepath.Join(data, "kcp-assistant")); err != nil {
		return nil, err
	}
	if store, err := knowledgesql.Open(knowledge); err != nil {
		s.kcpDown = err
		log.Printf("the knowledge control plane is unavailable, the service runs on without it: %v", err)
	} else {
		rt := runtime.New(store)
		s.kcp, s.kcpClose = kcp.New(rt), rt.Close
	}
	return s, nil
}

// shutdown cancels every test run still going and waits until each has wound
// down, and until the events recorded are kept, or ctx is done.
func (s *server) shutdown(ctx context.Context) error {
	err := errors.Join(s.runs.shutdown(ctx), s.assistant.shutdown(ctx), s.trace.Close(ctx), s.handedOver(ctx))
	if s.traceClose != nil {
		err = errors.Join(err, s.traceClose())
	}
	if s.kcpClose != nil {
		err = errors.Join(err, s.kcpClose())
	}
	return err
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

	handle("GET /api/taskboard/submissions", s.listSubmissions)
	handle("POST /api/taskboard/submissions", s.submit)
	handle("GET /api/taskboard/submissions/{id}", s.getSubmission)
	handle("GET /api/evaluations/{id}", s.getEvaluation)
	handle("GET /api/evaluations/{id}/events", s.evaluationEvents)

	handle("POST /api/trace/events", s.recordEvent)
	handle("GET /api/trace/events", s.listEvents)
	handle("GET /api/trace/health", s.traceHealth)

	handle("GET /api/kcp/overview", s.kcpOverview)
	handle("GET /api/kcp/scopes", s.kcpScopes)
	handle("GET /api/kcp/objects", s.kcpObjects)
	handle("GET /api/kcp/object", s.kcpObject)
	handle("GET /api/kcp/graph", s.kcpGraph)
	handle("GET /api/kcp/diff", s.kcpDiff)
	handle("GET /api/kcp/runs", s.kcpRuns)
	handle("GET /api/kcp/corrections", s.kcpCorrections)
	handle("POST /api/kcp/corrections", s.kcpCorrect)
	handle("GET /api/kcp/contracts", s.kcpContracts)

	handle("GET /api/kcp/assistant", s.assistantStatus)
	handle("GET /api/kcp/assistant/conversations", s.listConversations)
	handle("POST /api/kcp/assistant/conversations", s.startConversation)
	handle("GET /api/kcp/assistant/conversations/{id}/events", s.conversationEvents)
	handle("POST /api/kcp/assistant/conversations/{id}/questions", s.askAssistant)
	handle("POST /api/kcp/assistant/conversations/{id}/cancel", s.cancelAssistant)
	return mux
}

// Kinds of instances, those a space provides among them, and credentials: read
// only; credentials are listed by name.

func (s *server) listKinds(w http.ResponseWriter, _ *http.Request) error {
	out := make(map[string]kind, len(s.kinds))
	for name, k := range s.kinds {
		k.Options = append([]string{}, k.Options...) // [] rather than null
		out[name] = k
	}
	for _, name := range spaceKinds {
		out[name] = kind{Options: []string{}, Space: true}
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
// test runs, unless a test run of it is running.
func (s *server) deleteAssembly(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if _, err := s.assemblies.get(id); err != nil {
		return err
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
	case errors.Is(err, errTooLarge):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, errNotJSON), errors.Is(err, errNotZip):
		status = http.StatusUnsupportedMediaType
	case errors.Is(err, errOtherOrigin):
		status = http.StatusForbidden
	case errors.Is(err, errTraceUnavailable), errors.Is(err, errKCPUnavailable), errors.Is(err, errAssistantUnavailable), errors.Is(err, errBoardUnavailable):
		status = http.StatusServiceUnavailable
	case errors.Is(err, errPublished), errors.Is(err, errEnded), errors.Is(err, errRunning), errors.Is(err, errConflicting), errors.Is(err, errAnswering):
		status = http.StatusConflict
	}
	writeJSON(w, status, body)
}
