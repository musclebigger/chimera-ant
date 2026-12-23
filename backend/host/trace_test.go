package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"oversight/trace"
)

// shutDown shuts s down as the test ends.
func shutDown(t *testing.T, s *server) {
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		if err := s.shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
}

// TestPeoplesBehaviorIsTraced: an event sent from a control plane is
// accepted at once and kept once, however often it is sent; one breaking the
// contract is refused; what was kept is found by the formal record it made,
// and is there when the service starts again.
func TestPeoplesBehaviorIsTraced(t *testing.T) {
	f := newFixture(t)
	fixed := map[string]any{"id": "ev-1", "actor": "person-1", "run": "run-1", "plane": "kcp", "kind": "corrected",
		"target":  map[string]any{"kind": "node", "id": "N2", "version": 7},
		"context": []map[string]any{{"kind": "diff", "id": "CR-5"}, {"kind": "evidence", "id": "E2"}},
		"reason":  map[string]any{"stated": true, "text": "two firms of one name"},
		"result":  map[string]any{"kind": "correction", "id": "CR-9"}, "at": "2026-12-22T01:00:00Z"}
	f.expect(http.StatusAccepted, "POST", "/api/trace/events", fixed, nil)
	f.expect(http.StatusAccepted, "POST", "/api/trace/events", fixed, nil)
	looked := map[string]any{"id": "ev-2", "actor": "person-1", "plane": "agent-trace", "kind": "observed",
		"target": map[string]any{"kind": "trace", "id": "T-1"}, "reason": map[string]any{"stated": false}, "at": "2026-12-22T00:59:00Z"}
	f.expect(http.StatusAccepted, "POST", "/api/trace/events", looked, nil)
	guessed := map[string]any{"id": "ev-3", "actor": "person-1", "plane": "kcp", "kind": "observed",
		"target": map[string]any{"kind": "node", "id": "N2"}, "reason": map[string]any{"stated": false, "text": "agrees"}, "at": "2026-12-22T01:01:00Z"}
	f.expect(http.StatusBadRequest, "POST", "/api/trace/events", guessed, nil)
	f.expect(http.StatusBadRequest, "POST", "/api/trace/events", map[string]any{"id": "ev-4", "mood": "happy"}, nil)

	var h trace.Health
	for deadline := time.Now().Add(testTimeout); ; time.Sleep(10 * time.Millisecond) {
		f.expect(http.StatusOK, "GET", "/api/trace/health", nil, &h)
		if h.Kept+h.Duplicates == 3 || time.Now().After(deadline) {
			break
		}
	}
	if h.Kept != 2 || h.Duplicates != 1 || h.Dropped+h.Failed != 0 {
		t.Fatalf("health %+v", h)
	}
	var made []trace.Event
	f.expect(http.StatusOK, "GET", "/api/trace/events?result=CR-9", nil, &made)
	if len(made) != 1 || made[0].Target.Version != 7 || len(made[0].Context) != 2 || made[0].Reason.Text != "two firms of one name" {
		t.Fatalf("what made CR-9: %+v", made)
	}

	restarted, err := newServer(f.data, "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	shutDown(t, restarted)
	all, err := restarted.traceStore.Events(context.Background(), trace.Filter{})
	if err != nil || len(all) != 2 || all[0].ID != "ev-2" || all[1].ID != "ev-1" {
		t.Fatalf("after a restart: %+v, %v", all, err)
	}
}

// TestTheServiceRunsOnWithoutItsTrace: a trace whose store cannot be opened
// keeps nothing, and says why, while the service runs on: events sent are
// accepted, and counted lost; reading them is unavailable.
func TestTheServiceRunsOnWithoutItsTrace(t *testing.T) {
	data := t.TempDir()
	if err := os.Mkdir(filepath.Join(data, "trace.db"), 0o755); err != nil { // no database can be there
		t.Fatal(err)
	}
	s, err := newServer(data, "", testKinds)
	if err != nil {
		t.Fatalf("the service did not start without its trace: %v", err)
	}
	shutDown(t, s)
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	f := &fixture{t: t, url: srv.URL, data: data, timeout: testTimeout}
	f.expect(http.StatusOK, "GET", "/api/assemblies", nil, nil)
	looked := map[string]any{"id": "ev-1", "actor": "person-1", "plane": "kcp", "kind": "observed",
		"target": map[string]any{"kind": "node", "id": "N1"}, "reason": map[string]any{"stated": false}, "at": "2026-12-22T01:00:00Z"}
	f.expect(http.StatusAccepted, "POST", "/api/trace/events", looked, nil)
	var h struct {
		trace.Health
		Unavailable string `json:"unavailable"`
	}
	for deadline := time.Now().Add(testTimeout); ; time.Sleep(10 * time.Millisecond) {
		f.expect(http.StatusOK, "GET", "/api/trace/health", nil, &h)
		if h.Failed == 1 || time.Now().After(deadline) {
			break
		}
	}
	if h.Unavailable == "" || h.Failed != 1 || len(h.Losses) != 1 {
		t.Errorf("health %+v", h)
	}
	f.expect(http.StatusServiceUnavailable, "GET", "/api/trace/events", nil, nil)
}
