package main

import (
	"context"
	"errors"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"harness"
)

// brokenAgent is an agent whose every round fails.
type brokenAgent struct{}

func (brokenAgent) Run(context.Context, harness.Request) (harness.Response, error) {
	return harness.Response{}, errors.New("the agent broke")
}

// TestE2ETestRunResultsBrowser reads, in the actual page, the results of test
// runs that succeeded, failed, timed out and were cancelled: as they end,
// once the page is opened again, and after the host restarted, one of them
// still going. They are then deleted to the last. The changes Knowledge
// Control Plane compares are shown as ever. The agents are scripted; no model
// is called.
func TestE2ETestRunResultsBrowser(t *testing.T) {
	if os.Getenv("FUWALLS_BROWSER") == "" {
		t.Skip("FUWALLS_BROWSER enables the Edge browser regression; build frontend first")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	kinds := maps.Clone(testKinds)
	kinds["broken"] = kind{build: func(credential, string, map[string]string) harness.Harness { return brokenAgent{} }}
	f := startFixture(t, kinds, map[string]credential{"local": {BaseURL: "http://127.0.0.1:9", APIKey: "secret-key"}})
	knowledge := filepath.Join(t.TempDir(), "knowledge.db")
	knowledgeAt(t, knowledge)

	sp := spec{Collaboration: collaborationSpec{Type: "custom", Entry: "writer"}, Harnesses: map[string]harnessSpec{}}
	for name, kind := range map[string]string{"writer": "editor", "faulty": "broken", "sleeper": "sleeper"} {
		sp.Harnesses[name] = f.spec(kind).Harnesses["worker"]
	}
	a := f.createAssembly(sp)

	// The host the page is on, over the fixture's data: stopped and started again on the way.
	s, err := newServer(f.data, knowledge, kinds)
	if err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		if err := s.shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	t.Cleanup(stop)
	srv := httptest.NewServer(s.routes())
	t.Cleanup(srv.Close)

	dir := runDir(t)
	browser := startScript(t, ctx, dir, "test-run-e2e.mjs", srv.URL, a.ID, f.workspace, dir)
	browser.saw(t, "restart")
	addr := srv.Listener.Addr().String()
	srv.CloseClientConnections()
	srv.Close()
	stop()
	again, err := newServer(f.data, knowledge, kinds)
	if err != nil {
		t.Fatal(err)
	}
	shutDown(t, again)
	serveAt(t, addr, again.routes())
	if err := os.WriteFile(filepath.Join(dir, "restarted"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	browser.passed(t, ctx)

	if left := again.runs.list(a.ID); len(left) > 0 {
		t.Errorf("deleted in the page, the host still has %+v", left)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "note.txt")); !os.IsNotExist(err) {
		t.Errorf("the workspace itself was written to: %v", err)
	}
}
