package workers

import (
	"context"
	"errors"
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
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
	"permission"
	"taskagents"
	"workspace/local"
)

var ctx = context.Background()

// agent is the Worker group's one scripted agent: it records what it is
// given and the tools it gets, waits for hold, if set, and replies as reply
// says, told how many runs it made before.
type agent struct {
	mu     sync.Mutex
	inputs []string
	tools  [][]harness.Tool
	hold   chan struct{}
	reply  func(input string, run int) string
}

func (a *agent) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	a.mu.Lock()
	run := len(a.inputs)
	a.inputs = append(a.inputs, string(req.Input))
	a.tools = append(a.tools, req.Tools)
	a.mu.Unlock()
	if a.hold != nil {
		select {
		case <-a.hold:
		case <-ctx.Done():
			return harness.Response{}, ctx.Err()
		}
	}
	return harness.Response{Output: []byte(a.reply(string(req.Input), run))}, nil
}

func (a *agent) runs() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.inputs)
}

func (a *agent) input(i int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inputs[i]
}

var pkg = taskpack.Package{
	TaskType: "支付数据分析",
	DataSources: []taskpack.Source{
		{Name: "payments", Path: "context/payments.csv", Dictionary: "context/payments-readme.md", Description: "the payments"},
		{Name: "fees", Path: "context/fees.json", Description: "the fee rules"},
	},
	Documents: []taskpack.Document{{Path: "context/manual.md", Description: "the manual"}},
	Files: []taskpack.File{
		{Path: "context/payments.csv", SHA256: "aa"},
		{Path: "context/payments-readme.md", SHA256: "bb"},
		{Path: "context/fees.json", SHA256: "cc"},
		{Path: "context/manual.md", SHA256: "dd"},
	},
}

var task = taskagents.Assignment{Task: "eval-1-r1-t1", Subject: "issuing countries", Scope: "all payments", Measure: "count",
	Brief: "count payments by issuing_country", Sources: []string{"payments"}}

const (
	good    = `counted.<report>{"summary": "COUNT(*) by issuing_country over all 138236 rows", "candidates": [{"id": "c1", "kind": "fact", "statement": "NL issues 29622 payments, the most", "fields": [{"source": "payments", "name": "issuing_country", "locator": "GROUP BY issuing_country"}], "proposal": "transaction volume", "uncertainty": "low"}]}</report>`
	ofFees  = `<report>{"summary": "read the fees", "candidates": [{"id": "c1", "kind": "fact", "statement": "a fee", "fields": [{"source": "fees", "name": "rate"}]}]}</report>`
	ofNoLoc = `<report>{"summary": "read the manual", "candidates": [{"id": "c1", "kind": "claim", "statement": "fees are by scheme", "fields": [{"source": "manual", "name": "fees"}]}]}</report>`
	ofDoc   = `<report>{"summary": "read the manual", "candidates": [{"id": "c1", "kind": "claim", "statement": "fees are by scheme", "fields": [{"source": "manual", "name": "fees", "locator": "section 5"}, {"source": "context/payments-readme.md", "name": "issuing_country", "locator": "field list"}]}]}</report>`
)

// fixture is Worker groups on the scripted agent, writing to a real
// Knowledge Runtime.
type fixture struct {
	agent *agent
	rt    *runtime.Runtime
	g     *Groups
}

func newFixture(t *testing.T, reply func(input string, run int) string) *fixture {
	t.Helper()
	f := &fixture{agent: &agent{reply: reply}}
	reg := harness.NewRegistry()
	if err := reg.Register("worker", f.agent); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	f.rt = runtime.New(store)
	t.Cleanup(func() { f.rt.Close() })
	f.g = &Groups{
		Space: Space{
			Assembly: factory.Assembly{
				Workspace: local.Workspace{Root: t.TempDir(), Homes: t.TempDir()},
				Harnesses: reg,
				Policies:  map[string]permission.Policy{"worker": {Files: permission.Grants{{Path: ".", Access: permission.Read}}}},
				Tools:     map[string][]harness.Tool{"worker": {{Name: "taskpack", Command: "taskenv", Args: []string{"dabstep"}}}},
				Style:     collaboration.Messages,
			},
			Entry: "worker",
		},
		Names:   []string{"worker-1", "worker-2"},
		Package: pkg,
		Work:    f.rt,
	}
	return f
}

