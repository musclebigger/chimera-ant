package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"entry/taskboard"
	"evaluation"
	krunner "knowledge/runner"
	"oversight/agenttrace"
	"runner"
	"semanticagents"
	"taskagents"
	"workers"
)

// gatedScoring scores an answer once it is let, failing if let with an error.
type gatedScoring chan error

func (g gatedScoring) Verify(ctx context.Context, _, _, _ string) (float64, error) {
	select {
	case err := <-g:
		return 0.5, err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// sse is one server-sent event.
type sse struct{ id, name, data string }

// stream opens the events of the Evaluation id at url, after the cursor if
// set, sent as a browser resumes a stream; its events come on the channel,
// closed as the stream ends. Cancelling the context drops the stream.
func stream(t *testing.T, ctx context.Context, url, id, cursor string) <-chan sse {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/evaluations/"+id+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cursor != "" {
		req.Header.Set("Last-Event-ID", cursor)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("events of %s: %s", id, resp.Status)
	}
	out := make(chan sse, 256)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		var ev sse
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				out <- ev
				ev = sse{}
			case strings.HasPrefix(line, "id: "):
				ev.id = line[4:]
			case strings.HasPrefix(line, "event: "):
				ev.name = line[7:]
			case strings.HasPrefix(line, "data: "):
				ev.data = line[6:]
			}
		}
	}()
	return out
}

// take takes n events off ch, each in its place as its ID says.
func take(t *testing.T, ch <-chan sse, n int) []agenttrace.Event {
	t.Helper()
	var out []agenttrace.Event
	for len(out) < n {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("the stream ended after %d of %d events", len(out), n)
			}
			if ev.name != "" {
				t.Fatalf("event %q (%s) after %d of %d events", ev.name, ev.data, len(out), n)
			}
			var e agenttrace.Event
			if err := json.Unmarshal([]byte(ev.data), &e); err != nil {
				t.Fatal(err)
			}
			if ev.id != strconv.Itoa(e.Seq) {
				t.Fatalf("event %d sent with ID %q", e.Seq, ev.id)
			}
			out = append(out, e)
		case <-time.After(testTimeout):
			t.Fatalf("took %d of %d events", len(out), n)
		}
	}
	return out
}

// ending takes the rest of ch, which ends with an end event, and returns
// those before it and what the end says.
func ending(t *testing.T, ch <-chan sse) ([]agenttrace.Event, recordView) {
	t.Helper()
	var out []agenttrace.Event
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("the stream ended without saying so, after %d events", len(out))
			}
			if ev.name == "end" {
				var rec recordView
				if err := json.Unmarshal([]byte(ev.data), &rec); err != nil {
					t.Fatal(err)
				}
				if _, more := <-ch; more {
					t.Error("events after the end")
				}
				return out, rec
			}
			var e agenttrace.Event
			if err := json.Unmarshal([]byte(ev.data), &e); err != nil {
				t.Fatal(err)
			}
			out = append(out, e)
		case <-time.After(testTimeout):
			t.Fatalf("no end after %d events", len(out))
		}
	}
}

