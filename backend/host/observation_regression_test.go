package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"entry/taskboard"
	"oversight/agenttrace"
	"runner"
	"taskagents"
)

// handoverFixture gives the tests legitimate, distinct Evaluation IDs and
// task packages through the serial Board without changing Board semantics.
// The fixture finishes the board's tasks; tests exercise the Answerer layer
// separately so their writes can overlap.
type handoverFixture chan taskboard.Handover

func (h handoverFixture) Evaluate(ctx context.Context, task taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
	p.Running()
	p.Answered("fixture")
	select {
	case h <- task:
		return taskboard.Outcome{Answer: "fixture"}, nil
	case <-ctx.Done():
		return taskboard.Outcome{}, ctx.Err()
	}
}

func registeredEvaluations(t *testing.T, s *server, names ...string) []taskboard.Handover {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var subs []taskboard.Submission
	for _, name := range names {
		sub, err := s.board.Submit(ctx, namedPack(t, name, false), "", "trace fixture")
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, sub)
	}
	captured := make(handoverFixture, len(names))
	done := make(chan error, 1)
	go func() { done <- s.board.Run(ctx, captured) }()
	var handovers []taskboard.Handover
	for _, sub := range subs {
		task := awaitTask(t, s.board, sub.ID, taskboard.Unscored)
		select {
		case h := <-captured:
			if task.Evaluation != h.ID || sub.ID != h.Submission {
				t.Fatal("fixture registration differs from handover")
			}
			handovers = append(handovers, h)
		case <-time.After(testTimeout):
			t.Fatal("no handover")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("board did not stop")
	}
	return handovers
}

