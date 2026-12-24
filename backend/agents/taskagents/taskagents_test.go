package taskagents

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"collaboration"
	"entry/taskpack"
	"factory"
	"harness"
	"knowledge/production"
	krunner "knowledge/runner"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
	"permission"
	"workspace/local"
)

var ctx = context.Background()

// log is the order things happen in, across the space, the Workers and the
// gate.
type log struct {
	mu    sync.Mutex
	lines []string
}

func (l *log) add(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *log) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

// agent is the space's one scripted agent: it records what it is given and
// the tools it gets, asks of the semantic layer once in the turns asks says,
// if it has the knowledge tool, and replies as reply says, told how many
// turns it took before.
type agent struct {
	mu     sync.Mutex
	inputs []string
	tools  [][]harness.Tool
	log    *log
	asks   func(turn int) bool
	reply  func(input string, turn int) string
}

func (a *agent) Run(_ context.Context, req harness.Request) (harness.Response, error) {
	a.mu.Lock()
	turn := len(a.inputs)
	a.inputs = append(a.inputs, string(req.Input))
	a.tools = append(a.tools, req.Tools)
	a.mu.Unlock()
	kind := "decide"
	if strings.Contains(string(req.Input), "## 验收任务") {
		kind = "review"
	}
	a.log.add("space %s", kind)
	for _, tool := range req.Tools {
		// As the tool would count an ask: Args are the version and the
		// usage file (see newFixture).
		if tool.Name == "knowledge" && a.asks != nil && a.asks(turn) {
			if err := (Knowledge{MaxAsks: 100, Usage: tool.Args[1]}).take(); err != nil {
				return harness.Response{}, err
			}
		}
	}
	return harness.Response{Output: []byte(a.reply(string(req.Input), turn))}, nil
}

// workers are scripted Worker groups: each does a task a little while, so
// that tasks at once overlap, and reports what report says.
type workers struct {
	mu      sync.Mutex
	idle    int
	log     *log
	done    []Assignment
	written []production.Acceptance
	running int
	most    int
	report  func(a Assignment) Report
}

func (w *workers) Idle(context.Context) (int, error) { return w.idle, nil }

func (w *workers) Do(_ context.Context, a Assignment) (Report, error) {
	w.mu.Lock()
	w.done = append(w.done, a)
	w.running++
	w.most = max(w.most, w.running)
	w.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	w.mu.Lock()
	w.running--
	w.mu.Unlock()
	w.log.add("do %s", a.Task)
	return w.report(a), nil
}

func (w *workers) Write(_ context.Context, r Report, acc production.Acceptance) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.written = append(w.written, acc)
	w.log.add("write %s", r.Task)
	return nil
}

// gate is a scripted gate of the first build: it releases it at the
// attempt release says, counted from 1; 0 never.
type gate struct {
	log        *log
	dispatched []string
	release    int
	attempts   int
}

func (g *gate) Dispatched(_ context.Context, evaluation string, tasks []string) (krunner.Build, error) {
	g.dispatched = tasks
	g.log.add("gate dispatched %s", strings.Join(tasks, ","))
	return krunner.Build{Evaluation: evaluation, Tasks: tasks, State: krunner.BuildWaiting}, nil
}

func (g *gate) Advance(_ context.Context, evaluation string) (krunner.Build, error) {
	g.log.add("gate advance")
	return g.attempt(evaluation), nil
}

func (g *gate) Retry(_ context.Context, evaluation string) (krunner.Build, error) {
	g.log.add("gate retry")
	return g.attempt(evaluation), nil
}

func (g *gate) attempt(evaluation string) krunner.Build {
	g.attempts++
	if g.attempts != g.release {
		return krunner.Build{Evaluation: evaluation, State: krunner.BuildFailed, Attempt: g.attempts, Problems: []string{"no usable layer"}}
	}
	return krunner.Build{Evaluation: evaluation, State: krunner.BuildReady, Attempt: g.attempts, Version: "1"}
}

