package taskagents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	// after, if set, is called once a turn has asked, with its tools.
	after func(turn int, tools []harness.Tool)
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
		// As the tool would count an ask that read: Args are the version,
		// the usage file, the reads file and the most asks (see newFixture).
		if tool.Name == "knowledge" && a.asks != nil && a.asks(turn) {
			most, err := strconv.Atoi(tool.Args[3])
			if err != nil {
				return harness.Response{}, err
			}
			k := Knowledge{MaxAsks: most, Usage: tool.Args[1], Reads: tool.Args[2]}
			if err := errors.Join(k.take(), k.read()); err != nil {
				return harness.Response{}, err
			}
		}
	}
	if a.after != nil {
		a.after(turn, req.Tools)
	}
	return harness.Response{Output: []byte(a.reply(string(req.Input), turn))}, nil
}

// workers are scripted Worker groups: each does a task a little while, so
// that tasks at once overlap, unless stopped, and reports what report says;
// the tasks that fail fail at once. Holding, they do a task until stopped;
// onStop, if set, is called as a task is stopped.
type workers struct {
	mu      sync.Mutex
	idle    int
	log     *log
	done    []Assignment
	written []production.Acceptance
	running int
	most    int
	report  func(a Assignment) Report
	fail    []string // the tasks whose doing fails
	hold    bool
	onStop  func()
	idleErr error // what telling the idle groups fails with, if anything
}

func (w *workers) Idle(context.Context) (int, error) { return w.idle, w.idleErr }

func (w *workers) Do(ctx context.Context, a Assignment) (Report, error) {
	w.mu.Lock()
	w.done = append(w.done, a)
	w.running++
	w.most = max(w.most, w.running)
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.running--
		w.mu.Unlock()
	}()
	if slices.Contains(w.fail, a.Task) {
		w.log.add("do %s", a.Task)
		return Report{}, errors.New("the Worker group broke down")
	}
	var done <-chan time.Time
	if !w.hold {
		done = time.After(30 * time.Millisecond)
	}
	select {
	case <-ctx.Done():
		w.log.add("stopped %s", a.Task)
		if w.onStop != nil {
			w.onStop()
		}
		return Report{}, context.Cause(ctx)
	case <-done:
	}
	w.log.add("do %s", a.Task)
	rep := w.report(a)
	rep.Collaboration = fmt.Sprintf("group-%s-%d", a.Task, len(a.Returns))
	return rep, nil
}

func (w *workers) Write(_ context.Context, r Report, acc production.Acceptance) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.written = append(w.written, acc)
	w.log.add("write %s", r.Task)
	return nil
}

// gate is a scripted gate of the first build: another builds it the first
// running times it is advanced; then it releases it at the attempt release
// says, counted from 1, 0 never, at version, "0" if not set; onRelease, if
// set, is called as it releases it. Advancing fails with advanceErr, if set;
// earlier, if set, is the build an earlier run of the ID left. As the gate
// would, it drops tasks only from a build still waiting.
type gate struct {
	log        *log
	dispatched []string
	dropped    []string
	drops      int // the calls that dropped tasks
	running    int
	claimed    int // times another has claimed it, yet to keep it building
	retryTaken int // times another has claimed its next attempt, yet to keep it
	release    int
	attempts   int
	version    string
	onRelease  func()
	advanceErr error
	earlier    *krunner.Build
	state      krunner.BuildState // as last returned
	ends       int                // the calls that ended the build
}

func (g *gate) Ended(_ context.Context, evaluation string) (krunner.Build, error) {
	g.ends++
	g.log.add("gate ended")
	switch g.state {
	case krunner.BuildRunning:
		return krunner.Build{Evaluation: evaluation, State: g.state}, krunner.ErrBuilding
	case krunner.BuildWaiting, krunner.BuildFailed:
		g.state = krunner.BuildEnded
	}
	return krunner.Build{Evaluation: evaluation, State: g.state}, nil
}

func (g *gate) Dropped(_ context.Context, evaluation string, tasks ...string) (krunner.Build, error) {
	if g.state != krunner.BuildWaiting {
		return krunner.Build{Evaluation: evaluation, State: g.state}, fmt.Errorf("%w: %s", krunner.ErrNotWaiting, g.state)
	}
	g.dropped = append(g.dropped, tasks...)
	g.drops++
	g.log.add("gate dropped %s", strings.Join(tasks, ","))
	return krunner.Build{Evaluation: evaluation, State: krunner.BuildWaiting}, nil
}

func (g *gate) Dispatched(_ context.Context, evaluation string, tasks []string) (krunner.Build, error) {
	g.log.add("gate dispatched %s", strings.Join(tasks, ","))
	if g.earlier != nil {
		g.state = g.earlier.State
		return *g.earlier, nil
	}
	g.dispatched, g.state = tasks, krunner.BuildWaiting
	return krunner.Build{Evaluation: evaluation, Tasks: tasks, State: krunner.BuildWaiting, Revision: 1}, nil
}

