package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"knowledge/semantic"
	"oversight/kcp"
)

// knowledgeAt writes, at path, a knowledge database whose semantic layer has
// a node, N/1, an ID with a slash in it, read from a field of a worker's
// work, and returns the version that organized it.
func knowledgeAt(t *testing.T, path string) runtime.Version {
	t.Helper()
	store, err := knowledgesql.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	defer rt.Close()
	ctx := context.Background()
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "merchant", Version: "v1"}
	if err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}, "W1", "T1",
		[]production.Candidate{{ID: "c1", Kind: semantic.Entity, Statement: "merchant Crossfit_Hanna", Fields: []production.Field{field}}},
		production.Acceptance{Task: "T1", Worker: "worker-1", By: "task-lead"}); err != nil {
		t.Fatal(err)
	}
	receipt, err := rt.Submit(ctx, semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "organizer"}, runtime.ChangeRequest{
		Run: "R1", Key: "organize", Reason: "the first round",
		Ops: []semantic.Op{
			semantic.CreateDomain{ID: "D-pay", Name: "payments"},
			semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
			semantic.AddNode{ID: "N/1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
			semantic.ClassifyNode{Node: "N/1", Concept: "C-merchant"},
			// IDs a URL path would take for other ones, or for none.
			semantic.AddNode{ID: "x/../y//z", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
			semantic.AddNode{ID: "..", Domain: "D-pay", Kind: semantic.Entity, Statement: "dots", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
			semantic.AddNode{ID: "N%2F1", Domain: "D-pay", Kind: semantic.Entity, Statement: "escaped", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
			semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "merchant"}, Quote: "Crossfit_Hanna"},
			semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N/1", Stance: semantic.Supports},
		}})
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Request.Version
}

// kcpFixture serves Knowledge Control Plane over a knowledge database kept
// apart from the service's data, the service set up further as each of with
// says.
func kcpFixture(t *testing.T, with ...func(*server)) (*fixture, runtime.Version) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	organized := knowledgeAt(t, path)
	data := t.TempDir()
	s, err := newServer(data, path, testKinds)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range with {
		w(s)
	}
	shutDown(t, s)
	srv := httptest.NewServer(s.routes())
	t.Cleanup(srv.Close)
	return &fixture{t: t, url: srv.URL, data: data, timeout: testTimeout}, organized
}

