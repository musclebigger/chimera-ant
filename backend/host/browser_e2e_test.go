package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"entry/taskboard"
)

// Browser tests use the same actual published assemblies and Harbor task.
// The browser uploads the zip via the UI, then writes only its submission
// ID; Go continues to verify the host-side record and scorer independently.
func browserSubmit(t *testing.T, svc *service, data string, zip []byte) (taskboard.Submission, func()) {
	t.Helper()
	zipPath := filepath.Join(data, "browser-task.zip")
	if err := os.WriteFile(zipPath, zip, 0o600); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(data, "browser.log"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "frontend", "scripts", "evaluation-e2e.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 145*time.Minute)
	cmd := exec.CommandContext(ctx, "node", script, svc.url, zipPath, data)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		cancel()
		log.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	var browserErr error
	go func() { browserErr = cmd.Wait(); log.Close(); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.After(10 * time.Minute)
	var submitted struct {
		ID string `json:"id"`
	}
	for submitted.ID == "" {
		if raw, err := os.ReadFile(filepath.Join(data, "browser-submission.json")); err == nil {
			_ = json.Unmarshal(raw, &submitted)
		}
		if submitted.ID != "" {
			break
		}
		select {
		case <-done:
			t.Fatalf("browser ended before submitting: %v (see %s)", browserErr, log.Name())
		case <-deadline:
			t.Fatalf("browser did not submit (see %s)", log.Name())
		case <-time.After(100 * time.Millisecond):
		}
	}
	var sub taskboard.Submission
	svc.call("GET", "/api/taskboard/submissions/"+submitted.ID, nil, &sub)
	return sub, func() {
		select {
		case <-done:
			if browserErr != nil {
				t.Fatalf("browser functional test: %v (see %s)", browserErr, log.Name())
			}
			if _, err := os.Stat(filepath.Join(data, "browser-result.json")); err != nil {
				t.Fatal(fmt.Errorf("browser evidence: %w", err))
			}
		case <-time.After(3 * time.Minute):
			t.Fatalf("browser did not finish replay (see %s)", log.Name())
		}
	}
}