func (g *gate) Advance(_ context.Context, evaluation string) (krunner.Build, error) {
	g.log.add("gate advance")
	if g.advanceErr != nil {
		return krunner.Build{}, g.advanceErr
	}
	if g.running > 0 {
		g.state = krunner.BuildRunning
		g.running--
		return krunner.Build{Evaluation: evaluation, State: krunner.BuildRunning}, nil
	}
	if g.claimed > 0 {
		g.claimed--
		g.state = krunner.BuildWaiting
		return krunner.Build{Evaluation: evaluation, State: krunner.BuildWaiting}, nil
	}
	return g.attempt(evaluation), nil
}

func (g *gate) Retry(_ context.Context, b krunner.Build, most int) (krunner.Build, error) {
	g.log.add("gate retry")
	if b.Attempt >= most {
		return b, nil
	}
	if g.retryTaken > 0 {
		g.retryTaken--
		return b, nil // as found: another has claimed the attempt
	}
	return g.attempt(b.Evaluation), nil
}

func (g *gate) attempt(evaluation string) krunner.Build {
	g.attempts++
	g.state = krunner.BuildReady
	if g.attempts != g.release {
		g.state = krunner.BuildFailed
		return krunner.Build{Evaluation: evaluation, State: krunner.BuildFailed, Attempt: g.attempts, Revision: g.attempts, Problems: []string{"no usable layer"}}
	}
	if g.onRelease != nil {
		g.onRelease()
	}
	version := g.version
	if version == "" {
		version = "0"
	}
	return krunner.Build{Evaluation: evaluation, State: krunner.BuildReady, Attempt: g.attempts, Revision: g.attempts, Version: version}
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
	Package: taskpack.Package{Name: "dabstep/task-5", TaskType: "支付数据分析", Artifact: "/app/answer.txt",
		Instruction: "Which issuing country has the most transactions?\n\nJust the code.\n", DataSources: []taskpack.Source{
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
			if k.Runtime == nil {
				t.Error("the knowledge tool was not given the runtime to serve")
			}
			return harness.Tool{Name: "knowledge", Command: "knowledge-tools", Args: []string{fmt.Sprint(k.Version), k.Usage, k.Reads, fmt.Sprint(k.MaxAsks)}}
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
// version and within the decision's asks. The space is told the task's
// instruction, and that its answer is what is delivered at the artifact.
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
	if !strings.Contains(f.agent.inputs[0], "## 题目\nWhich issuing country has the most transactions?\n\nJust the code.\n") ||
		!strings.Contains(f.agent.inputs[0], "回答会原样写进 /app/answer.txt 交付") {
		t.Errorf("the space was not told the task's instruction and where its answer is delivered:\n%s", f.agent.inputs[0])
	}
}

// TestAnyStyleOfCollaborationWorks: Task Agents do not depend on how the
// space collaborates: the factory builds it, its entry starts the turn and
// answers it. The same Evaluation, dispatching, reviewing and answering from
// the semantic layer, runs on every style; a style added to collaboration
// takes a line here.
func TestAnyStyleOfCollaborationWorks(t *testing.T) {
	for name, style := range map[string]collaboration.Style{
		"messages (a supervisor)": collaboration.Messages,
		"group chat":              collaboration.GroupChat,
		"bus":                     collaboration.Bus,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
			f.e.Space.Assembly.Style = style
			f.agent.asks = func(int) bool { return true }
			populate(t, f.e.Knowledge)
			res, err := f.e.Run(ctx, task)
			if err != nil {
				t.Fatal(err)
			}
			if res.Answer != "NL" || res.Rounds != 2 || len(f.workers.written) != 1 {
				t.Errorf("result %+v, written %v", res, f.workers.written)
			}
		})
	}
}