// candidate is one the Node Contract takes.
func candidate(id string) production.Candidate {
	return production.Candidate{ID: id, Kind: semantic.Fact, Statement: "NL issues the most transactions",
		Fields: []production.Field{{Source: "payments", Type: semantic.Database, Name: "issuing_country", Version: "sha256:ab"}}}
}

func goodReport(a Assignment) Report {
	return Report{Worker: "worker-" + a.Task[len(a.Task)-1:], Summary: "counted by issuing_country", Candidates: []production.Candidate{candidate("c1")}}
}

var task = Task{
	Question: taskpack.Question{ID: "5", Question: "Which issuing country has the most transactions?", Guidelines: "Just the code."},
	Package: taskpack.Package{TaskType: "支付数据分析", DataSources: []taskpack.Source{
		{Name: "payments", Kind: "表", Rows: 10, Description: "payments"},
		{Name: "fees", Kind: "规则", Rows: 2, Description: "fees"},
	}},
	Sources: []string{"payments"},
}

// fixture is an Evaluation on the scripted space, Workers and gate, over an
// empty Knowledge Runtime.
type fixture struct {
	e       *Evaluation
	agent   *agent
	workers *workers
	gate    *gate
	log     *log
	asked   []Knowledge
}

func newFixture(t *testing.T, reply func(input string, turn int) string) *fixture {
	t.Helper()
	l := &log{}
	f := &fixture{agent: &agent{log: l, reply: reply}, log: l, gate: &gate{log: l, release: 1},
		workers: &workers{idle: 2, log: l, report: goodReport}}
	reg := harness.NewRegistry()
	if err := reg.Register("lead", f.agent); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	t.Cleanup(func() { rt.Close() })
	f.e = &Evaluation{
		ID: "eval-1",
		Space: Space{
			Assembly: factory.Assembly{
				Workspace: local.Workspace{Root: t.TempDir(), Homes: t.TempDir()},
				Harnesses: reg,
				Policies:  map[string]permission.Policy{"lead": {Files: permission.Grants{{Path: ".", Access: permission.Read}}}},
				Style:     collaboration.Messages,
			},
			Entry:  "lead",
			Askers: []string{"lead"},
		},
		Workers:   f.workers,
		MaxAsks:   5,
		TaskType:  "支付数据分析",
		Knowledge: rt,
		KnowledgeTool: func(k Knowledge) harness.Tool {
			f.asked = append(f.asked, k)
			return harness.Tool{Name: "knowledge", Command: "knowledge-tools", Args: []string{fmt.Sprint(k.Version), k.Usage}}
		},
		Gate:   f.gate,
		Rounds: 3,
	}
	return f
}

const (
	answer      = `<decision>{"answer": "NL", "basis": "the counts"}</decision>`
	acceptIt    = `<decision>{"verdict": "accept", "reason": "counted every payment"}</decision>`
	dispatchOne = `<decision>{"dispatch": [{"subject": "issuing countries", "scope": "all payments", "measure": "count", "brief": "count payments by issuing_country", "sources": ["payments"]}], "basis": "nothing known yet"}</decision>`
	dispatchTwo = `<decision>{"dispatch": [` +
		`{"subject": "issuing countries", "scope": "2023", "measure": "count", "brief": "count by issuing_country", "sources": ["payments"]},` +
		`{"subject": "ip countries", "scope": "2023", "measure": "count", "brief": "count by ip_country", "sources": ["payments"]}], "basis": "nothing known yet"}</decision>`
)

// reviewing replies to a review with review, and to a decision with what
// decide says for the round, counted from 1.
func reviewing(review func(input string) string, decide ...string) func(string, int) string {
	round := 0
	return func(input string, _ int) string {
		if strings.Contains(input, "## 验收任务") {
			return review(input)
		}
		round++
		return decide[min(round, len(decide))-1]
	}
}

func TestATaskOfAnotherTypeIsRefused(t *testing.T) {
	f := newFixture(t, reviewing(nil, answer))
	other := task
	other.Package.TaskType = "财务审计"
	if _, err := f.e.Run(ctx, other); err == nil || !strings.Contains(err.Error(), "财务审计") {
		t.Errorf("a task of another type: %v", err)
	}
	if len(f.agent.inputs) > 0 {
		t.Error("the space worked on a task of another type")
	}
}

