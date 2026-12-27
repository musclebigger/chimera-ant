package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"runner"
	"taskagents"
)

// This separate browser regression uses a scripted Answerer and gated
// verifier, not a real model. It deterministically exercises the scoring
// interval after the record has ended, through the actual UI and host.
func TestE2EObservationBrowserDelayedScoring(t *testing.T) {
	if os.Getenv("FUWALLS_BROWSER") == "" {
		t.Skip("FUWALLS_BROWSER enables the Edge browser regression; build frontend first")
	}
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	scores := make(gatedScoring)
	e.Verifier = scores
	e.Answerer.(*evaluator).run = func(te *taskagents.Evaluation, _ context.Context, _ taskagents.Task) (taskagents.Result, error) {
		te.Space.Emit(runner.Event{Collaboration: te.ID + "-review", Round: "r1", Agent: "lead", Kind: "text", Data: []byte("scripted answer")})
		te.Facts(taskagents.Fact{Kind: taskagents.FactReturned, Round: 1, Task: "t1", Worker: "w", Collaboration: te.ID + "-review", Detail: "scripted correction"})
		te.Facts(taskagents.Fact{Kind: taskagents.FactAccepted, Round: 1, Task: "t1", Worker: "w", Collaboration: te.ID + "-review", Detail: "scripted accepted"})
		return taskagents.Result{Answer: "test"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		if err := s.handedOver(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	dir, err := filepath.Abs(filepath.Join(".runs", t.Name(), time.Now().Format("20060102-150405")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(dir, "success.zip"), filepath.Join(dir, "failure.zip")}
	for i, name := range []string{"gate-success", "gate-failure"} {
		if err := os.WriteFile(paths[i], zipped(t, namedPack(t, name, true), name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "frontend", "scripts", "evaluation-e2e.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", script, srv.URL, paths[0], dir, paths[1])
	log, err := os.Create(filepath.Join(dir, "browser.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var browserErr error
	go func() { browserErr = cmd.Wait(); close(done) }()
	defer func() { cancel(); <-done }()
	for i, name := range []string{"gated-success", "gated-failure"} {
		deadline := time.After(60 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				break
			}
			select {
			case <-done:
				details, _ := os.ReadFile(log.Name())
				t.Fatalf("browser stopped: %v (see %s)\n%s", browserErr, log.Name(), details)
			case <-deadline:
				t.Fatalf("browser did not observe %s (see %s)", name, log.Name())
			case <-time.After(50 * time.Millisecond):
			}
		}
		var outcome error
		if i == 1 {
			outcome = errors.New("scripted verifier failed")
		}
		select {
		case scores <- outcome:
		case <-time.After(testTimeout):
			t.Fatal("the verifier did not wait for its browser observer")
		}
	}
	select {
	case <-done:
		if browserErr != nil {
			t.Fatalf("browser: %v (see %s)", browserErr, log.Name())
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