// TestAnAnswerRestsOnTheSemanticLayer: where the semantic layer holds
// anything, an answer the decision made without asking of it is refused,
// saying so; once asked, it is taken. The tracks the space is told say what
// each task covers, not what its Worker found.
func TestAnAnswerRestsOnTheSemanticLayer(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	// It asks nothing until told it must; once told, it does, in the attempt
	// that answers.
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

// TestWhatWasReadCountsForTheAttemptThatReadIt: an attempt that read the
// semantic layer but gave no decision that holds leaves nothing read to the
// next: answering without asking again, that is refused.
func TestWhatWasReadCountsForTheAttemptThatReadIt(t *testing.T) {
	replies := []string{"thinking, no decision yet", answer, answer}
	f := newFixture(t, func(_ string, turn int) string { return replies[min(turn, len(replies)-1)] })
	// It asks in the first attempt alone, then in the third, once told.
	f.agent.asks = func(turn int) bool { return turn != 1 }
	populate(t, f.e.Knowledge)
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if len(f.agent.inputs) != 3 || !strings.Contains(f.agent.inputs[2], "回答之前要先用") {
		t.Errorf("an answer resting on an earlier attempt's reads was taken: %d turns", len(f.agent.inputs))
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

// TestTheSecondRoundWaitsForTheFirstBuild: the gate is told the first
// round's tasks as they are dispatched, before any of their work is written;
// once they are all accepted and written, it builds, and only once the build
// is released does the space decide the second round. A build that failed is
// tried again; one not released in three attempts stops the Evaluation.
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
	told := slices.Index(lines, "gate dispatched eval-1-r1-t1,eval-1-r1-t2")
	if told < 0 || slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "do ") }) < told {
		t.Errorf("the gate was not told the first round's tasks before they were done: %v", lines)
	}
	for _, task := range f.gate.dispatched {
		if !slices.Contains(lines[:advance], "write "+task) {
			t.Errorf("the build started before %s's work was written: %v", task, lines)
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
	if last := f.agent.inputs[len(f.agent.inputs)-1]; strings.Contains(last, "count 2023 only") {
		t.Errorf("a later decision was told why a task was returned, which may quote its findings:\n%s", last)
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

// TestTaskAgentsTellWhatTheyDo: each round's decision, the first build and
// each task's dispatch, reports and their review are told as they happen, in
// order, of the round and the task they are of; a task fails told so.
func TestTaskAgentsTellWhatTheyDo(t *testing.T) {
	returned := false
	review := func(input string) string {
		if strings.Contains(input, "ip countries") && !returned {
			returned = true
			return `<decision>{"verdict": "return", "reason": "count 2023 only"}</decision>`
		}
		return acceptIt
	}
	f := newFixture(t, reviewing(review, dispatchTwo, answer))
	var facts []Fact
	f.e.Facts = func(fact Fact) { facts = append(facts, fact) }
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	of := func(task string) []string {
		var out []string
		for _, fact := range facts {
			if fact.Task == task {
				out = append(out, fmt.Sprintf("%d %s %s %s", fact.Round, fact.Kind, fact.Worker, fact.Detail))
			}
		}
		return out
	}
	for _, fact := range facts {
		if fact.Time.IsZero() {
			t.Errorf("fact %+v has no time", fact)
		}
	}
	rounds := of("")
	if len(rounds) != 4 || !strings.HasPrefix(rounds[0], "1 decided  第 1 轮") || rounds[1] != "2 building  " ||
		!strings.HasPrefix(rounds[2], "2 built  ") || !strings.HasPrefix(rounds[3], "2 decided  第 2 轮") || !strings.Contains(rounds[3], "回答") {
		t.Errorf("the rounds' facts: %q", rounds)
	}
	if got := of("eval-1-r1-t2"); len(got) != 5 || got[0] != "1 dispatched  " || !strings.HasPrefix(got[1], "1 reported worker-2 ") ||
		got[2] != "1 returned worker-2 count 2023 only" || !strings.HasPrefix(got[3], "1 reported worker-2 ") || !strings.HasPrefix(got[4], "1 accepted worker-2 ") {
		t.Errorf("the returned task's facts: %q", got)
	}
	if got := of("eval-1-r1-t1"); len(got) != 3 || got[0] != "1 dispatched  " || !strings.HasPrefix(got[2], "1 accepted worker-1 ") {
		t.Errorf("the other task's facts: %q", got)
	}
	// Each fact names the collaboration it came of, as its source says.
	for _, fact := range facts {
		if want := fmt.Sprintf("eval-1-r%d-decide-1", fact.Round); fact.Kind == FactDecided && fact.Collaboration != want {
			t.Errorf("the decision of round %d came of %q, want %q", fact.Round, fact.Collaboration, want)
		}
	}
	t2 := slices.DeleteFunc(slices.Clone(facts), func(f Fact) bool { return f.Task != "eval-1-r1-t2" })
	if got, want := collaborations(t2), []string{"", "group-eval-1-r1-t2-0", "eval-1-r1-eval-1-r1-t2-review1-1", "group-eval-1-r1-t2-1", "eval-1-r1-eval-1-r1-t2-review2-1"}; !slices.Equal(got, want) {
		t.Errorf("the returned task's facts came of %q, want %q", got, want)
	}
	decided := slices.IndexFunc(facts, func(f Fact) bool { return f.Kind == FactDecided })
	building := slices.IndexFunc(facts, func(f Fact) bool { return f.Kind == FactBuilding })
	if last := slices.IndexFunc(facts, func(f Fact) bool { return f.Kind == FactAccepted && f.Task == "eval-1-r1-t2" }); !(decided < last && last < building) {
		t.Errorf("facts out of order: %+v", facts)
	}

	failing := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchTwo, answer))
	failing.workers.fail = []string{"eval-1-r1-t1"}
	var told []Fact
	failing.e.Facts = func(fact Fact) { told = append(told, fact) }
	if _, err := failing.e.Run(ctx, task); err == nil {
		t.Fatal("a task that failed did not fail the run")
	}
	for _, id := range []string{"eval-1-r1-t1", "eval-1-r1-t2"} {
		i := slices.IndexFunc(told, func(f Fact) bool { return f.Task == id && f.Kind == FactFailed })
		if i < 0 || told[i].Detail == "" {
			t.Errorf("task %s was not told failed, with why: %+v", id, told)
		}
	}
}

// collaborations are the collaborations facts came of, in turn.
func collaborations(facts []Fact) []string {
	out := make([]string, len(facts))
	for i, f := range facts {
		out[i] = f.Collaboration
	}
	return out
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
	if !slices.Equal(f.gate.dropped, []string{"eval-1-r1-t1"}) || slices.Contains(f.log.all(), "gate advance") {
		t.Errorf("the gate was told dropped %v; nothing accepted, yet advanced: %v", f.gate.dropped, f.log.all())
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
	if len(f.workers.done) != 2 || !strings.Contains(strings.Join(f.workers.done[1].Returns, ""), "rests on no field") {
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

// TestAFailedFirstRoundLetsGoOfItsTasks: when a first-round task fails and
// the Evaluation stops, the first build is ended, so that the work accepted
// is organized beside the main line; the task that failed is tracked as
// failed, saying how.
func TestAFailedFirstRoundLetsGoOfItsTasks(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchTwo, answer))
	f.workers.fail, f.workers.hold = []string{"eval-1-r1-t2"}, true
	res, err := f.e.Run(ctx, task)
	if err == nil || !strings.Contains(err.Error(), "broke down") {
		t.Fatalf("a first round a task of which failed: %v", err)
	}
	if f.gate.ends != 1 || f.gate.state != krunner.BuildEnded || f.gate.drops != 0 {
		t.Errorf("ended %d times, the build %s, %d drops; want it ended once, nothing dropped", f.gate.ends, f.gate.state, f.gate.drops)
	}
	if tr := res.Tracks[1]; tr.State != Failed || !strings.Contains(tr.Reason, "broke down") {
		t.Errorf("the failed task's track: %+v", tr)
	}
	// The other task stops with it: nothing of it is reviewed or written.
	if tr := res.Tracks[0]; tr.State != Failed || tr.Reason != "stopped as task eval-1-r1-t2 failed" || len(f.workers.written) != 0 || strings.Contains(err.Error(), "stopped") {
		t.Errorf("the other task's track %+v, written %v, error %v; want it stopped, nothing written, the error the failed task's", tr, f.workers.written, err)
	}
	if n := strings.Count(strings.Join(f.log.all(), "\n"), "space review"); n != 0 {
		t.Errorf("%d reviews after the round failed", n)
	}
}

// TestTasksThatFailTogetherEachFailForThemselves: a task that fails on its
// own as another fails keeps what it failed with, and the round's error has
// both.
func TestTasksThatFailTogetherEachFailForThemselves(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchTwo, answer))
	f.workers.fail = []string{"eval-1-r1-t1", "eval-1-r1-t2"}
	res, err := f.e.Run(ctx, task)
	if err == nil || strings.Count(err.Error(), "broke down") != 2 {
		t.Fatalf("two tasks that failed: %v", err)
	}
	for _, tr := range res.Tracks {
		if tr.State != Failed || !strings.Contains(tr.Reason, "broke down") {
			t.Errorf("track %s: %s, %q; want failed for its own breakdown", tr.Task, tr.State, tr.Reason)
		}
	}
}

