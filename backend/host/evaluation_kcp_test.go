package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"entry/taskboard"
	"knowledge/production"
	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"knowledge/semantic"
	"oversight/kcp"
	"taskagents"
)

// organize commits, as one version, what a worker found and Semantic Agents
// made of it: the node N-<name>, in the domain and under the concept and the
// index the first call makes, with its evidence, related to the node
// N-<after> if given.
func organize(ctx context.Context, rt *runtime.Runtime, name, after string) (runtime.Version, error) {
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "merchant", Version: "v1"}
	work, source := "W-"+name, semantic.Source{Work: "W-" + name, Candidate: "c1"}
	if err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}, work, "T-"+name,
		[]production.Candidate{{ID: "c1", Kind: semantic.Entity, Statement: "found " + name, Fields: []production.Field{field}}},
		production.Acceptance{Task: "T-" + name, Worker: "worker-1", By: "lead"}); err != nil {
		return 0, err
	}
	var ops []semantic.Op
	if after == "" {
		ops = append(ops, semantic.CreateDomain{ID: "D", Name: "payments"},
			semantic.DefineConcept{ID: "C", Domain: "D", Name: "merchant", Definition: "who is paid"},
			semantic.DefineRelationType{ID: "RT", Name: "follows", Definition: "comes after"})
	}
	node := "N-" + name
	ops = append(ops, semantic.AddNode{ID: node, Domain: "D", Kind: semantic.Entity, Statement: "marker " + name, Sources: []semantic.Source{source}},
		semantic.ClassifyNode{Node: node, Concept: "C"},
		semantic.RecordEvidence{ID: "E-" + name, Source: source, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "quoted " + name},
		semantic.LinkEvidence{ID: "L-" + name, Evidence: "E-" + name, Node: node, Stance: semantic.Supports},
		semantic.CreateIndex{ID: "X-" + name, Domain: "D", Scope: "scope " + name},
		semantic.SetIndexNodes{Index: "X-" + name, Nodes: []string{node}})
	if after != "" {
		ops = append(ops, semantic.Relate{ID: "R-" + name, Type: "RT", From: node, To: "N-" + after, Basis: []string{"E-" + name}})
	}
	receipt, err := rt.Submit(ctx, semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "organizer"},
		runtime.ChangeRequest{Run: "run-" + name, Key: "organize-" + name, Reason: "organize " + name, Ops: ops})
	if err != nil {
		return 0, err
	}
	return receipt.Request.Version, nil
}

// getJSON gets url into v and returns the status answered.
func getJSON(t *testing.T, url string, v any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK && v != nil {
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatalf("%s: %v", url, err)
		}
	}
	return resp.StatusCode
}

// layer gets how the semantic layer of the Evaluation id at url stands.
func layer(t *testing.T, url, id string) layerView {
	t.Helper()
	var v layerView
	if got := getJSON(t, url+"/api/evaluations/"+id+"/kcp", &v); got != http.StatusOK {
		t.Fatalf("the layer of %s: %d", id, got)
	}
	return v
}