// TestWhatIsKnownIsAnsweredWithoutDispatching: what the semantic layer
// answers, the space answers, at the version it read, and no Worker is
// dispatched; the asks go through the knowledge tool, its askers', at that
// version and within the decision's asks.
func TestWhatIsKnownIsAnsweredWithoutDispatching(t *testing.T) {
	f := newFixture(t, reviewing(nil, answer))
	f.agent.asks = func(int) bool { return true }
	v := populate(t, f.e.Knowledge)
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if res.Answer != "NL" || res.Basis != "the counts" || res.Version != v || res.Rounds != 1 {
		t.Errorf("result %+v, want NL at version %d in round 1", res, v)
	}
	if len(f.workers.done) > 0 {
		t.Errorf("dispatched %v", f.workers.done)
	}
	if len(f.asked) != 1 || f.asked[0].Version != v || f.asked[0].MaxAsks != 5 {
		t.Fatalf("the knowledge asked: %+v", f.asked)
	}
	if got := f.agent.tools[0]; len(got) != 1 || got[0].Name != "knowledge" {
		t.Errorf("the asker's tools: %+v", got)
	}
	if !strings.Contains(f.agent.inputs[0], fmt.Sprintf("语义版本 %d", v)) || !strings.Contains(f.agent.inputs[0], "一共可以问 5 次") {
		t.Errorf("the space was not told what it may ask:\n%s", f.agent.inputs[0])
	}
}

// TestAnAnswerRestsOnTheSemanticLayer: where the semantic layer holds
// anything, an answer the decision made without asking of it is refused,
// saying so; once asked, it is taken. The tracks the space is told say what
// each task covers, not what its Worker found.
func TestAnAnswerRestsOnTheSemanticLayer(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	// It asks nothing until told it must.
	f.agent.asks = func(turn int) bool { return strings.Contains(f.agent.inputs[turn], "回答之前要先用") }
	populate(t, f.e.Knowledge)
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	in := f.agent.inputs
	if res.Answer != "NL" || !strings.Contains(in[len(in)-1], "回答之前要先用 semantic_overview") {
		t.Errorf("result %+v; the last input:\n%s", res, in[len(in)-1])
	}
	for _, input := range in {
		if strings.Contains(input, "## 现在") && strings.Contains(input, "counted by issuing_country") {
			t.Errorf("a decision was told what a Worker found:\n%s", input)
		}
	}
}

// TestNoMoreTasksAreDispatchedThanWorkersAreIdle: a decision dispatching
// more tasks than Workers are idle, or reading a source the task was not
// granted, is refused, saying why, and the space decides again; the tasks
// dispatched are worked on at once.
func TestNoMoreTasksAreDispatchedThanWorkersAreIdle(t *testing.T) {
	tooMany := `<decision>{"dispatch": [` + strings.Repeat(`{"subject": "s", "scope": "x", "measure": "m", "brief": "b", "sources": ["payments"]},`, 2) +
		`{"subject": "s", "scope": "x", "measure": "m", "brief": "b", "sources": ["payments"]}], "basis": "need all three"}</decision>`
	notGranted := `<decision>{"dispatch": [{"subject": "s", "scope": "x", "measure": "m", "brief": "b", "sources": ["fees"]}], "basis": "fees"}</decision>`
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, tooMany, notGranted, dispatchTwo, answer))
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	in := f.agent.inputs
	if !strings.Contains(in[1], "派发了 3 题，空闲的 Worker 运行组只有 2 个") || !strings.Contains(in[2], `数据源 "fees" 不在本任务能用的数据源里`) {
		t.Errorf("the refusals were not told:\n%s\n---\n%s", in[1], in[2])
	}
	if len(f.workers.done) != 2 || f.workers.most != 2 {
		t.Errorf("dispatched %d, at once %d; want 2 at once", len(f.workers.done), f.workers.most)
	}
	if res.Answer != "NL" || res.Rounds != 2 {
		t.Errorf("result %+v", res)
	}
}