// TestAStopIsTheFailuresWhateverTheCallerDoesLater: a task stopped by
// another's failure fails for that task, though the caller stops too before
// it is done.
func TestAStopIsTheFailuresWhateverTheCallerDoesLater(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchTwo, answer))
	stopping, cancel := context.WithCancel(ctx)
	defer cancel()
	f.workers.fail, f.workers.hold, f.workers.onStop = []string{"eval-1-r1-t2"}, true, cancel
	res, err := f.e.Run(stopping, task)
	if err == nil || strings.Count(err.Error(), "broke down") != 1 {
		t.Fatalf("a round a task of which failed: %v", err)
	}
	if tr := res.Tracks[0]; tr.Reason != "stopped as task eval-1-r1-t2 failed" {
		t.Errorf("the stopped task's track: %+v", tr)
	}
}

// TestARunStoppedByItsCallerFailsEachTaskForItself: tasks the caller stops
// fail for what they failed with, none for another.
func TestARunStoppedByItsCallerFailsEachTaskForItself(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchTwo, answer))
	f.workers.hold = true
	stopped, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	res, err := f.e.Run(stopped, task)
	if !errors.Is(err, context.DeadlineExceeded) || len(res.Tracks) != 2 {
		t.Fatalf("a run its caller stopped: %v, tracks %+v; want both tasks dispatched", err, res.Tracks)
	}
	for _, tr := range res.Tracks {
		if tr.State != Failed || !strings.Contains(tr.Reason, "deadline exceeded") {
			t.Errorf("track %s: %s, %q; want failed for the deadline", tr.Task, tr.State, tr.Reason)
		}
	}
}

// TestAFirstBuildThatFailsLetsGoOfTheFirstRound: an Evaluation that stops
// before its first build is taken up, the first round done, ends the build,
// so that the work accepted is organized beside the main line.
func TestAFirstBuildThatFailsLetsGoOfTheFirstRound(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	f.gate.advanceErr = context.Canceled
	if _, err := f.e.Run(ctx, task); !errors.Is(err, context.Canceled) {
		t.Fatalf("a first build that could not be advanced: %v", err)
	}
	if f.gate.ends != 1 || f.gate.state != krunner.BuildEnded || len(f.workers.written) != 1 {
		t.Errorf("ended %d times, the build %s, written %v; want the accepted task written and the build ended", f.gate.ends, f.gate.state, f.workers.written)
	}
}