// TestConcurrentAnswerRecordsAreIsolated exercises real Answer calls with
// overlapping writes, through the real HTTP observation endpoints. One
// answer and one observer may finish while the other remains live.
func TestConcurrentAnswerRecordsAreIsolated(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	assembled, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := registeredEvaluations(t, s, "trace-one", "trace-two")
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gates := map[string]chan struct{}{h[0].ID: make(chan struct{}), h[1].ID: make(chan struct{})}
	answerer := assembled.Answerer.(*evaluator)
	answerer.run = func(te *taskagents.Evaluation, ctx context.Context, _ taskagents.Task) (taskagents.Result, error) {
		te.Space.Emit(runner.Event{Collaboration: te.ID, Agent: "lead", Round: "r1", Kind: "text", Data: []byte("first:" + te.ID)})
		select {
		case <-gates[te.ID]:
		case <-ctx.Done():
			return taskagents.Result{}, ctx.Err()
		}
		te.Space.Emit(runner.Event{Collaboration: te.ID, Agent: "lead", Round: "r1", Kind: "text", Data: []byte("last:" + te.ID)})
		return taskagents.Result{Answer: "ok"}, nil
	}
	results := []chan error{make(chan error, 1), make(chan error, 1)}
	for i, task := range h {
		go func() {
			_, _, err := answerer.Answer(ctx, task)
			results[i] <- err
		}()
	}
	for _, task := range h {
		deadline := time.Now().Add(testTimeout)
		for {
			v := view(t, srv.URL, task.ID)
			if v.Record.State == recordLive && v.Record.Events >= 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no live record for %s: %+v", task.ID, v.Record)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	a := stream(t, ctx, srv.URL, h[0].ID, "")
	b := stream(t, ctx, srv.URL, h[1].ID, "")
	beforeA, beforeB := take(t, a, 2), take(t, b, 2)
	inPlace(t, beforeA, 1, h[0].ID)
	inPlace(t, beforeB, 1, h[1].ID)
	close(gates[h[0].ID])
	restA, endA := ending(t, a)
	if endA.State != recordComplete || endA.Events != 4 {
		t.Fatalf("first end: %+v", endA)
	}
	inPlace(t, restA, 3, h[0].ID)
	if v := view(t, srv.URL, h[1].ID); v.Record.State != recordLive || v.Record.Events != 2 {
		t.Fatalf("first ending affected the other live record: %+v", v)
	}
	close(gates[h[1].ID])
	restB, endB := ending(t, b)
	inPlace(t, restB, 3, h[1].ID)
	if endB.State != recordComplete || endB.Events != 4 {
		t.Fatalf("second end: %+v", endB)
	}
	before := [][]agenttrace.Event{beforeA, beforeB}
	rest := [][]agenttrace.Event{restA, restB}
	for i, task := range h {
		select {
		case err := <-results[i]:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(testTimeout):
			t.Fatal("answer did not finish")
		}
		replay, end := ending(t, stream(t, ctx, srv.URL, task.ID, ""))
		expected := append(before[i], rest[i]...)
		if end.State != recordComplete || !sameEvents(replay, expected) {
			t.Fatalf("replay differs for %s", task.ID)
		}
		if replay[1].Data != "first:"+task.ID || replay[2].Data != "last:"+task.ID {
			t.Fatalf("other Evaluation content in %s", task.ID)
		}
	}
}

// readReplay enforces a deadline on the whole HTTP read, not on individual
// events, and checks every SSE ID, payload and terminal frame.
func readReplay(url string, expected []agenttrace.Event, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status: %s", resp.Status)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(nil, 8<<20)
	var frameID, kind string
	n, ended := 0, false
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			frameID = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			kind = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			if ended {
				return fmt.Errorf("data after end")
			}
			data := strings.TrimPrefix(line, "data: ")
			if kind == "end" {
				var end recordView
				if err := json.Unmarshal([]byte(data), &end); err != nil {
					return err
				}
				if end.State != recordComplete || end.Events != len(expected) || n != len(expected) {
					return fmt.Errorf("end after %d events: %+v", n, end)
				}
				ended = true
			} else {
				var event agenttrace.Event
				if err := json.Unmarshal([]byte(data), &event); err != nil {
					return err
				}
				if n >= len(expected) || frameID != strconv.Itoa(n+1) || !sameEvents([]agenttrace.Event{event}, expected[n:n+1]) {
					return fmt.Errorf("sequence/content differs at %d", n+1)
				}
				n++
			}
		case line == "":
			frameID, kind = "", ""
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("after %d events: %w", n, err)
	}
	if !ended {
		return fmt.Errorf("no end after %d events", n)
	}
	return nil
}

func stackOnFailure(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	stack := make([]byte, 4<<20)
	n := runtime.Stack(stack, true)
	t.Fatalf("%v\n%s", err, stack[:n])
}

// TestRecordReplayStability reads a large real file repeatedly, while a
// deliberately unread live subscription is open. A disconnected or slow
// observer must not stop writing, other observers, or replay.
func TestRecordReplayStability(t *testing.T) {
	_, s, _ := evaluationFixture(t)
	h := registeredEvaluations(t, s, "trace-large")[0]
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := filepath.Join(s.evaluationsDir(), h.Submission, h.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	log, err := s.beginRecord(h.ID, filepath.Join(dir, eventsFile))
	if err != nil {
		t.Fatal(err)
	}
	log.add(event{Evaluation: h.ID, Kind: agenttrace.AnswerStarted})
	url := srv.URL + "/api/evaluations/" + h.ID + "/events"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close() // intentionally do not read
	writing := make(chan error, 1)
	go func() {
		for i := 0; i < 520; i++ {
			log.add(event{Evaluation: h.ID, Space: spaceWorkers, Collaboration: "large", Round: "r1", Agent: "worker", Kind: "text",
				Data: fmt.Sprintf("%d:%s", i, strings.Repeat("中文工具结果", 180))})
		}
		log.add(event{Evaluation: h.ID, Kind: agenttrace.AnswerEnded})
		err := log.close()
		s.endRecord(h.ID)
		writing <- err
	}()
	select {
	case err := <-writing:
		stackOnFailure(t, err)
	case <-time.After(testTimeout):
		stackOnFailure(t, fmt.Errorf("an unread subscriber stopped the writer"))
	}
	expected, _, _ := log.since(0)
	if info, err := os.Stat(filepath.Join(dir, eventsFile)); err != nil || info.Size() < 1<<20 {
		t.Fatalf("not a large replay fixture: %v %v", info, err)
	}
	stackOnFailure(t, readReplay(url, expected, testTimeout))
	cancel()
	response.Body.Close()
	for i := 0; i < 100; i++ {
		if err := readReplay(url, expected, testTimeout); err != nil {
			stackOnFailure(t, fmt.Errorf("replay %d: %w", i+1, err))
		}
	}
}

// TestInterruptedRecordAtServiceEntry models a real persisted running task
// left by a process that stopped before closing its trace, then starts the
// actual service entry point. No production data or fake terminal status.
func TestInterruptedRecordAtServiceEntry(t *testing.T) {
	data := t.TempDir()
	board, err := taskboard.Open(filepath.Join(data, "taskboard"), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := board.Submit(context.Background(), namedPack(t, "interrupted", false), "", "trace fixture")
	if err != nil {
		t.Fatal(err)
	}
	id := sub.ID + "-1"
	sub.Tasks[0].State = taskboard.Running
	sub.Tasks[0].Evaluation = id
	state, err := json.Marshal(sub)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "taskboard", sub.ID, "submission.json"), state, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, "evaluations", sub.ID, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(agenttrace.Event{Seq: 1, Evaluation: id, Kind: agenttrace.AnswerStarted})
	if err := os.WriteFile(filepath.Join(dir, eventsFile), append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, addr, data, "", nil, assistantConfig{}, evaluationConfig{}) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(testTimeout):
			t.Error("service did not stop")
		}
	}()
	base := "http://" + addr
	deadline := time.Now().Add(testTimeout)
	for {
		response, err := (&http.Client{Timeout: time.Second}).Get(base + "/api/kinds")
		if err == nil {
			response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("service entry did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	v := view(t, base, id)
	if v.State != taskboard.Failed || v.Record.State != recordIncomplete || v.Record.Events != 1 || !strings.Contains(v.Reason, "stopped") {
		t.Fatalf("interrupted task: %+v", v)
	}
	events, end := ending(t, stream(t, ctx, base, id, ""))
	if len(events) != 1 || end.State != recordIncomplete || end.Events != 1 {
		t.Fatalf("interrupted replay: %+v %+v", events, end)
	}
}