// TestTheSecondRoundWaitsForTheFirstBuild: once the first round's tasks are
// all accepted and written, the gate is told them and builds; only once the
// build is released does the space decide the second round. A build that
// failed is tried again; one not released in three attempts stops the
// Evaluation.
func TestTheSecondRoundWaitsForTheFirstBuild(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchTwo, answer))
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	lines := f.log.all()
	advance := slices.Index(lines, "gate advance")
	if advance < 0 || lines[len(lines)-1] != "space decide" || slices.Index(lines[advance:], "space decide") != len(lines[advance:])-1 {
		t.Errorf("the second round did not wait for the build: %v", lines)
	}
	for _, task := range f.gate.dispatched {
		if !slices.Contains(lines[:advance], "write "+task) {
			t.Errorf("the gate was told %s before its work was written: %v", task, lines)
		}
	}
	if len(f.gate.dispatched) != 2 {
		t.Errorf("the gate was told %v", f.gate.dispatched)
	}

	retried := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	retried.gate.release = 3
	if _, err := retried.e.Run(ctx, task); err != nil {
		t.Fatalf("a build released on its third attempt: %v", err)
	}
	if got := strings.Join(retried.log.all(), "\n"); strings.Count(got, "gate retry") != 2 || !strings.HasSuffix(got, "gate retry\nspace decide") {
		t.Errorf("a build that failed was not tried again before the second round:\n%s", got)
	}

	held := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	held.gate.release = 0
	if _, err := held.e.Run(ctx, task); err == nil || !strings.Contains(err.Error(), "not released") {
		t.Errorf("a build not released: %v", err)
	}
	if held.gate.attempts != maxBuilds {
		t.Errorf("the build was tried %d times, want %d", held.gate.attempts, maxBuilds)
	}
	if n := strings.Count(strings.Join(held.log.all(), "\n"), "space decide"); n != 1 {
		t.Errorf("the space decided %d times with the build not released", n)
	}
}

// TestEachReportIsReviewedAlone: each report is accepted or returned on its
// own; one returned goes back to the Worker group that did it, with why, and
// only it is done again; work is written once accepted, and the tracks say
// what each task went through.
func TestEachReportIsReviewedAlone(t *testing.T) {
	returned := false
	review := func(input string) string {
		if strings.Contains(input, "ip countries") && !returned {
			returned = true
			return `<decision>{"verdict": "return", "reason": "count 2023 only"}</decision>`
		}
		return acceptIt
	}
	f := newFixture(t, reviewing(review, dispatchTwo, answer))
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.workers.done) != 3 {
		t.Fatalf("done %d times, want 3", len(f.workers.done))
	}
	again := f.workers.done[2]
	if again.Task != "eval-1-r1-t2" || again.Worker != "worker-2" || !slices.Equal(again.Returns, []string{"count 2023 only"}) {
		t.Errorf("done again: %+v", again)
	}
	if len(f.workers.written) != 2 {
		t.Errorf("written %+v", f.workers.written)
	}
	for _, w := range f.workers.written {
		if w.By != "lead" {
			t.Errorf("accepted by %q, not the space's entry", w.By)
		}
	}
	byTask := map[string]Track{}
	for _, tr := range res.Tracks {
		byTask[tr.Task] = tr
	}
	if tr := byTask["eval-1-r1-t2"]; tr.State != Accepted || tr.Subject != "ip countries" || tr.Scope != "2023" || tr.Measure != "count" || len(tr.Returns) != 1 || tr.Worker != "worker-2" {
		t.Errorf("the returned task's track: %+v", tr)
	}
	if tr := byTask["eval-1-r1-t1"]; tr.State != Accepted || len(tr.Returns) != 0 {
		t.Errorf("the other task's track: %+v", tr)
	}
}