// TestAnEarlierRunsIDIsRefused: a first build an earlier run of the same ID
// took further is not this run's: the run stops before any task is done.
func TestAnEarlierRunsIDIsRefused(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	f.gate.earlier = &krunner.Build{Evaluation: "eval-1", Tasks: []string{"eval-1-r1-t1"}, State: krunner.BuildReady, Revision: 4, Version: "9"}
	if _, err := f.e.Run(ctx, task); err == nil || !strings.Contains(err.Error(), "new ID") {
		t.Fatalf("an ID an earlier run used: %v", err)
	}
	// The earlier run's build is not this run's to end.
	if len(f.workers.done) != 0 || f.gate.drops != 0 || f.gate.ends != 0 {
		t.Errorf("done %v, dropped %v, ended %d times after refusing", f.workers.done, f.gate.dropped, f.gate.ends)
	}
}

// TestTheSecondRoundReadsWhatTheBuildReleased: the second round asks of the
// semantic layer at the version the first build was released at, not at one
// committed after, which the gate never judged; later rounds read the latest.
func TestTheSecondRoundReadsWhatTheBuildReleased(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, dispatchOne, answer))
	f.agent.asks = func(int) bool { return true }
	v := populate(t, f.e.Knowledge)
	var later runtime.Version
	f.gate.version = fmt.Sprint(v)
	f.gate.onRelease = func() {
		later = submit(t, f.e.Knowledge, "a correction after the build was judged",
			semantic.AddNode{ID: "N7", Domain: "D-pay", Kind: semantic.Fact, Statement: "later", Sources: []semantic.Source{{Work: "W1", Candidate: "c3"}}},
			semantic.CreateIndex{ID: "I1", Domain: "D-pay", Scope: "transaction volume"},
			semantic.RaiseUnresolved{ID: "U1", Index: "I1", Kind: semantic.WeakEvidence, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N7"}}, Note: "raised later"})
	}
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	var read []runtime.Version
	for _, k := range f.asked {
		read = append(read, k.Version)
	}
	// Round 1 at v, round 2 at v as released, round 3 at the latest.
	if len(read) != 3 || read[1] != v || read[2] != later || res.Version != later {
		t.Errorf("versions read %v, answered at %d; want round 2 at %d and round 3 at %d", read, res.Version, v, later)
	}
	// What is handed back is read at the same versions.
	var decides []string
	for _, in := range f.agent.inputs {
		if !strings.Contains(in, "## 验收任务") {
			decides = append(decides, in)
		}
	}
	if len(decides) != 3 || strings.Contains(decides[1], "raised later") || !strings.Contains(decides[2], "raised later") {
		t.Errorf("an item raised after the build was released is told in round 2, or not in round 3")
	}
}

// TestAFirstBuildAnotherRunsIsWaitedFor: a first build another runs is
// waited for until it is released.
func TestAFirstBuildAnotherRunsIsWaitedFor(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	f.gate.running, f.gate.claimed = 1, 1
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.Join(f.log.all(), "\n"), "gate advance"); n != 3 {
		t.Errorf("advanced %d times, want 3: as another built it, as another had claimed it, then released", n)
	}
}

// TestARetryAnotherClaimedIsWaitedFor: a retry another has claimed, the
// build still failed as found, is waited for rather than asked for again at
// once.
func TestARetryAnotherClaimedIsWaitedFor(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	f.gate.release, f.gate.retryTaken = 2, 1
	start := time.Now()
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.Join(f.log.all(), "\n"), "gate retry"); n != 2 || time.Since(start) < buildPoll {
		t.Errorf("retried %d times in %s; want twice, waiting between", n, time.Since(start))
	}
}

// TestTheFirstBuildIsTriedAtMostThreeTimesInAll: the attempts another made
// count: a build whose third attempt failed is not tried again; the
// Evaluation stops, and ends it, once, after its last attempt.
func TestTheFirstBuildIsTriedAtMostThreeTimesInAll(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	f.gate.attempts, f.gate.release = 2, 0
	if _, err := f.e.Run(ctx, task); err == nil || !strings.Contains(err.Error(), "not released") || strings.Contains(err.Error(), "ending the first build") {
		t.Fatalf("a build whose third attempt failed: %v", err)
	}
	if f.gate.attempts != maxBuilds || f.gate.ends != 1 || f.gate.state != krunner.BuildEnded {
		t.Errorf("attempts %d, ended %d times, the build %s; want %d attempts, then ended once", f.gate.attempts, f.gate.ends, f.gate.state, maxBuilds)
	}
	if lines := f.log.all(); lines[len(lines)-1] != "gate ended" {
		t.Errorf("the build was not ended after its last attempt: %v", lines)
	}
}

// TestAnEvaluationAnsweredLeavesItsBuildAlone: an Evaluation that goes on
// to answer, its build released, does not end it.
func TestAnEvaluationAnsweredLeavesItsBuildAlone(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if f.gate.ends != 0 {
		t.Errorf("ended %d times", f.gate.ends)
	}
}

