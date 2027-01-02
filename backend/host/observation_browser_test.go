package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"entry/taskboard"
	"runner"
	"taskagents"
)

// The browser regressions here use a scripted Answerer and a gated verifier,
// not a real model, through the actual UI and host.

// scriptedBoard serves a host whose Task Board hands its tasks to an
// Evaluation answering by run, scored as the gate returned lets. The context
// is the Evaluations', done when the test is.
func scriptedBoard(t *testing.T, run func(*taskagents.Evaluation, context.Context, taskagents.Task) (taskagents.Result, error)) (context.Context, *server, *httptest.Server, gatedScoring) {
	t.Helper()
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
	e.Answerer.(*evaluator).run = run
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	srv := httptest.NewServer(s.routes())
	t.Cleanup(srv.Close)
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := s.handedOver(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return ctx, s, srv, scores
}

// browserRun is the browser script at work, its log and what it saw in dir.
type browserRun struct {
	dir, log string
	done     chan struct{}
	err      error // once done
}

// runDir makes the directory the test keeps this run in.
func runDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join(".runs", t.Name(), time.Now().Format("20060102-150405")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// startBrowser runs the browser script of observation against the host at
// url: subject and mode are the script's, its run kept in dir.
func startBrowser(t *testing.T, ctx context.Context, url, subject, dir, mode string) *browserRun {
	t.Helper()
	return startScript(t, ctx, dir, "evaluation-e2e.mjs", url, subject, dir, mode)
}

// startScript runs the frontend's browser script name with args, its log kept
// in dir.
func startScript(t *testing.T, ctx context.Context, dir, name string, args ...string) *browserRun {
	t.Helper()
	script, err := filepath.Abs(filepath.Join("..", "..", "frontend", "scripts", name))
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "browser.log"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, "node", append([]string{script}, args...)...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		cancel()
		log.Close()
		t.Fatal(err)
	}
	b := &browserRun{dir: dir, log: log.Name(), done: make(chan struct{})}
	go func() { b.err = cmd.Wait(); log.Close(); close(b.done) }()
	t.Cleanup(func() { cancel(); <-b.done })
	return b
}

// saw waits for the browser to write the file name: that it saw what name says.
func (b *browserRun) saw(t *testing.T, name string) {
	t.Helper()
	deadline := time.After(time.Minute)
	for {
		if _, err := os.Stat(filepath.Join(b.dir, name)); err == nil {
			return
		}
		select {
		case <-b.done:
			details, _ := os.ReadFile(b.log)
			t.Fatalf("browser stopped: %v (see %s)\n%s", b.err, b.log, details)
		case <-deadline:
			t.Fatalf("browser did not observe %s (see %s)", name, b.log)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// passed waits for the browser to end, having found all as it should be.
func (b *browserRun) passed(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-b.done:
		details, _ := os.ReadFile(b.log)
		if b.err != nil {
			t.Fatalf("browser: %v (see %s)\n%s", b.err, b.log, details)
		}
		t.Logf("%s", details)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// score lets the verifier waiting at the gate end with outcome.
func (g gatedScoring) score(t *testing.T, outcome error) {
	t.Helper()
	select {
	case g <- outcome:
	case <-time.After(testTimeout):
		t.Fatal("the verifier did not wait to be let")
	}
}

// TestE2EObservationBrowserDelayedScoring exercises the scoring interval
// after the record has ended, and both its outcomes.
func TestE2EObservationBrowserDelayedScoring(t *testing.T) {
	ctx, _, srv, scores := scriptedBoard(t, func(te *taskagents.Evaluation, _ context.Context, _ taskagents.Task) (taskagents.Result, error) {
		te.Space.Emit(runner.Event{Collaboration: te.ID + "-review", Round: "r1", Agent: "lead", Kind: "text", Data: []byte("scripted answer")})
		te.Facts(taskagents.Fact{Kind: taskagents.FactReturned, Round: 1, Task: "t1", Worker: "w", Collaboration: te.ID + "-review", Detail: "scripted correction"})
		te.Facts(taskagents.Fact{Kind: taskagents.FactAccepted, Round: 1, Task: "t1", Worker: "w", Collaboration: te.ID + "-review", Detail: "scripted accepted"})
		return taskagents.Result{Answer: "test"}, nil
	})
	dir := runDir(t)
	paths := []string{filepath.Join(dir, "success.zip"), filepath.Join(dir, "failure.zip")}
	for i, name := range []string{"gate-success", "gate-failure"} {
		if err := os.WriteFile(paths[i], zipped(t, namedPack(t, name, true), name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	browser := startBrowser(t, ctx, srv.URL, paths[0], dir, paths[1])
	browser.saw(t, "gated-success")
	scores.score(t, nil)
	browser.saw(t, "gated-failure")
	scores.score(t, errors.New("scripted verifier failed"))
	browser.passed(t, ctx)
}

// TestE2EObservationBrowserOutage cuts the page off for over 30 s, longer
// than a damaged record is retried, while the answering goes on, ends and is
// scored: back online, the page resumes by itself, and has all of it.
func TestE2EObservationBrowserOutage(t *testing.T) {
	cutOff := make(chan struct{})
	ctx, s, srv, scores := scriptedBoard(t, func(te *taskagents.Evaluation, ctx context.Context, _ taskagents.Task) (taskagents.Result, error) {
		say := func(text string) {
			te.Space.Emit(runner.Event{Collaboration: te.ID + "-answer", Round: "r1", Agent: "lead", Kind: "text", Data: []byte(text)})
		}
		say("before the outage")
		select {
		case <-cutOff:
		case <-ctx.Done():
			return taskagents.Result{}, ctx.Err()
		}
		for range 20 {
			say("during the outage")
		}
		return taskagents.Result{Answer: "test"}, nil
	})
	sub, err := s.board.Submit(ctx, namedPack(t, "outage", true), "", "browser-outage")
	if err != nil {
		t.Fatal(err)
	}
	id := awaitTask(t, s.board, sub.ID, taskboard.Running).Evaluation
	browser := startBrowser(t, ctx, srv.URL, id, runDir(t), "--outage")
	browser.saw(t, "offline")
	close(cutOff)
	scores.score(t, nil)
	browser.passed(t, ctx)
}

// TestE2EObservationBrowserSemanticLayer goes from the page an Evaluation is
// watched on to the semantic layer of its submission and back, before there is
// a layer, once it is organized, and for an Evaluation not registered.
func TestE2EObservationBrowserSemanticLayer(t *testing.T) {
	awaited := make(chan struct{})
	ctx, s, srv, scores := scriptedBoard(t, func(te *taskagents.Evaluation, ctx context.Context, _ taskagents.Task) (taskagents.Result, error) {
		te.Space.Emit(runner.Event{Collaboration: te.ID + "-answer", Round: "r1", Agent: "lead", Kind: "text", Data: []byte("before the layer")})
		select {
		case <-awaited:
		case <-ctx.Done():
			return taskagents.Result{}, ctx.Err()
		}
		v, err := organize(ctx, te.Knowledge, "first", "")
		return taskagents.Result{Answer: "test", Version: v}, err
	})
	sub, err := s.board.Submit(ctx, namedPack(t, "layer", true), "", "browser-layer")
	if err != nil {
		t.Fatal(err)
	}
	id := awaitTask(t, s.board, sub.ID, taskboard.Running).Evaluation
	browser := startBrowser(t, ctx, srv.URL, id, runDir(t), "--layer")
	browser.saw(t, "waiting")
	close(awaited)
	scores.score(t, nil)
	browser.passed(t, ctx)
}

// TestE2EObservationBrowserHostRestart breaks the connections behind the
// page's proxy, where the page is given no error: first only those open, then
// with the host gone until the page cannot read the overview, while the
// answering ends and is scored. The page has all of it, by itself.
func TestE2EObservationBrowserHostRestart(t *testing.T) {
	broken, gone := make(chan struct{}), make(chan struct{})
	ctx, s, srv, scores := scriptedBoard(t, func(te *taskagents.Evaluation, ctx context.Context, _ taskagents.Task) (taskagents.Result, error) {
		say := func(text string) {
			te.Space.Emit(runner.Event{Collaboration: te.ID + "-answer", Round: "r1", Agent: "lead", Kind: "text", Data: []byte(text)})
		}
		say("before")
		for _, gate := range []chan struct{}{broken, gone} {
			select {
			case <-gate:
				say("while the page was cut off")
			case <-ctx.Done():
				return taskagents.Result{}, ctx.Err()
			}
		}
		return taskagents.Result{Answer: "test"}, nil
	})
	sub, err := s.board.Submit(ctx, namedPack(t, "restart", true), "", "browser-restart")
	if err != nil {
		t.Fatal(err)
	}
	id := awaitTask(t, s.board, sub.ID, taskboard.Running).Evaluation
	browser := startBrowser(t, ctx, srv.URL, id, runDir(t), "--upstream")
	browser.saw(t, "watching")
	srv.CloseClientConnections()
	close(broken)
	browser.saw(t, "caught-up")
	addr := srv.Listener.Addr().String()
	srv.CloseClientConnections()
	srv.Close()
	close(gone)
	scores.score(t, nil)
	awaitTask(t, s.board, sub.ID, taskboard.Scored)
	browser.saw(t, "down")
	serveAt(t, addr, s.routes())
	browser.passed(t, ctx)
}

// serveAt serves handler at addr, where a host was before.
func serveAt(t *testing.T, addr string, handler http.Handler) {
	t.Helper()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	srv.Start()
	t.Cleanup(srv.Close)
}