// TestATaskIsReturnedAtMostTwice: past the returns a task may have, a return
// is refused, saying so, and the space accepts or drops it; dropped work is
// not written.
func TestATaskIsReturnedAtMostTwice(t *testing.T) {
	// It returns the task whatever it is told, until a return is refused.
	review := func(input string) string {
		if strings.Contains(input, "上一次的决定不能采用") {
			return `<decision>{"verdict": "drop", "reason": "not worth it"}</decision>`
		}
		return `<decision>{"verdict": "return", "reason": "not enough"}</decision>`
	}
	f := newFixture(t, reviewing(review, dispatchOne, answer))
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.workers.done) != 3 || len(f.workers.written) != 0 {
		t.Errorf("done %d times, written %d; want 3 and none", len(f.workers.done), len(f.workers.written))
	}
	if tr := res.Tracks[0]; tr.State != Dropped || len(tr.Returns) != 2 || tr.Reason != "not worth it" {
		t.Errorf("track %+v", tr)
	}
	if last := f.agent.inputs[len(f.agent.inputs)-2]; !strings.Contains(last, "已经退回了 2 次，不能再退回") {
		t.Errorf("the refused return was not told:\n%s", last)
	}
	if len(f.gate.dispatched) != 0 {
		t.Errorf("the gate was told %v, with nothing accepted", f.gate.dispatched)
	}
}

// TestWorkTheNodeContractRefusesIsReturnedAsItIs: a report whose candidates
// could not be written is returned, saying why, without the space reviewing
// it.
func TestWorkTheNodeContractRefusesIsReturnedAsItIs(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	first := true
	f.workers.report = func(a Assignment) Report {
		r := goodReport(a)
		if first {
			first = false
			r.Candidates[0].Fields = nil
		}
		return r
	}
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if len(f.workers.done) != 2 || !strings.Contains(strings.Join(f.workers.done[1].Returns, ""), "Node Contract") {
		t.Errorf("done: %+v", f.workers.done)
	}
	if n := strings.Count(strings.Join(f.log.all(), "\n"), "space review"); n != 1 {
		t.Errorf("the space reviewed %d reports, want only the one that could be written", n)
	}
}

// TestTheLastRoundAnswers: in the last round the space may only answer.
func TestTheLastRoundAnswers(t *testing.T) {
	f := newFixture(t, reviewing(nil, dispatchOne, answer))
	f.e.Rounds = 1
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.agent.inputs[1], "这是最后一轮，只能回答") || res.Answer != "NL" || len(f.workers.done) > 0 {
		t.Errorf("result %+v, inputs %q", res, f.agent.inputs)
	}
}

// TestADecisionThatNeverHoldsStops: a space that never gives a decision that
// holds stops the Evaluation, saying why.
func TestADecisionThatNeverHoldsStops(t *testing.T) {
	f := newFixture(t, reviewing(nil, "no decision here"))
	_, err := f.e.Run(ctx, task)
	if err == nil || !strings.Contains(err.Error(), "<decision>") || len(f.agent.inputs) != maxAttempts {
		t.Errorf("%v after %d turns", err, len(f.agent.inputs))
	}
}

// TestMemoryIsInheritedOnlyWhenGiven: an Evaluation inheriting an earlier
// one's memory is told it; one starting afresh is not.
func TestMemoryIsInheritedOnlyWhenGiven(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	first, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.agent.inputs[0], "上一次运行的记忆") {
		t.Error("an Evaluation starting afresh was told a memory")
	}
	g := newFixture(t, reviewing(nil, answer))
	m := first.Memory(task)
	g.e.ID, g.e.Memory = "eval-2", &m
	if _, err := g.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if in := g.agent.inputs[0]; !strings.Contains(in, "上一次运行的记忆") || !strings.Contains(in, "count payments by issuing_country") {
		t.Errorf("the memory was not told:\n%s", in)
	}
}

func TestARunNeedsItsParameters(t *testing.T) {
	f := newFixture(t, reviewing(nil, answer))
	f.e.Gate = nil
	if _, err := f.e.Run(ctx, task); err == nil {
		t.Error("ran without a gate")
	}
	f = newFixture(t, reviewing(nil, answer))
	f.e.MaxAsks = 0
	if _, err := f.e.Run(ctx, task); err == nil {
		t.Error("ran with no asks")
	}
}