// TestABuildBeingMadeIsNotEnded: the build found being made as the
// Evaluation stops is left to whoever makes it, saying so.
func TestABuildBeingMadeIsNotEnded(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	f.gate.running = 1000 // another builds it, longer than the run waits
	waiting, cancel := context.WithTimeout(ctx, 2*buildPoll+buildPoll/2)
	defer cancel()
	_, err := f.e.Run(waiting, task)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, krunner.ErrBuilding) || f.gate.ends != 1 {
		t.Errorf("stopped while another builds: %v, ended %d times", err, f.gate.ends)
	}
}

// TestTheLastRoundAsksNoWorker: the last round, which dispatches nothing,
// answers whatever the Workers' state.
func TestTheLastRoundAsksNoWorker(t *testing.T) {
	f := newFixture(t, reviewing(nil, answer))
	f.e.Rounds = 1
	f.workers.idleErr = errors.New("the Worker groups cannot be reached")
	if res, err := f.e.Run(ctx, task); err != nil || res.Answer != "NL" {
		t.Errorf("result %+v, %v", res, err)
	}
}

// TestALockLeftByAnAttemptDoesNotReachTheNext: an attempt whose tool server
// stopped holding the lock of its asks leaves the next attempt, a fresh
// collaboration, asks of its own.
func TestALockLeftByAnAttemptDoesNotReachTheNext(t *testing.T) {
	replies := []string{"no decision yet", answer}
	f := newFixture(t, func(_ string, turn int) string { return replies[min(turn, len(replies)-1)] })
	f.agent.asks = func(int) bool { return true }
	populate(t, f.e.Knowledge)
	f.agent.after = func(turn int, tools []harness.Tool) {
		if turn == 0 {
			os.WriteFile(tools[0].Args[1]+".lock", nil, 0o600) // as a server stopped mid-ask leaves it
		}
	}
	res, err := f.e.Run(ctx, task)
	if err != nil || res.Answer != "NL" {
		t.Errorf("result %+v, %v", res, err)
	}
}

// TestARetryHasAsksOfItsOwn: an attempt that used every ask and gave no
// decision that holds leaves the next one, a fresh collaboration, asks of its
// own to read what it answers on.
func TestARetryHasAsksOfItsOwn(t *testing.T) {
	replies := []string{"no decision yet", answer}
	f := newFixture(t, func(_ string, turn int) string { return replies[min(turn, len(replies)-1)] })
	f.e.MaxAsks = 1
	f.agent.asks = func(int) bool { return true }
	populate(t, f.e.Knowledge)
	res, err := f.e.Run(ctx, task)
	if err != nil || res.Answer != "NL" {
		t.Errorf("result %+v, %v", res, err)
	}
}

// TestADispatchSaysWhatItCovers: a task dispatched without its range or its
// measure is refused, saying so.
func TestADispatchSaysWhatItCovers(t *testing.T) {
	noMeasure := `<decision>{"dispatch": [{"subject": "s", "scope": "2023", "measure": " ", "brief": "b", "sources": ["payments"]}], "basis": "b"}</decision>`
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, noMeasure, dispatchOne, answer))
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.agent.inputs[1], "subject、scope、measure 和 brief 都不能为空") {
		t.Errorf("a dispatch without its measure was not refused:\n%s", f.agent.inputs[1])
	}
}

// leaveOpen has the semantic layer of populate leave open items: U1 of
// evidence that does not suffice and U2 of objects in conflict, handed back;
// U3 of an unclassified node, its own to organize; U4 settled; and U5 of a
// conflict with a rule a person set, a person's to judge. It returns the
// version it is left at.
func leaveOpen(t *testing.T, rt *runtime.Runtime) runtime.Version {
	t.Helper()
	populate(t, rt)
	node := []semantic.Subject{{Kind: semantic.KindNode, ID: "N3"}}
	submit(t, rt, "leave open",
		semantic.CreateIndex{ID: "I1", Domain: "D-pay", Scope: "transaction volume"},
		semantic.RaiseUnresolved{ID: "U1", Index: "I1", Kind: semantic.WeakEvidence, Subjects: node, Note: "only one field backs NL"},
		semantic.RaiseUnresolved{ID: "U2", Index: "I1", Kind: semantic.SemanticConflict, Subjects: node, Note: "merchants and payments disagree"},
		semantic.RaiseUnresolved{ID: "U3", Index: "I1", Kind: semantic.UnclassifiedNodes, Subjects: node, Note: "N3 has no concept"},
		semantic.RaiseUnresolved{ID: "U4", Index: "I1", Kind: semantic.WeakEvidence, Subjects: node, Note: "settled already"},
	)
	submit(t, rt, "settle", semantic.SettleUnresolved{ID: "U4", State: semantic.ItemResolved, Basis: "a second field was found"})
	// A rule is a person's, set as a correction.
	var v runtime.Version
	if err := rt.View(ctx, func(r runtime.Reader) (err error) { v, err = r.Version(); return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Correct(ctx, semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}, runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "RULE-1"}},
		runtime.ChangeRequest{Run: "kcp", Key: "rule", Base: v, Reason: "issuers are counted by card", Ops: []semantic.Op{semantic.SetRule{ID: "RULE-1", Statement: "issuers are counted by card", Scope: semantic.RuleScope{Domain: "D-pay"}}}}); err != nil {
		t.Fatal(err)
	}
	return submit(t, rt, "a conflict with the rule", semantic.RaiseUnresolved{ID: "U5", Index: "I1", Kind: semantic.SemanticConflict,
		Subjects: []semantic.Subject{{Kind: semantic.KindRule, ID: "RULE-1"}, {Kind: semantic.KindNode, ID: "N3"}}, Note: "the data count by account"})
}

