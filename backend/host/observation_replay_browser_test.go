package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Replay a real completed run through a fresh host containing only its
// board record and event log. No credentials, task package, verifier, model
// call or live state is copied or started.
func TestE2EObservationBrowserHistoricalReplay(t *testing.T) {
	source := os.Getenv("FUWALLS_REPLAY_RUN")
	if source == "" {
		t.Skip("FUWALLS_REPLAY_RUN names a completed real browser test run")
	}
	source, err := filepath.Abs(source)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(source, "browser-result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Submission string `json:"submission"`
		Evaluation string `json:"evaluation"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{result.Submission, result.Evaluation} {
		if name == "" || filepath.Base(name) != name || name == "." || name == ".." {
			t.Fatal("invalid replay identity")
		}
	}
	data := t.TempDir()
	for _, rel := range []string{
		filepath.Join("taskboard", result.Submission, "submission.json"),
		filepath.Join("evaluations", result.Submission, result.Evaluation, eventsFile),
	} {
		content, err := os.ReadFile(filepath.Join(source, rel))
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(data, rel)
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := newServer(data, "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	defer s.shutdown(context.Background())
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	script, err := filepath.Abs(filepath.Join("..", "..", "frontend", "scripts", "evaluation-e2e.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", script, srv.URL, result.Evaluation, source, "--replay")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("historical browser replay: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