// view gets the Evaluation id at url.
func view(t *testing.T, url, id string) evaluationView {
	t.Helper()
	resp, err := http.Get(url + "/api/evaluations/" + id)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Evaluation %s: %s", id, resp.Status)
	}
	var v evaluationView
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func status(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// awaitTask waits until the task of the submission sub is in the state
// wanted, and returns it.
func awaitTask(t *testing.T, b *taskboard.Board, sub string, want taskboard.State) taskboard.Task {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for {
		if s, _ := b.Submission(sub); len(s.Tasks) == 1 && s.Tasks[0].State == want {
			return s.Tasks[0]
		}
		if time.Now().After(deadline) {
			s, _ := b.Submission(sub)
			t.Fatalf("submission %s did not come to %s: %+v", sub, want, s.Tasks)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// inPlace checks events are in their places, from first on, each of the
// Evaluation id.
func inPlace(t *testing.T, events []agenttrace.Event, first int, id string) {
	t.Helper()
	for i, e := range events {
		if e.Seq != first+i || e.Evaluation != id {
			t.Fatalf("event %d is %d of %q, want %d of %q", i, e.Seq, e.Evaluation, first+i, id)
		}
	}
}

// TestAnEvaluationIsWatchedAsItIsAnsweredAndAfter: through the service's
// API, an Evaluation's Task Agents' run scripted to report what each of its
// three spaces does, agents of one name in different collaborations among
// them, and the facts of a task dispatched, returned and accepted. Watched
// as it runs, a stream dropped and resumed from its last event's place
// misses and repeats nothing, the run going on unaffected; once the
// answering ends, the record is complete, yet the Evaluation stands where
// the Task Board says: answered while scored, then failed as scoring fails,
// or scored. Another Evaluation's record holds only its own. After, the
// record is read from its file, whole or from a place, and again by a
// service restarted; a place it does not reach is refused, as an Evaluation
// the board did not hand over. A record cut short, gone or written before
// events said whose they were is shown for what it is.
func TestAnEvaluationIsWatchedAsItIsAnsweredAndAfter(t *testing.T) {
	f, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	scores := make(gatedScoring)
	e.Verifier = scores
	gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
	ev := e.Answerer.(*evaluator)
	ev.run = func(te *taskagents.Evaluation, ctx context.Context, task taskagents.Task) (taskagents.Result, error) {
		tasks := te.Space.Emit
		work := te.Workers.(*workers.Groups).Space.Emit
		organize := te.Gate.(*krunner.Gate).Runner.Space.(*semanticagents.Space).Emit
		t1 := te.ID + "-r1-t1"
		wait := func(gate chan struct{}) error {
			if task.Package.Name != "pack/first" {
				return nil
			}
			select {
			case <-gate:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		tasks(runner.Event{Collaboration: te.ID + "-r1-decide-1", Round: "td", Agent: "lead", Kind: "state.running"})
		te.Facts(taskagents.Fact{Kind: taskagents.FactDecided, Round: 1, Detail: "dispatch 1"})
		te.Facts(taskagents.Fact{Kind: taskagents.FactDispatched, Round: 1, Task: t1})
		work(runner.Event{Collaboration: t1 + "-1", Round: "wa", Agent: "lead", Kind: "state.running"})
		work(runner.Event{Collaboration: t1 + "-2", Round: "wb", Agent: "lead", Kind: "state.running"})
		if err := wait(gates[0]); err != nil {
			return taskagents.Result{}, err
		}
		te.Facts(taskagents.Fact{Kind: taskagents.FactReported, Round: 1, Task: t1, Worker: "worker-1", Collaboration: t1 + "-1", Detail: "x is 3"})
		te.Facts(taskagents.Fact{Kind: taskagents.FactReturned, Round: 1, Task: t1, Worker: "worker-1", Collaboration: t1 + "-review1", Detail: "count 2023 only"})
		te.Facts(taskagents.Fact{Kind: taskagents.FactReported, Round: 1, Task: t1, Worker: "worker-1", Detail: "x is 3 in 2023"})
		te.Facts(taskagents.Fact{Kind: taskagents.FactAccepted, Round: 1, Task: t1, Worker: "worker-1", Detail: "it holds"})
		if err := wait(gates[1]); err != nil {
			return taskagents.Result{}, err
		}
		organize(runner.Event{Collaboration: "organize-1", Round: "sa", Agent: "lead", Kind: "state.succeeded"})
		work(runner.Event{Collaboration: t1 + "-1", Round: "wa", Agent: "lead", Kind: "state.succeeded"})
		return taskagents.Result{Answer: "3"}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, err := s.board.Submit(ctx, namedPack(t, "first", true), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.board.Submit(ctx, namedPack(t, "second", true), "", "bob")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	id := awaitTask(t, s.board, first.ID, taskboard.Running).Evaluation

	// Watched as it runs: answer.started, a turn of Task Agents, two facts,
	// two Worker rounds; then dropped.
	watching, drop := context.WithCancel(ctx)
	before := take(t, stream(t, watching, srv.URL, id, ""), 6)
	drop()
	inPlace(t, before, 1, id)
	if v := view(t, srv.URL, id); v.State != taskboard.Running || v.Record.State != recordLive || v.Record.Events != 6 {
		t.Errorf("while it runs: %s, record %+v", v.State, v.Record)
	}
	close(gates[0])
	// Resumed live from its last event's place: the four facts that came
	// meanwhile, and all that comes after, to the end.
	resumed := stream(t, ctx, srv.URL, id, strconv.Itoa(len(before)))
	middle := take(t, resumed, 4)
	inPlace(t, middle, 7, id)
	close(gates[1])
	after, end := ending(t, resumed)
	inPlace(t, after, 11, id)
	watched := slices.Concat(before, middle, after)
	if end.State != recordComplete || end.Events != len(watched) || len(after) != 3 || after[2].Kind != agenttrace.AnswerEnded {
		t.Fatalf("the stream's end %+v after %+v", end, after)
	}

	// Whose each event is, as the run said.
	for _, e := range watched {
		if e.Task != "" {
			t.Errorf("event %d names a test run's task %q", e.Seq, e.Task)
		}
	}
	if w := watched[5]; w.Space != spaceWorkers || w.Collaboration != id+"-r1-t1-2" || w.Round != "wb" || w.Agent != "lead" {
		t.Errorf("a Worker round's event: %+v", w)
	}
	if f := watched[7]; f.Space != spaceTaskAgents || f.Collaboration != "" || f.Kind != agenttrace.FactPrefix+"returned" ||
		f.Data != fmt.Sprintf(`{"round":1,"task":%q,"worker":"worker-1","collaboration":%q,"detail":"count 2023 only"}`, id+"-r1-t1", id+"-r1-t1-review1") {
		t.Errorf("a fact of Task Agents: %+v", f)
	}

	// Answered, it is scored still: the record is complete, the Evaluation
	// is not over. Scoring fails: it failed.
	awaitTask(t, s.board, first.ID, taskboard.Answered)
	v := view(t, srv.URL, id)
	if v.State != taskboard.Answered || v.Record.State != recordComplete || v.Record.Events != len(watched) || v.Submission != first.ID || v.Task != "pack/first" {
		t.Errorf("answered, scored still: %+v", v)
	}
	sum := v.Summary.Spaces
	if len(sum) != 3 || sum[0].Space != spaceTaskAgents || sum[1].Space != spaceWorkers || sum[2].Space != spaceSemantic {
		t.Fatalf("the summary's spaces: %+v", sum)
	}
	if ss := sum[2].Collaborations; len(ss) != 1 || ss[0].ID != "organize-1" || len(ss[0].Rounds) != 1 || ss[0].Rounds[0].Agent != "lead" {
		t.Errorf("Semantic Agents' collaborations, their lead apart from the Worker groups': %+v", ss)
	}
	if st := sum[0].Stages; len(st) != 1 || st[0].Kind != "decided" || st[0].Detail != "dispatch 1" || st[0].Seq != 3 {
		t.Errorf("Task Agents' stages: %+v", st)
	}
	if ws := sum[1].Collaborations; len(ws) != 2 || ws[0].Rounds[0].Agent != "lead" || ws[1].Rounds[0].Agent != "lead" ||
		ws[0].Rounds[0].State != "succeeded" || ws[1].Rounds[0].State != "running" {
		t.Errorf("the Worker groups' collaborations: %+v", ws)
	}
	if ts := sum[0].Tasks; len(ts) != 1 || ts[0].Latest != "accepted" || ts[0].Worker != "worker-1" || ts[0].First != 4 || ts[0].Last != 10 ||
		!slices.Equal(ts[0].Collaborations, []string{id + "-r1-t1-1", id + "-r1-t1-review1"}) {
		t.Errorf("Task Agents' tasks: %+v", ts)
	}
	scores <- errors.New("the verifier broke down")
	awaitTask(t, s.board, first.ID, taskboard.Failed)
	if v := view(t, srv.URL, id); v.State != taskboard.Failed || !strings.Contains(v.Reason, "broke down") || v.Record.State != recordComplete {
		t.Errorf("scoring failed: %s %q, record %+v", v.State, v.Reason, v.Record)
	}

	// The other Evaluation, scored, holds only its own.
	other := awaitTask(t, s.board, second.ID, taskboard.Answered).Evaluation
	scores <- nil
	awaitTask(t, s.board, second.ID, taskboard.Scored)
	theirs, end := ending(t, stream(t, ctx, srv.URL, other, ""))
	inPlace(t, theirs, 1, other)
	if end.State != recordComplete || len(theirs) != len(watched) {
		t.Errorf("the other Evaluation's record: %d events, %+v", len(theirs), end)
	}
	if v := view(t, srv.URL, other); v.State != taskboard.Scored {
		t.Errorf("the other Evaluation: %s", v.State)
	}

	// After, from its file: whole, and from a place.
	whole, end := ending(t, stream(t, ctx, srv.URL, id, ""))
	if !sameEvents(whole, watched) || end.State != recordComplete {
		t.Errorf("read after: %d events, %+v; want what was watched", len(whole), end)
	}
	rest, _ := ending(t, stream(t, ctx, srv.URL, id, "9"))
	if !sameEvents(rest, watched[9:]) {
		t.Errorf("read after from 9: %+v", rest)
	}
	for _, bad := range []string{"-1", "x", strconv.Itoa(len(watched) + 1)} {
		if got := status(t, srv.URL+"/api/evaluations/"+id+"/events?after="+bad); got != http.StatusBadRequest {
			t.Errorf("cursor %q: %d", bad, got)
		}
	}
	for _, unknown := range []string{"nope", "..%2F" + id, first.ID} {
		if got := status(t, srv.URL+"/api/evaluations/"+unknown); got != http.StatusNotFound {
			t.Errorf("Evaluation %q: %d", unknown, got)
		}
	}

	// Restarted, the service reads the same.
	cancel()
	if err := s.handedOver(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	s.shutdown(context.Background())
	again, err := newServer(f.data, "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	defer again.shutdown(context.Background())
	srv = httptest.NewServer(again.routes())
	defer srv.Close()
	ctx = context.Background()
	restarted, end := ending(t, stream(t, ctx, srv.URL, id, ""))
	if !sameEvents(restarted, watched) || end.State != recordComplete || view(t, srv.URL, id).State != taskboard.Failed {
		t.Errorf("restarted: %d events, %+v", len(restarted), end)
	}

	// Cut short as its writing stopped.
	file := filepath.Join(again.evaluationsDir(), first.ID, id, eventsFile)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data[:len(data)-10], 0o644); err != nil {
		t.Fatal(err)
	}
	cut, end := ending(t, stream(t, ctx, srv.URL, id, ""))
	if v := view(t, srv.URL, id); v.Record.State != recordIncomplete || !strings.Contains(v.Record.Problem, "cut short") || v.Record.Events != len(watched)-1 ||
		end != v.Record || !sameEvents(cut, watched[:len(watched)-1]) {
		t.Errorf("cut short: %+v, stream ended %+v with %d events", v.Record, end, len(cut))
	}
	// Resumed past what is left of it, as a watcher who saw more resumes, the
	// stream ends at once, saying the record is incomplete.
	past, end := ending(t, stream(t, ctx, srv.URL, id, strconv.Itoa(len(watched))))
	if len(past) != 0 || end.State != recordIncomplete {
		t.Errorf("resumed past what is left: %d events, %+v", len(past), end)
	}
	// Written before events said whose they were, nor that the answering
	// ended.
	old := `{"task":"r1","agent":"lead","kind":"state.running","time":"2026-01-01T00:00:00Z"}` + "\n"
	if err := os.WriteFile(file, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := view(t, srv.URL, id); v.Record.State != recordIncomplete || v.Record.Problem != "the record does not say the answering ended" ||
		len(v.Summary.Spaces) != 1 || v.Summary.Spaces[0].Space != "" {
		t.Errorf("an older record: %+v", v)
	}
	// Gone.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if v := view(t, srv.URL, id); v.Record.State != recordNone || v.Record.Events != 0 || len(v.Summary.Spaces) != 0 {
		t.Errorf("no record: %+v", v)
	}
	if got := status(t, srv.URL+"/api/evaluations/"+id+"/events"); got != http.StatusNotFound {
		t.Errorf("the events of no record: %d", got)
	}
}

// sameEvents reports whether a and b are the same events, times compared as
// instants.
func sameEvents(a, b []agenttrace.Event) bool {
	return slices.EqualFunc(a, b, func(x, y agenttrace.Event) bool {
		same := x.Time.Equal(y.Time)
		x.Time, y.Time = time.Time{}, time.Time{}
		return same && x == y
	})
}

// TestARecordNotAllKeptIsIncomplete: a record whose file could not be
// written to, though it is all in memory, is not complete once it closes.
func TestARecordNotAllKeptIsIncomplete(t *testing.T) {
	log, err := newEventLog(filepath.Join(t.TempDir(), eventsFile))
	if err != nil {
		t.Fatal(err)
	}
	log.add(event{Kind: agenttrace.AnswerStarted})
	if rec := liveRecordView(log); rec.State != recordLive || rec.Events != 1 {
		t.Errorf("open: %+v", rec)
	}
	log.file.Close() // the disk goes away
	log.add(event{Kind: agenttrace.AnswerEnded})
	if log.close() == nil {
		t.Error("closed without saying the record was not all written")
	}
	if rec := liveRecordView(log); rec.State != recordIncomplete || !strings.Contains(rec.Problem, "not all kept") || rec.Events != 2 {
		t.Errorf("closed: %+v", rec)
	}
}

// holding is an Answerer that holds each task handed over until let, before
// the Answerer it wraps begins.
type holding struct {
	evaluation.Answerer
	let chan struct{}
}

func (h holding) Answer(ctx context.Context, ho taskboard.Handover) (string, json.RawMessage, error) {
	select {
	case <-h.let:
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}
	return h.Answerer.Answer(ctx, ho)
}

// TestARecordNotBegunIsWaitedFor: running as the board says, an Evaluation that has not
// begun its record yet is shown with none, and its stream waits for it,
// then streams it from the start; the record just begun is live, never
// incomplete.
func TestARecordNotBegunIsWaitedFor(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ev := e.Answerer.(*evaluator)
	begun := make(chan struct{})
	ev.run = func(te *taskagents.Evaluation, ctx context.Context, _ taskagents.Task) (taskagents.Result, error) {
		close(begun)
		<-ctx.Done()
		return taskagents.Result{}, ctx.Err()
	}
	let := make(chan struct{})
	e.Answerer = holding{Answerer: ev, let: let}
	// The server closes after the context ends what it still serves.
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, err := s.board.Submit(ctx, namedPack(t, "held", false), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	id := awaitTask(t, s.board, sub.ID, taskboard.Running).Evaluation
	if v := view(t, srv.URL, id); v.Record.State != recordNone || v.State.Over() {
		t.Errorf("not begun: %s, record %+v", v.State, v.Record)
	}
	opened := make(chan (<-chan sse), 1)
	go func() { opened <- stream(t, ctx, srv.URL, id, "") }()
	select {
	case <-opened:
		t.Fatal("the stream of a record not begun did not wait for it")
	case <-time.After(5 * recordPoll):
	}
	close(let)
	<-begun
	if v := view(t, srv.URL, id); v.Record.State != recordLive || v.Record.Events != 1 {
		t.Errorf("begun: record %+v", v.Record)
	}
	var ch <-chan sse
	select {
	case ch = <-opened:
	case <-time.After(testTimeout):
		t.Fatal("the stream did not begin with the record")
	}
	if got := take(t, ch, 1); got[0].Seq != 1 || got[0].Kind != agenttrace.AnswerStarted || got[0].Evaluation != id {
		t.Errorf("the stream began with %+v", got)
	}
}

// TestATestRunsStreamReplaysFromTheStart: a test run's stream, as the pages
// that show it expect, sends every event however it is reconnected, without
// places to resume from.
func TestATestRunsStreamReplaysFromTheStart(t *testing.T) {
	log := closedEventLog([]event{{Seq: 1, Task: "r", Kind: "state.running"}, {Seq: 2, Task: "r", Kind: "text"}, {Seq: 3, Task: "r", Kind: "state.succeeded"}})
	req := httptest.NewRequest(http.MethodGet, "/api/test-runs/r/events?after=2", nil)
	req.Header.Set("Last-Event-ID", "2")
	w := httptest.NewRecorder()
	if err := streamEvents(w, req, log); err != nil {
		t.Fatal(err)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, ": open\n") || strings.Count(body, `data: {"seq"`) != 3 || strings.Contains(body, "id: ") || !strings.HasSuffix(body, "event: end\ndata: {}\n\n") {
		t.Errorf("the stream:\n%s", body)
	}
}