// TestWhatTheSemanticLayerHandsBackCanBeDispatched: the open items the
// semantic layer hands back, of evidence that does not suffice or objects in
// conflict, are told the space, which may dispatch tasks covering them; the
// record of a task says what it covers.
func TestWhatTheSemanticLayerHandsBackCanBeDispatched(t *testing.T) {
	covering := `<decision>{"dispatch": [{"subject": "issuing country NL", "scope": "all payments", "measure": "count", "brief": "back NL with a second field", "sources": ["payments"], "covers": ["U1"]}], "basis": "U1"}</decision>`
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, covering, answer))
	f.agent.asks = func(int) bool { return true }
	f.gate.version = fmt.Sprint(leaveOpen(t, f.e.Knowledge))
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	first := f.agent.inputs[0]
	for _, want := range []string{"## 语义层交回的补做", "U1（证据不足，关于 node N3）：only one field backs NL", "U2（互相矛盾，关于 node N3）", `"covers"`} {
		if !strings.Contains(first, want) {
			t.Errorf("the space was not told %q:\n%s", want, first)
		}
	}
	for _, not := range []string{"U3", "U4", "U5"} {
		if strings.Contains(first, not) {
			t.Errorf("the space was told %s, not handed back", not)
		}
	}
	if len(res.Tracks) != 1 || !slices.Equal(res.Tracks[0].Covers, []string{"U1"}) {
		t.Fatalf("tracks %+v; want one covering U1", res.Tracks)
	}
	if later := f.agent.inputs[len(f.agent.inputs)-1]; !strings.Contains(later, "补做：U1") {
		t.Errorf("a later round is not told what the task covers:\n%s", later)
	}
}

// TestWhatIsHandedBackTakesAPartOfTheSituation: past about maxHandedBack,
// the items handed back are counted, not listed, and a task may still cover
// one not listed.
func TestWhatIsHandedBackTakesAPartOfTheSituation(t *testing.T) {
	covering := `<decision>{"dispatch": [{"subject": "N3", "scope": "all", "measure": "count", "brief": "back N3", "sources": ["payments"], "covers": ["U-40"]}], "basis": "U-40"}</decision>`
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, covering, answer))
	f.agent.asks = func(int) bool { return true }
	populate(t, f.e.Knowledge)
	ops := []semantic.Op{semantic.CreateIndex{ID: "I1", Domain: "D-pay", Scope: "transaction volume"}}
	for i := 1; i <= 40; i++ {
		ops = append(ops, semantic.RaiseUnresolved{ID: fmt.Sprintf("U-%d", i), Index: "I1", Kind: semantic.WeakEvidence,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N3"}}, Note: strings.Repeat("证据不够", 50)})
	}
	f.gate.version = fmt.Sprint(submit(t, f.e.Knowledge, "many open", ops...))
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	first := f.agent.inputs[0]
	// The section runs from its heading to the next one.
	section := first[strings.Index(first, "## 语义层交回的补做"):]
	section, _, _ = strings.Cut(section[1:], "\n## ")
	listed := strings.Count(first, "（证据不足，关于 node N3）")
	if listed == 0 || listed == 40 || len(section) > 2*maxHandedBack || !strings.Contains(first, fmt.Sprintf("还有 %d 项没有列出", 40-listed)) || !strings.Contains(first, "不算读到知识") {
		t.Errorf("listed %d of 40 items; the situation:\n%s", listed, first)
	}
	if len(res.Tracks) != 1 || !slices.Equal(res.Tracks[0].Covers, []string{"U-40"}) {
		t.Errorf("a task covering an item not listed: %+v", res.Tracks)
	}
}

// TestTheLastRoundIsToldWhatIsHandedBackOnlyToHeed: the last round, which
// dispatches nothing, is told the items handed back as what to heed, not
// as what to dispatch.
func TestTheLastRoundIsToldWhatIsHandedBackOnlyToHeed(t *testing.T) {
	f := newFixture(t, reviewing(nil, answer))
	f.agent.asks = func(int) bool { return true }
	f.e.Rounds = 1
	leaveOpen(t, f.e.Knowledge)
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	in := f.agent.inputs[0]
	if !strings.Contains(in, "U1（证据不足") || !strings.Contains(in, "不能再派题去查") || strings.Contains(in, "covers") {
		t.Errorf("the last round is told to dispatch for what is handed back:\n%s", in)
	}
}

// TestATaskCoversOnlyWhatIsHandedBack: a task covering an item not handed
// back is refused, and the space told why.
func TestATaskCoversOnlyWhatIsHandedBack(t *testing.T) {
	wrong := `<decision>{"dispatch": [{"subject": "N3", "scope": "all", "measure": "count", "brief": "classify N3", "sources": ["payments"], "covers": ["U3"]}], "basis": "U3"}</decision>`
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, wrong, dispatchOne, answer))
	f.agent.asks = func(int) bool { return true }
	f.gate.version = fmt.Sprint(leaveOpen(t, f.e.Knowledge))
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.agent.inputs[1], `covers 里的 "U3" 不是语义层交回的补做事项`) {
		t.Errorf("the retry was not told why:\n%s", f.agent.inputs[1])
	}
}