// TestTheControlPlaneServesTheKnowledgeDatabaseItIsGiven: the semantic layer
// is browsed, an object shown with its evidence down to the field it was
// read from, its versions read and its proposals seen; what is asked wrongly
// is refused, and what is not there is not found.
func TestTheControlPlaneServesTheKnowledgeDatabaseItIsGiven(t *testing.T) {
	f, organized := kcpFixture(t)
	var o kcp.Overview
	f.expect(http.StatusOK, "GET", "/api/kcp/overview", nil, &o)
	if o.Version != organized || o.Now != organized || o.Objects[semantic.KindNode]["classified"] != 1 || len(o.Domains) != 1 {
		t.Errorf("overview: %+v", o)
	}
	var l kcp.Listing
	f.expect(http.StatusOK, "GET", "/api/kcp/objects?kind=node&concept=C-merchant", nil, &l)
	if len(l.Items) != 1 || l.Items[0].ID != "N/1" || l.Version != organized {
		t.Errorf("the merchants: %+v", l)
	}
	var none json.RawMessage
	f.expect(http.StatusOK, "GET", "/api/kcp/objects?kind=node&version=0", nil, &none)
	if string(none) != `{"Version":0,"Items":[]}` {
		t.Errorf("the empty layer lists %s", none)
	}
	var d struct {
		kcp.Item
		Version runtime.Version
		Trace   *runtime.Trace
		History []runtime.Change
	}
	f.expect(http.StatusOK, "GET", "/api/kcp/object?kind=node&id=N/1", nil, &d)
	if d.ID != "N/1" || d.Trace == nil || len(d.Trace.Evidence) != 1 || d.Trace.Evidence[0].Field.Version != "v1" || len(d.History) != 1 {
		t.Errorf("N/1: %+v", d)
	}
	for _, id := range []string{"x/../y//z", "..", "N%2F1", "N/1"} {
		var odd struct{ ID string }
		f.expect(http.StatusOK, "GET", "/api/kcp/object?"+url.Values{"kind": {"node"}, "id": {id}}.Encode(), nil, &odd)
		if odd.ID != id {
			t.Errorf("the node %q came back as %q", id, odd.ID)
		}
	}
	var diff kcp.Diff
	f.expect(http.StatusOK, "GET", "/api/kcp/diff?run=R1&limit=5", nil, &diff)
	if len(diff.Proposals) != 1 || diff.Proposals[0].Request.Reason != "the first round" || len(diff.Proposals[0].Changes) == 0 {
		t.Errorf("the run's proposals: %+v", diff)
	}
	var g kcp.Graph
	f.expect(http.StatusOK, "GET", "/api/kcp/graph?focus=N/1", nil, &g)
	if len(g.Vertices) != 2 || g.Vertices[0].Key != "node:N/1" || len(g.Edges) != 1 || g.Edges[0].Kind != kcp.EdgeClassified {
		t.Errorf("the graph around N/1: %+v", g)
	}
	var empty json.RawMessage
	f.expect(http.StatusOK, "GET", "/api/kcp/graph?domain=D-none", nil, &empty)
	if string(empty) != `{"Version":`+fmt.Sprint(organized)+`,"Vertices":[],"Edges":[],"Truncated":false}` {
		t.Errorf("an empty graph: %s", empty)
	}
	var scopes map[semantic.ObjectKind][]string
	f.expect(http.StatusOK, "GET", "/api/kcp/scopes", nil, &scopes)
	if len(scopes[semantic.KindNode]) != 3 || len(scopes[semantic.KindRecheck]) != 0 {
		t.Errorf("scopes: %v", scopes)
	}
	var contracts map[runtime.CorrectionType]kcp.Contract
	f.expect(http.StatusOK, "GET", "/api/kcp/contracts", nil, &contracts)
	if len(contracts) != 8 || len(contracts[runtime.CorrectsRule].Ops) != 2 {
		t.Errorf("contracts: %+v", contracts)
	}
	var runs, corrections []json.RawMessage
	f.expect(http.StatusOK, "GET", "/api/kcp/runs", nil, &runs)
	f.expect(http.StatusOK, "GET", "/api/kcp/corrections", nil, &corrections)
	if runs == nil || corrections == nil {
		t.Errorf("an empty list is [], not null: %v, %v", runs, corrections)
	}
	for _, path := range []string{
		"/api/kcp/object?kind=node",
		"/api/kcp/objects?kind=candidate",
		"/api/kcp/objects?kind=relation_type&domain=D-pay",
		"/api/kcp/objects?kind=node&version=-2",
		"/api/kcp/objects?kind=node&version=x",
		"/api/kcp/diff?limit=-1",
		"/api/kcp/diff?from=x",
		"/api/kcp/graph?focus=N/1&domain=D-pay",
		"/api/kcp/graph?depth=9",
		"/api/kcp/graph?limit=x",
	} {
		f.expect(http.StatusBadRequest, "GET", path, nil, nil)
	}
	for _, path := range []string{
		"/api/kcp/object?kind=node&id=N9",
		"/api/kcp/objects?kind=node&index=X9",
		"/api/kcp/object?kind=node&id=N/1&version=99",
		"/api/kcp/graph?focus=N9",
	} {
		f.expect(http.StatusNotFound, "GET", path, nil, nil)
	}
}

// TestAPersonCorrectsThroughTheControlPlane: a correction recorded is
// answered with its receipt, whether it took effect or conflicted; one that
// cannot be recorded is refused, saying why.
func TestAPersonCorrectsThroughTheControlPlane(t *testing.T) {
	f, organized := kcpFixture(t)
	correction := func(key string, base runtime.Version) map[string]any {
		return map[string]any{"Person": "auditor", "Key": key, "Type": "verification", "Target": map[string]any{"Kind": "node", "ID": "N/1"},
			"Base": base, "Reason": "the club is real", "Ops": []map[string]any{{"Verb": "verify node", "Op": map[string]any{"Node": "N/1", "Verification": "verified"}}}}
	}
	var receipt runtime.Receipt
	f.expect(http.StatusOK, "POST", "/api/kcp/corrections", correction("k1", organized), &receipt)
	if receipt.Request.Status != runtime.Committed || receipt.Request.Caller != (semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}) {
		t.Fatalf("the correction: %+v", receipt.Request)
	}
	refute := correction("k2", organized)
	refute["Ops"] = []map[string]any{{"Verb": "verify node", "Op": map[string]any{"Node": "N/1", "Verification": "refuted"}}}
	f.expect(http.StatusOK, "POST", "/api/kcp/corrections", refute, &receipt)
	if receipt.Request.Status != runtime.Rejected || !receipt.Request.Conflicted {
		t.Errorf("a correction against a version since changed: %+v", receipt.Request)
	}
	var records []runtime.CorrectionRecord
	f.expect(http.StatusOK, "GET", "/api/kcp/corrections", nil, &records)
	if len(records) != 2 || records[0].Status != runtime.CorrectionEffective || records[1].Status != runtime.CorrectionConflicting {
		t.Errorf("on record: %+v", records)
	}
	var replayed runtime.Receipt
	f.expect(http.StatusOK, "POST", "/api/kcp/corrections", refute, &replayed)
	if !replayed.Replayed || replayed.Request.ID != receipt.Request.ID {
		t.Errorf("the same correction sent again: %+v", replayed)
	}
	refute["Reason"] = "said otherwise"
	f.expect(http.StatusConflict, "POST", "/api/kcp/corrections", refute, nil) // the key is another correction's
	noOne := correction("k3", organized)
	noOne["Person"] = ""
	f.expect(http.StatusBadRequest, "POST", "/api/kcp/corrections", noOne, nil)
	unknown := correction("k4", organized)
	unknown["Approved"] = true
	f.expect(http.StatusBadRequest, "POST", "/api/kcp/corrections", unknown, nil)
}