// nodesAt lists the nodes a control plane shows, at version unless it is "".
func nodesAt(t *testing.T, plane, version string) []string {
	t.Helper()
	var l kcp.Listing
	if got := getJSON(t, plane+"/objects?kind=node&version="+version, &l); got != http.StatusOK {
		t.Fatalf("the nodes of %s at %q: %d", plane, version, got)
	}
	ids := []string{}
	for _, it := range l.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

func read(v runtime.Version) *runtime.Version { return &v }

// sameRead reports whether a and b say the same of the version an answer
// read.
func sameRead(a, b *runtime.Version) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// dataset is a dataset of the unscored tasks named.
func dataset(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		if err := os.CopyFS(filepath.Join(dir, name), os.DirFS(namedPack(t, name, false))); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestAnEvaluationsLayerIsSeenAsItIsOrganized: one service, started without
// naming any of the databases, two submissions. Before an Evaluation's
// knowledge database is made, and before anything is committed to it, its
// layer is said to be none or empty, looking makes nothing, and no other
// layer is shown instead. As Semantic Agents organize, the nodes, relations,
// indexes, evidence and diff there are are seen at once. The tasks of a
// submission see one layer; another submission's and the service's own hold
// none of it. The version an answer read is told apart from the version the
// submission is at, what came later is not in the earlier one, and where no
// answer says what it read, that is unknown. It takes no correction and has
// no assistant.
func TestAnEvaluationsLayerIsSeenAsItIsOrganized(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ev := e.Answerer.(*evaluator)
	// The run of q1 stops at each step until the test lets it go on.
	steps := make(chan struct{})
	step := func(ctx context.Context) error {
		for range 2 { // arrived, then let go on
			select {
			case steps <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	arrive := func() {
		t.Helper()
		select {
		case <-steps:
		case <-time.After(testTimeout):
			t.Fatal("the run did not come to its next step")
		}
	}
	ev.run = func(te *taskagents.Evaluation, ctx context.Context, task taskagents.Task) (taskagents.Result, error) {
		switch task.Package.Name {
		case "pack/q1":
			if err := step(ctx); err != nil { // the database is made, nothing organized
				return taskagents.Result{}, err
			}
			v, err := organize(ctx, te.Knowledge, "first", "")
			if err != nil {
				return taskagents.Result{}, err
			}
			return taskagents.Result{Answer: "3", Version: v}, step(ctx)
		case "pack/q2": // answers on what q1 left, and organizes more after
			_, err := organize(ctx, te.Knowledge, "second", "first")
			return taskagents.Result{Answer: "3", Version: 1}, err
		default: // organizes, and ends without an answer
			_, err := organize(ctx, te.Knowledge, "elsewhere", "")
			return taskagents.Result{}, err
		}
	}
	let := make(chan struct{})
	e.Answerer = holding{Answerer: ev, let: let}
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared, err := s.board.Submit(ctx, dataset(t, "q1", "q2"), "pair", "alice")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.board.Submit(ctx, namedPack(t, "elsewhere", false), "", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	taskOf := func(sub string, i int, want taskboard.State) taskboard.Task {
		t.Helper()
		deadline := time.Now().Add(testTimeout)
		for {
			got, _ := s.board.Submission(sub)
			if got.Tasks[i].State == want {
				return got.Tasks[i]
			}
			if time.Now().After(deadline) {
				t.Fatalf("task %d of %s did not come to %s: %+v", i, sub, want, got.Tasks[i])
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	q1 := taskOf(shared.ID, 0, taskboard.Running).Evaluation
	plane := func(id string) string { return srv.URL + "/api/evaluations/" + id + "/kcp" }

	// No database yet: said so, and looking makes none.
	if v := layer(t, srv.URL, q1); v.Layer != layerNone || !v.Going || v.AnswerRead != nil || v.Version != 0 ||
		v.Evaluation != q1 || v.Submission != shared.ID || v.SubmissionName != "pair" || v.Task != "pack/q1" || v.State != taskboard.Running {
		t.Errorf("before its database is made: %+v", v)
	}
	for name := range panelReads {
		if got := getJSON(t, plane(q1)+"/"+name, nil); got != http.StatusNotFound {
			t.Errorf("%s of no database: %d", name, got)
		}
	}
	if _, err := os.Stat(filepath.Dir(s.knowledgeOf(shared.ID))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("looking at a layer not there left something: %v", err)
	}

	// Made, nothing organized yet.
	close(let)
	arrive()
	if v := layer(t, srv.URL, q1); v.Layer != layerEmpty || v.Version != 0 || v.AnswerRead != nil {
		t.Errorf("before the first build: %+v", v)
	}
	if got := nodesAt(t, plane(q1), ""); len(got) != 0 {
		t.Errorf("an empty layer shows %v", got)
	}
	arrive() // goes on

	// Organized, the Evaluation still running.
	arrive()
	if v := layer(t, srv.URL, q1); v.Layer != layerReady || v.Version != 1 || v.AnswerRead != nil || v.State != taskboard.Running {
		t.Errorf("organized, not answered: %+v", v)
	}
	var o kcp.Overview
	getJSON(t, plane(q1)+"/overview", &o)
	if o.Version != 1 || o.Objects[semantic.KindNode]["classified"] != 1 || o.Objects[semantic.KindIndex]["active"] != 1 || o.Objects[semantic.KindEvidence]["active"] != 1 {
		t.Errorf("the overview while it runs: %+v", o)
	}
	arrive() // goes on, to its end

	ended := taskOf(shared.ID, 1, taskboard.Unscored)
	q2, elsewhere := ended.Evaluation, taskOf(other.ID, 0, taskboard.Failed).Evaluation
	for id, want := range map[string]layerView{
		q1:        {Version: 2, AnswerRead: read(1), State: taskboard.Unscored},
		q2:        {Version: 2, AnswerRead: read(1), State: taskboard.Unscored},
		elsewhere: {Version: 1, State: taskboard.Failed}, // no answer: what it read is unknown
	} {
		if v := layer(t, srv.URL, id); v.Layer != layerReady || v.Version != want.Version || !sameRead(v.AnswerRead, want.AnswerRead) || v.State != want.State || v.Going {
			t.Errorf("%s after: %+v, want %+v", id, v, want)
		}
	}

	// One layer for the submission's tasks, and no one else's.
	for id, want := range map[string][]string{q1: {"N-first", "N-second"}, q2: {"N-first", "N-second"}, elsewhere: {"N-elsewhere"}} {
		if got := nodesAt(t, plane(id), ""); !slices.Equal(got, want) {
			t.Errorf("the nodes of %s: %v, want %v", id, got, want)
		}
	}
	if got := nodesAt(t, srv.URL+"/api/kcp", ""); len(got) != 0 {
		t.Errorf("the service's own layer holds %v", got)
	}
	if got := getJSON(t, plane(elsewhere)+"/object?kind=node&id=N-first", nil); got != http.StatusNotFound {
		t.Errorf("another submission's node: %d", got)
	}

	// What there is of it: the relation, the evidence down to its field, the
	// index, and the changes each run made.
	var d struct {
		Trace     *runtime.Trace
		Relations []kcp.Item
	}
	getJSON(t, plane(q1)+"/object?kind=node&id=N-second", &d)
	if d.Trace == nil || len(d.Trace.Evidence) != 1 || d.Trace.Evidence[0].Evidence.Quote != "quoted second" || d.Trace.Evidence[0].Field.Name != "merchant" ||
		len(d.Relations) != 1 || d.Relations[0].ID != "R-second" {
		t.Errorf("N-second: %+v", d)
	}
	var g kcp.Graph
	getJSON(t, plane(q1)+"/graph?index=X-second", &g)
	if !slices.ContainsFunc(g.Vertices, func(v kcp.Vertex) bool { return v.ID == "N-second" }) || slices.ContainsFunc(g.Vertices, func(v kcp.Vertex) bool { return v.ID == "N-first" }) {
		t.Errorf("the graph under the index X-second: %+v", g)
	}
	var diff kcp.Diff
	getJSON(t, plane(q1)+"/diff?run=run-second", &diff)
	if len(diff.Proposals) != 1 || !slices.ContainsFunc(diff.Proposals[0].Changes, func(c runtime.Change) bool { return c.Object == "R-second" }) {
		t.Errorf("the diff of run-second: %+v", diff)
	}

	// The version q1's answer read, as it was: nothing of what came later.
	if got := nodesAt(t, plane(q1), "1"); !slices.Equal(got, []string{"N-first"}) {
		t.Errorf("at the version q1's answer read: %v", got)
	}
	getJSON(t, plane(q1)+"/diff?until=1", &diff)
	if len(diff.Proposals) != 1 || diff.Proposals[0].Request.Run != "run-first" {
		t.Errorf("the diff up to the version q1's answer read: %+v", diff)
	}
	if got := getJSON(t, plane(q1)+"/objects?kind=node&version=9", nil); got != http.StatusNotFound {
		t.Errorf("a version never committed: %d", got)
	}

	// An answer whose result is gone, holds none, or says no version: unknown.
	result := filepath.Join(s.evaluationsDir(), shared.ID, q1, resultFile)
	for _, kept := range []string{"", "{", `{"Answer":"3"}`, `{"Answer":"","Version":1}`, `{"Answer":"3","Version":-1}`} {
		if err := os.WriteFile(result, []byte(kept), 0o644); err != nil {
			t.Fatal(err)
		}
		if v := layer(t, srv.URL, q1); v.AnswerRead != nil {
			t.Errorf("the result %q: the answer read %d", kept, *v.AnswerRead)
		}
	}
	if err := os.WriteFile(result, []byte(`{"Answer":"3","Version":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := layer(t, srv.URL, q1); !sameRead(v.AnswerRead, read(0)) {
		t.Errorf("an answer of an empty layer: %+v", v)
	}
	if err := os.Remove(result); err != nil {
		t.Fatal(err)
	}
	if v := layer(t, srv.URL, q1); v.AnswerRead != nil || v.Layer != layerReady {
		t.Errorf("no result: %+v", v)
	}

	// Nothing of it is written from here, whatever is asked.
	before, err := os.ReadFile(s.knowledgeOf(shared.ID))
	if err != nil {
		t.Fatal(err)
	}
	correction := `{"Person":"alice","Key":"k","Type":"verification","Target":{"Kind":"node","ID":"N-first"},"Base":2,"Reason":"r",` +
		`"Ops":[{"Verb":"verify node","Op":{"Node":"N-first","Verification":"verified"}}]}`
	for path, want := range map[string]int{
		"/corrections": http.StatusMethodNotAllowed, "/overview": http.StatusMethodNotAllowed,
		"/assistant": http.StatusNotFound, "/assistant/conversations": http.StatusNotFound,
	} {
		resp, err := http.Post(plane(q1)+path, "application/json", strings.NewReader(correction))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("POST %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
	for _, base := range []string{plane(q1), srv.URL + "/api/kcp"} {
		var records []runtime.CorrectionRecord
		if getJSON(t, base+"/corrections", &records); len(records) != 0 {
			t.Errorf("corrections at %s: %+v", base, records)
		}
	}
	if after, _ := os.ReadFile(s.knowledgeOf(shared.ID)); string(after) != string(before) {
		t.Error("looking at the layer changed its database")
	}
}

// registered is a service whose board handed one task over, to an Evaluation
// that ended without an answer, and that Evaluation's ID.
func registered(t *testing.T) (s *server, url, sub, id string) {
	t.Helper()
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.Answerer.(*evaluator).run = func(*taskagents.Evaluation, context.Context, taskagents.Task) (taskagents.Result, error) {
		return taskagents.Result{}, nil
	}
	submitted, err := s.board.Submit(context.Background(), namedPack(t, "only", false), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.routes())
	t.Cleanup(srv.Close)
	return s, srv.URL, submitted.ID, awaitTask(t, s.board, submitted.ID, taskboard.Failed).Evaluation
}

// TestALayerIsFoundByARegisteredEvaluationAlone: an ID the board did not
// give an Evaluation, be it another's path, a submission's or a path out of
// the Evaluations' directory where a knowledge database is, finds nothing;
// and a database that is not one is said to be unreadable.
func TestALayerIsFoundByARegisteredEvaluationAlone(t *testing.T) {
	s, base, sub, id := registered(t)
	// Databases there to be found, if a path could name them.
	stray := "0123456789abcdef"
	for _, db := range []string{filepath.Join(s.data, "outside", "knowledge.db"), s.knowledgeOf(stray)} {
		if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
			t.Fatal(err)
		}
		knowledgeAt(t, db)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, bad := range []string{"nope", sub, sub + "-2", stray, stray + "-1", "../" + id, "../outside", "../../outside", `..\outside`,
		id + "/../" + id, filepath.Join(s.data, "outside"), id + "\x00", " " + id, strings.ToUpper(id) + "x"} {
		for _, path := range []string{"", "/overview", "/objects?kind=node", "/object?kind=node&id=N/1", "/graph", "/diff", "/runs", "/corrections"} {
			resp, err := client.Get(base + "/api/evaluations/" + url.PathEscape(bad) + "/kcp" + path)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			// A path the server would read as another is sent there, not answered.
			if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMovedPermanently && resp.StatusCode != http.StatusTemporaryRedirect {
				t.Errorf("Evaluation %q%s: %d", bad, path, resp.StatusCode)
			}
		}
	}
	if err := os.WriteFile(s.knowledgeOf(sub), []byte(strings.Repeat("no database", 1000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := layer(t, base, id); v.Layer != layerUnreadable || v.Problem == "" {
		t.Errorf("a file that is no database: %+v", v)
	}
	if got := getJSON(t, base+"/api/evaluations/"+id+"/kcp/overview", nil); got != http.StatusInternalServerError {
		t.Errorf("the overview of no database: %d", got)
	}
	// A database just being made has no tables yet.
	if err := os.WriteFile(s.knowledgeOf(sub), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if v := layer(t, base, id); v.Layer != layerNone {
		t.Errorf("a database with no tables yet: %+v", v)
	}
}

// TestLookingDoesNotHoldUpTheEvaluation: while people look at a layer, all
// of it, over and over, Semantic Agents commit to it as ever: no commit
// fails, and each look is of one version, with what that version has.
func TestLookingDoesNotHoldUpTheEvaluation(t *testing.T) {
	s, base, sub, id := registered(t)
	store, err := knowledgesql.Open(s.knowledgeOf(sub))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	defer rt.Close()
	ctx := context.Background()
	if _, err := organize(ctx, rt, "0", ""); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	looked := 0
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plane := base + "/api/evaluations/" + id + "/kcp"
			for last := runtime.Version(0); ; {
				select {
				case <-stop:
					return
				default:
				}
				var o kcp.Overview
				var g kcp.Graph
				for path, v := range map[string]any{"/overview": &o, "/graph": &g, "/diff?limit=30": nil, "/runs": nil, "/object?kind=node&id=N-0": nil} {
					resp, err := http.Get(plane + path)
					if err != nil {
						t.Error(err)
						return
					}
					if resp.StatusCode != http.StatusOK {
						t.Errorf("%s: %d", path, resp.StatusCode)
					} else if v != nil {
						if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
							t.Error(err)
						}
					}
					io.Copy(io.Discard, resp.Body) // so that the connection is used again
					resp.Body.Close()
				}
				nodes := 0
				for _, x := range g.Vertices {
					if x.Kind == semantic.KindNode {
						nodes++
					}
				}
				// Each version has one node more than the last.
				if o.Objects[semantic.KindNode]["classified"] != int(o.Version) || nodes != int(g.Version) || o.Version < last {
					t.Errorf("version %d has %v, the graph of %d %d nodes, after version %d", o.Version, o.Objects[semantic.KindNode], g.Version, nodes, last)
				}
				last = o.Version
				mu.Lock()
				looked++
				mu.Unlock()
			}
		}()
	}
	const commits = 120
	var slowest time.Duration
	for i := 1; i <= commits; i++ {
		began := time.Now()
		if _, err := organize(ctx, rt, fmt.Sprint(i), fmt.Sprint(i-1)); err != nil {
			t.Errorf("commit %d while it is looked at: %v", i, err)
		}
		slowest = max(slowest, time.Since(began))
	}
	close(stop)
	wg.Wait()
	if v := layer(t, base, id); v.Version != commits+1 {
		t.Errorf("after %d commits: %+v", commits+1, v)
	}
	t.Logf("%d commits, the slowest %s, over %d looks", commits, slowest, looked)
}

// TestALongLookIsGivenUp: a look that would go on reading past its limit is
// given up, saying so, before a commit waiting for it fails.
func TestALongLookIsGivenUp(t *testing.T) {
	t.Parallel()
	s, _, sub, id := registered(t)
	store, err := knowledgesql.Open(s.knowledgeOf(sub))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	defer rt.Close()
	if _, err := organize(context.Background(), rt, "0", ""); err != nil {
		t.Fatal(err)
	}
	reading := make(chan struct{})
	endless := s.overEvaluation(func(p *kcp.Panel, _ http.ResponseWriter, r *http.Request) error {
		close(reading)
		for {
			if _, err := p.Overview(r.Context()); err != nil {
				return err
			}
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetPathValue("id", id)
	gaveUp := make(chan error, 1)
	go func() { gaveUp <- endless(httptest.NewRecorder(), req) }()
	<-reading
	if _, err := organize(context.Background(), rt, "1", "0"); err != nil {
		t.Errorf("a commit during a long look: %v", err)
	}
	select {
	case err := <-gaveUp:
		if !errors.Is(err, errKCPUnavailable) {
			t.Errorf("given up with %v", err)
		}
	case <-time.After(layerReadLimit + testTimeout):
		t.Error("the look went on past its limit")
	}
}