// TestNothingHandedBackIsToldNothing: with no item handed back, the space
// is told of none.
func TestNothingHandedBackIsToldNothing(t *testing.T) {
	f := newFixture(t, reviewing(nil, answer))
	f.agent.asks = func(int) bool { return true }
	populate(t, f.e.Knowledge)
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	if in := f.agent.inputs[0]; strings.Contains(in, "补做") || strings.Contains(in, "covers") {
		t.Errorf("told of hand-backs there are none of:\n%s", in)
	}
}

// TestWorkOnDataNotGrantedIsReturnedAsItIs: a report whose candidates rest
// on a data source the task was not granted, or on its dictionary, is
// returned, saying why, without the space reviewing it; a document of the
// package, and the dictionary of a source granted, may be rested on.
func TestWorkOnDataNotGrantedIsReturnedAsItIs(t *testing.T) {
	f := newFixture(t, reviewing(func(string) string { return acceptIt }, dispatchOne, answer))
	f.e.Rounds = 2
	task := task
	// A document named as fees, a source not granted, is: its name is not
	// the source's grant.
	task.Package.Documents = []taskpack.Document{{Path: "context/manual.md", Description: "the manual"}, {Path: "context/fees.md", Description: "named so"}}
	task.Package.DataSources = []taskpack.Source{
		{Name: "payments", Kind: "表", Rows: 10, Description: "payments", Dictionary: "context/payments-readme.md"},
		{Name: "fees", Kind: "规则", Rows: 2, Description: "fees", Dictionary: "context/fees-readme.md"},
	}
	fields := []production.Field{
		{Source: "fees", Type: semantic.Database, Name: "rate", Version: "v1"},
		{Source: "context/fees-readme.md", Type: semantic.Document, Name: "rate", Locator: "rate", Version: "v1"},
		{Source: "context/manual.md", Type: semantic.Document, Name: "fraud", Locator: "section 7", Version: "v1"},
	}
	done := 0
	f.workers.report = func(a Assignment) Report {
		r := goodReport(a)
		r.Candidates[0].Fields = append(r.Candidates[0].Fields, fields[min(done, 2)])
		if done == 2 {
			// The dictionary of payments by its path, and by the name the
			// package's tools read it by.
			r.Candidates[0].Fields = append(r.Candidates[0].Fields,
				production.Field{Source: "context/payments-readme.md", Type: semantic.Document, Name: "issuing_country", Locator: "issuing_country", Version: "v1"},
				production.Field{Source: "payments-readme", Type: semantic.Document, Name: "psp_reference", Locator: "psp_reference", Version: "v1"})
		}
		done++
		return r
	}
	var facts []Fact
	f.e.Facts = func(fact Fact) { facts = append(facts, fact) }
	if _, err := f.e.Run(ctx, task); err != nil {
		t.Fatal(err)
	}
	// Returned by the code, without the space, the work came of no
	// collaboration of the space's; accepted, of the review's.
	var verdicts []string
	for _, fact := range facts {
		if fact.Kind == FactReturned || fact.Kind == FactAccepted {
			verdicts = append(verdicts, fmt.Sprintf("%s %q", fact.Kind, fact.Collaboration))
		}
	}
	if want := []string{`returned ""`, `returned ""`, `accepted "eval-1-r1-eval-1-r1-t1-review3-1"`}; !slices.Equal(verdicts, want) {
		t.Errorf("the verdicts told %q, want %q", verdicts, want)
	}
	if len(f.workers.done) != 3 || !strings.Contains(f.workers.done[1].Returns[0], "fees.rate") || !strings.Contains(f.workers.done[2].Returns[1], "context/fees-readme.md") {
		t.Errorf("done: %+v", f.workers.done)
	}
	if len(f.workers.written) != 1 {
		t.Errorf("written %v", f.workers.written)
	}
}

// TestADecisionIsOneObject: a <decision> block holding more than one object
// is refused, saying so, and the space decides again.
func TestADecisionIsOneObject(t *testing.T) {
	f := newFixture(t, reviewing(nil, `<decision>{"answer": "NL", "basis": "b"} {"answer": "BE", "basis": "b"}</decision>`, answer))
	res, err := f.e.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.agent.inputs[1], "只能有一个 JSON 对象") || res.Answer != "NL" {
		t.Errorf("result %+v; the second input:\n%s", res, f.agent.inputs[1])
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
	for _, askers := range [][]string{nil, {"nobody"}} {
		f = newFixture(t, reviewing(nil, answer))
		f.e.Space.Askers = askers
		if _, err := f.e.Run(ctx, task); err == nil {
			t.Errorf("ran with askers %v", askers)
		}
	}
}