// TestTheServiceRunsOnWithoutItsKnowledgeDatabase: a knowledge database that
// cannot be opened leaves the control plane unavailable, saying why, and the
// rest of the service running.
func TestTheServiceRunsOnWithoutItsKnowledgeDatabase(t *testing.T) {
	data := t.TempDir()
	if err := os.Mkdir(filepath.Join(data, "knowledge.db"), 0o755); err != nil { // no database can be there
		t.Fatal(err)
	}
	s, err := newServer(data, "", testKinds)
	if err != nil {
		t.Fatalf("the service did not start without its knowledge database: %v", err)
	}
	shutDown(t, s)
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	f := &fixture{t: t, url: srv.URL, data: data, timeout: testTimeout}
	f.expect(http.StatusOK, "GET", "/api/assemblies", nil, nil)
	f.expect(http.StatusServiceUnavailable, "GET", "/api/kcp/overview", nil, nil)
	f.expect(http.StatusServiceUnavailable, "POST", "/api/kcp/corrections", map[string]any{}, nil)
	f.expect(http.StatusOK, "GET", "/api/kcp/scopes", nil, nil)
}

// TestACorrectionComesFromThePanelOnly: a correction is taken only as JSON
// and only from an origin the service trusts, loopback or one it was told,
// so that another site cannot make a browser submit one in a person's name,
// even by pointing a name of its own at this service (DNS rebinding).
func TestACorrectionComesFromThePanelOnly(t *testing.T) {
	f, organized := kcpFixture(t, func(s *server) { s.origins = []string{"https://panel.example"} })
	send := func(key, contentType, origin, host string) int {
		t.Helper()
		body := fmt.Sprintf(`{"Person":"auditor","Key":%q,"Type":"verification","Target":{"Kind":"node","ID":"N/1"},"Base":%d,"Reason":"r",`+
			`"Ops":[{"Verb":"verify node","Op":{"Node":"N/1","Verification":"verified"}}]}`, key, organized)
		req, err := http.NewRequest("POST", f.url+"/api/kcp/corrections", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			req.Host = host
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, refused := range []struct {
		contentType, origin, host string
		want                      int
	}{
		{"text/plain", "", "", http.StatusUnsupportedMediaType},
		{"application/json", "http://elsewhere.example", "", http.StatusForbidden},
		// A name of the attacker's pointed at this service: Origin and Host agree.
		{"application/json", "http://rebound.example:8787", "rebound.example:8787", http.StatusForbidden},
		{"application/json", "null", "", http.StatusForbidden},
	} {
		if got := send("refused", refused.contentType, refused.origin, refused.host); got != refused.want {
			t.Errorf("%+v: %d", refused, got)
		}
	}
	var records []runtime.CorrectionRecord
	f.expect(http.StatusOK, "GET", "/api/kcp/corrections", nil, &records)
	if len(records) != 0 {
		t.Fatalf("refused corrections were taken: %+v", records)
	}
	for i, origin := range []string{"", f.url, "http://localhost:5173", "http://[::1]:5173", "https://panel.example"} {
		if got := send(fmt.Sprintf("k%d", i), "application/json; charset=utf-8", origin, ""); got != http.StatusOK {
			t.Errorf("from %q, trusted: %d", origin, got)
		}
	}
}