func replying(replies ...string) func(string, int) string {
	return func(_ string, run int) string { return replies[min(run, len(replies)-1)] }
}

func works(t *testing.T, rt *runtime.Runtime, task string) []*production.Work {
	t.Helper()
	var out []*production.Work
	if err := rt.View(ctx, func(r runtime.Reader) (err error) {
		out, err = r.WorksFor(task)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestATaskIsWorkedOnAndItsWorkWritten: a group is told the task, the data
// sources it may read and the documents, with the package's query interface
// among its tools; its report is the summary and the candidates, each field
// typed and versioned as the package says; accepted, the group writes the
// work to its own place in Knowledge Runtime.
func TestATaskIsWorkedOnAndItsWorkWritten(t *testing.T) {
	f := newFixture(t, replying(good))
	rep, err := f.g.Do(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	in := f.agent.input(0)
	for _, want := range []string{"# 任务 eval-1-r1-t1", "主体：issuing countries", "- payments：the payments", "- manual", "- payments-readme", "<report>"} {
		if !strings.Contains(in, want) {
			t.Errorf("the group was not told %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "fees") {
		t.Errorf("the group was told of a data source the task may not read:\n%s", in)
	}
	if tools := f.agent.tools[0]; len(tools) != 1 || tools[0].Name != "taskpack" {
		t.Errorf("the group's tools %v; want the package's query interface", tools)
	}
	want := production.Candidate{ID: "c1", Kind: semantic.Fact, Statement: "NL issues 29622 payments, the most", Proposal: "transaction volume", Uncertainty: "low",
		Fields: []production.Field{{Source: "payments", Type: semantic.Database, Name: "issuing_country", Locator: "GROUP BY issuing_country", Version: "sha256:aa"}}}
	if rep.Task != task.Task || rep.Worker != "worker-1" || !strings.HasPrefix(rep.Summary, "COUNT(*)") || len(rep.Candidates) != 1 || !slices.EqualFunc(rep.Candidates[0].Fields, want.Fields, func(a, b production.Field) bool { return a == b }) ||
		rep.Candidates[0].Statement != want.Statement || rep.Candidates[0].Kind != want.Kind {
		t.Fatalf("the report %+v", rep)
	}
	if n, _ := f.g.Idle(ctx); n != 2 {
		t.Errorf("idle %d after the task, want 2", n)
	}
	must(t, f.g.Write(ctx, rep, production.Acceptance{Task: task.Task, Worker: "worker-1", By: "task-lead"}))
	w := works(t, f.rt, task.Task)
	if len(w) != 1 || w[0].ID != WorkID(task.Task) || w[0].Worker != "worker-1" || w[0].Accepted.By != "task-lead" || len(w[0].Candidates) != 1 {
		t.Errorf("the work written %+v", w)
	}
}

// TestADocumentIsTypedAsOne: a field of a document, the package's or the
// dictionary of a data source the task may read, by name or by path, is a
// document's, at its file's version.
func TestADocumentIsTypedAsOne(t *testing.T) {
	f := newFixture(t, replying(ofDoc))
	rep, err := f.g.Do(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	fields := rep.Candidates[0].Fields
	if len(fields) != 2 || fields[0].Type != semantic.Document || fields[0].Version != "sha256:dd" || fields[1].Type != semantic.Document || fields[1].Version != "sha256:bb" {
		t.Errorf("the fields %+v", fields)
	}
}

// TestAReportThatDoesNotHoldIsAskedForAgain: a reply with no report, one not
// of the format, one resting on a data source the task may not read, or one
// the Node Contract refuses, is asked for again, saying why; none holding in
// maxAttempts, the task fails, and no report goes to acceptance.
func TestAReportThatDoesNotHoldIsAskedForAgain(t *testing.T) {
	f := newFixture(t, replying("I counted them.", ofFees, good))
	rep, err := f.g.Do(ctx, task)
	if err != nil || len(rep.Candidates) != 1 {
		t.Fatalf("the third reply holding: %+v, %v", rep, err)
	}
	if !strings.Contains(f.agent.input(1), "没有 <report> 块") || !strings.Contains(f.agent.input(2), "fees.rate 的来源不在这道题能用的数据源") {
		t.Errorf("not told why:\n%s\n---\n%s", f.agent.input(1), f.agent.input(2))
	}

	for name, reply := range map[string]string{
		"a document saying not where": ofNoLoc,
		"a field of the format not":   strings.Replace(good, `"summary"`, `"confidence": 1, "summary"`, 1),
		"no candidate":                `<report>{"summary": "nothing found", "candidates": []}</report>`,
		"saying nothing done":         `<report>{"summary": " ", "candidates": [{"id": "c1", "kind": "fact", "statement": "x", "fields": [{"source": "payments", "name": "x"}]}]}</report>`,
		"two objects":                 `<report>{"summary": "x", "candidates": []} {}</report>`,
		"of no kind":                  `<report>{"summary": "x", "candidates": [{"id": "c1", "kind": "opinion", "statement": "x", "fields": [{"source": "payments", "name": "x"}]}]}</report>`,
	} {
		f := newFixture(t, replying(reply))
		if rep, err := f.g.Do(ctx, task); !errors.Is(err, ErrNoReport) || len(rep.Candidates) != 0 || f.agent.runs() != maxAttempts {
			t.Errorf("a report %s: %+v, %v, asked %d times", name, rep, err, f.agent.runs())
		}
	}
}

// TestAReturnedTaskGoesBackToItsGroup: a task returned goes back to the
// group that did it, told why, with what it gave last, to do that one
// again; the group busy, it waits for it, as long as ctx lets it.
func TestAReturnedTaskGoesBackToItsGroup(t *testing.T) {
	f := newFixture(t, replying(good))
	f.g.Names = []string{"worker-1", "worker-2"}
	first, err := f.g.Do(ctx, task)
	must(t, err)
	again := task
	again.Worker, again.Returns = first.Worker, []string{"say the period covered"}
	// The group busy with another task, the task returned waits for it.
	f.agent.hold = make(chan struct{})
	other := task
	other.Task, other.Worker = "eval-1-r1-t2", "worker-1"
	done := make(chan error, 1)
	runs := f.agent.runs()
	go func() { _, err := f.g.Do(ctx, other); done <- err }()
	waitFor(t, func() bool { return f.agent.runs() == runs+1 }) // the other task is being worked on
	waiting, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := f.g.Do(waiting, again); !errors.Is(err, context.DeadlineExceeded) || f.agent.runs() != runs+1 {
		t.Errorf("a task returned to a busy group: %v, %d runs since the other task's; want it waiting, run by none, until ctx is done", err, f.agent.runs()-runs-1)
	}
	close(f.agent.hold)
	must(t, <-done)
	rep, err := f.g.Do(ctx, again)
	must(t, err)
	in := f.agent.input(f.agent.runs() - 1)
	if rep.Worker != "worker-1" || !strings.Contains(in, "第 1 次退回的原因：say the period covered") ||
		!strings.Contains(in, "上一次交回的工作总结：\nCOUNT(*) by issuing_country") || !strings.Contains(in, "NL issues 29622 payments") {
		t.Errorf("the task returned, done by %s, told:\n%s", rep.Worker, in)
	}
	if _, err := f.g.Do(ctx, taskagents.Assignment{Task: "t", Sources: []string{"payments"}, Worker: "worker-9"}); err == nil {
		t.Error("a task returned to no such group")
	}
}

// TestEachGroupWritesOnlyItsOwnWork: a group writes its own work only, as
// the acceptance shows it; another's, or one of no group, is refused.
func TestEachGroupWritesOnlyItsOwnWork(t *testing.T) {
	f := newFixture(t, replying(good))
	rep, err := f.g.Do(ctx, task)
	must(t, err)
	for name, c := range map[string]struct {
		r taskagents.Report
		a production.Acceptance
	}{
		"accepted as another's":      {rep, production.Acceptance{Task: task.Task, Worker: "worker-2", By: "task-lead"}},
		"accepted for another task":  {rep, production.Acceptance{Task: "eval-1-r1-t9", Worker: "worker-1", By: "task-lead"}},
		"of no group":                {taskagents.Report{Task: task.Task, Worker: "worker-9", Candidates: rep.Candidates}, production.Acceptance{Task: task.Task, Worker: "worker-9", By: "task-lead"}},
		"accepted by no Task Agents": {rep, production.Acceptance{Task: task.Task, Worker: "worker-1"}},
	} {
		if err := f.g.Write(ctx, c.r, c.a); err == nil {
			t.Errorf("writing work %s", name)
		}
	}
	if w := works(t, f.rt, task.Task); len(w) != 0 {
		t.Errorf("work written %+v", w)
	}
}

// TestGroupsWorkAtOnce: groups work on their tasks at once, none waiting for
// another; with every group busy, a task waits for one to be free.
func TestGroupsWorkAtOnce(t *testing.T) {
	f := newFixture(t, replying(good))
	f.agent.hold = make(chan struct{})
	var wg sync.WaitGroup
	reps := make([]taskagents.Report, 2)
	for i := range reps {
		a := task
		a.Task = []string{"eval-1-r1-t1", "eval-1-r1-t2"}[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			reps[i], err = f.g.Do(ctx, a)
			if err != nil {
				t.Error(err)
			}
		}()
	}
	// Both are worked on before either is done.
	waitFor(t, func() bool { n, _ := f.g.Idle(ctx); return n == 0 })
	waiting, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	third := task
	third.Task = "eval-1-r1-t3"
	if _, err := f.g.Do(waiting, third); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a third task, every group busy: %v; want it waiting", err)
	}
	close(f.agent.hold)
	wg.Wait()
	if reps[0].Worker == reps[1].Worker {
		t.Errorf("both tasks done by %s", reps[0].Worker)
	}
	// Each writes its own, the other's not waited for.
	must(t, f.g.Write(ctx, reps[1], production.Acceptance{Task: reps[1].Task, Worker: reps[1].Worker, By: "task-lead"}))
	if w := works(t, f.rt, reps[1].Task); len(w) != 1 {
		t.Errorf("the second task's work %+v", w)
	}
}

// TestGroupsNeedTheirParameters: groups with no names, no entry or nowhere
// to write work to, or a task naming no data source, work on nothing.
func TestGroupsNeedTheirParameters(t *testing.T) {
	for name, change := range map[string]func(*Groups, *taskagents.Assignment){
		"no group":       func(g *Groups, _ *taskagents.Assignment) { g.Names = nil },
		"no entry":       func(g *Groups, _ *taskagents.Assignment) { g.Space.Entry = "" },
		"no place":       func(g *Groups, _ *taskagents.Assignment) { g.Work = nil },
		"no data source": func(_ *Groups, a *taskagents.Assignment) { a.Sources = nil },
	} {
		f := newFixture(t, replying(good))
		a := task
		change(f.g, &a)
		if _, err := f.g.Do(ctx, a); err == nil || f.agent.runs() != 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
	}
}
