// Package workers is the Worker groups (blueprint objects 44, 17 and 19): a
// kind of production run group that works on one task Task Agents dispatch
// at a time, with a task package's query interface and compute, and reports
// candidate nodes under the Node Contract; once Task Agents accept the work,
// the group writes it to its own place.
package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"entry/taskpack"
	"factory"
	"knowledge/production"
	"knowledge/semantic"
	"runner"
	"taskagents"
)

// Space is the space of a Worker group, assembled by component management:
// its assembly, with the task package's query interface among its tools, the
// instance a task goes to and the report comes from, how many of its rounds
// run at once, and where its events go.
type Space struct {
	Assembly    factory.Assembly
	Entry       string
	Concurrency int
	// Emit receives the events of every run; nil discards them.
	Emit func(runner.Event)
}

// Writer is the production layer of Knowledge Runtime: a Worker group, as
// caller, writes its work there, once Task Agents accepted it.
type Writer interface {
	WriteWork(ctx context.Context, caller semantic.Caller, work, task string, candidates []production.Candidate, acceptance production.Acceptance) error
}

// Groups are Worker groups of one space, each named, each working on one
// task at a time: those of Names, over the data sources and documents of
// Package, writing their work through Work. They are what Task Agents need
// of Worker groups (taskagents.Workers).
type Groups struct {
	Space   Space
	Names   []string
	Package taskpack.Package
	Work    Writer

	mu   sync.Mutex
	busy map[string]bool
	// freed is closed, and made anew, as a group is freed.
	freed chan struct{}
	// last is the report each group gave last: a task returned to it is
	// worked on from it.
	last map[string]taskagents.Report
}

var _ taskagents.Workers = (*Groups)(nil)

// maxAttempts is how many times a group is asked for a report that holds,
// told each time why the last did not.
const maxAttempts = 3

// ErrNoReport is wrapped by the error of a task a group gave no report that
// holds for, in maxAttempts.
var ErrNoReport = errors.New("workers: no report that holds")

// Idle says how many of the groups work on no task now.
func (g *Groups) Idle(context.Context) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, name := range g.Names {
		if !g.busy[name] {
			n++
		}
	}
	return n, nil
}

// Do has a group work on a alone, and returns its report, checked: the group
// a was returned by, as soon as it is free, or any free one, as soon as one
// is, as long as ctx lets it. A report that does not hold is asked for again,
// saying why, up to maxAttempts; none holding, it fails with an error that
// wraps ErrNoReport, and no report goes to acceptance.
func (g *Groups) Do(ctx context.Context, a taskagents.Assignment) (taskagents.Report, error) {
	switch {
	case len(g.Names) == 0 || g.Space.Entry == "" || g.Work == nil:
		return taskagents.Report{}, errors.New("workers: Names, Space.Entry and Work are required")
	case a.Task == "" || len(a.Sources) == 0:
		return taskagents.Report{}, errors.New("workers: a task names itself and the data sources it may read")
	}
	name, err := g.take(ctx, a.Worker)
	if err != nil {
		return taskagents.Report{}, err
	}
	defer g.free(name)
	u, err := factory.Build(g.Space.Assembly)
	if err != nil {
		return taskagents.Report{}, fmt.Errorf("workers: %w", err)
	}
	emit := g.Space.Emit
	if emit == nil {
		emit = func(runner.Event) {}
	}
	g.mu.Lock()
	last, returned := g.last[name]
	g.mu.Unlock()
	input := g.input(a, last, returned && last.Task == a.Task && len(a.Returns) > 0)
	prompt := input
	for attempt := 1; ; attempt++ {
		id := fmt.Sprintf("%s-%s-r%d-%d", name, a.Task, len(a.Returns), attempt)
		reply, err := runner.Collaborate(ctx, u, id, g.Space.Entry, prompt, runner.Options{Concurrency: g.Space.Concurrency}, emit)
		if err != nil {
			return taskagents.Report{}, fmt.Errorf("workers: %s on task %s: %w", name, a.Task, err)
		}
		rep, err := g.report(a, name, reply)
		if err == nil {
			rep.Collaboration = id
			g.mu.Lock()
			if g.last == nil {
				g.last = map[string]taskagents.Report{}
			}
			g.last[name] = rep
			g.mu.Unlock()
			return rep, nil
		}
		if attempt == maxAttempts {
			return taskagents.Report{}, fmt.Errorf("%w: %s on task %s, in %d attempts: %v", ErrNoReport, name, a.Task, maxAttempts, err)
		}
		prompt = input + "\n\n## 上一次交回的结果不能采用\n" + err.Error() + "\n请改正后重新交回完整的结果。"
	}
}

// Write has the group that made r write its work, which acceptance shows
// Task Agents accepted, to its own place, as that group: Knowledge Runtime
// writes no work the acceptance is not of, so one group writes no other's.
func (g *Groups) Write(ctx context.Context, r taskagents.Report, acceptance production.Acceptance) error {
	switch {
	case g.Work == nil:
		return errors.New("workers: Work is required")
	case !slices.Contains(g.Names, r.Worker):
		return fmt.Errorf("workers: %q is none of the groups", r.Worker)
	}
	caller := semantic.Caller{Role: semantic.RoleWorker, Name: r.Worker}
	if err := g.Work.WriteWork(ctx, caller, WorkID(r.Task), r.Task, r.Candidates, acceptance); err != nil {
		return fmt.Errorf("workers: %s writing task %s's work: %w", r.Worker, r.Task, err)
	}
	return nil
}

// WorkID is the ID of the work of a task: one is written for each task, once
// accepted.
func WorkID(task string) string { return "work-" + task }

// take takes the group named, as soon as it is free, or, none named, any
// free one, as soon as one is.
func (g *Groups) take(ctx context.Context, name string) (string, error) {
	if name != "" && !slices.Contains(g.Names, name) {
		return "", fmt.Errorf("workers: %q is none of the groups", name)
	}
	for {
		g.mu.Lock()
		if g.busy == nil {
			g.busy = map[string]bool{}
		}
		if g.freed == nil {
			g.freed = make(chan struct{})
		}
		for _, n := range g.Names {
			if (name == "" || n == name) && !g.busy[n] {
				g.busy[n] = true
				g.mu.Unlock()
				return n, nil
			}
		}
		freed := g.freed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("workers: waiting for a free group: %w", context.Cause(ctx))
		case <-freed:
		}
	}
}

func (g *Groups) free(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.busy[name] = false
	close(g.freed)
	g.freed = make(chan struct{})
}

// input is what a group is told of a: the task, the data sources and
// documents it may read, and, returned, why, with the report it gave last.
func (g *Groups) input(a taskagents.Assignment, last taskagents.Report, returned bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 任务 %s\n主体：%s\n范围：%s\n口径：%s\n要查什么：%s\n", a.Task, a.Subject, a.Scope, a.Measure, a.Brief)
	b.WriteString("\n## 能用的数据源（用任务包的查询工具在数据所在处计算）\n")
	for _, s := range g.Package.DataSources {
		if slices.Contains(a.Sources, s.Name) {
			fmt.Fprintf(&b, "- %s：%s\n", s.Name, s.Description)
		}
	}
	if docs := g.documents(a); len(docs) > 0 {
		b.WriteString("\n## 能读的文档（字段的来源写路径）\n")
		for _, d := range docs {
			fmt.Fprintf(&b, "- %s\n", d)
		}
	}
	if len(a.Returns) > 0 {
		b.WriteString("\n## 被退回了\n只补做这一份：补上缺的部分，交回完整的结果。\n")
		for i, why := range a.Returns {
			fmt.Fprintf(&b, "第 %d 次退回的原因：%s\n", i+1, why)
		}
		if returned {
			// As the format says, what the code fills in left out: one
			// copying it reports as asked.
			data, _ := json.Marshal(reportOf(last))
			fmt.Fprintf(&b, "\n上一次交回的结果：\n<report>%s</report>\n", data)
		}
	}
	b.WriteString("\n## 交回\n" + reportFormat)
	return b.String()
}

const reportFormat = `在回复的最后写一个 <report> 块，里面是一个 JSON 对象：
<report>{"summary": "执行了哪些查询、覆盖了哪些记录和期间、没覆盖什么、结果是什么", "candidates": [{"id": "c1", "kind": "fact", "statement": "一句完整的陈述，带上数值", "fields": [{"source": "数据源，或文档的路径", "name": "字段，文档写章节", "locator": "怎么定位到的，比如查询条件；文档必须写"}], "proposal": "初始分类提案", "uncertainty": "不确定性"}]}</report>
kind 只能是 fact、entity 或 claim；每个候选节点至少依据一个字段，同一个字段在一个候选节点里只写一次；字段只能来自上面列出的数据源和文档。
`

// namesSource reports whether a data source of the package is named name.
func (g *Groups) namesSource(name string) bool {
	return slices.ContainsFunc(g.Package.DataSources, func(s taskpack.Source) bool { return s.Name == name })
}

// reported is a report as a group gives it, in the format it is told.
type reported struct {
	Summary    string              `json:"summary"`
	Candidates []reportedCandidate `json:"candidates"`
}

type reportedCandidate struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Statement   string          `json:"statement"`
	Fields      []reportedField `json:"fields"`
	Proposal    string          `json:"proposal,omitempty"`
	Uncertainty string          `json:"uncertainty,omitempty"`
}

type reportedField struct {
	Source  string `json:"source"`
	Name    string `json:"name"`
	Locator string `json:"locator,omitempty"`
}

// reportOf is r as a group gives it: what the code fills in, the fields'
// types and versions, left out.
func reportOf(r taskagents.Report) reported {
	out := reported{Summary: r.Summary}
	for _, c := range r.Candidates {
		rc := reportedCandidate{ID: c.ID, Kind: string(c.Kind), Statement: c.Statement, Proposal: c.Proposal, Uncertainty: c.Uncertainty}
		for _, f := range c.Fields {
			rc.Fields = append(rc.Fields, reportedField{Source: f.Source, Name: f.Name, Locator: f.Locator})
		}
		out.Candidates = append(out.Candidates, rc)
	}
	return out
}

// documents are the paths of the documents a may rest on: the package's,
// and the dictionaries of the data sources it may read.
func (g *Groups) documents(a taskagents.Assignment) []string {
	var docs []string
	for _, d := range g.Package.Documents {
		docs = append(docs, d.Path)
	}
	for _, s := range g.Package.DataSources {
		if s.Dictionary != "" && slices.Contains(a.Sources, s.Name) && !slices.Contains(docs, s.Dictionary) {
			docs = append(docs, s.Dictionary)
		}
	}
	return docs
}

// report reads the report in reply, of the group named on a, and checks it
// holds: one JSON object of what the format says, saying what was done, its
// candidates under the Node Contract, resting on the data sources a may read
// and the documents, each field typed and versioned as the package says.
func (g *Groups) report(a taskagents.Assignment, name, reply string) (taskagents.Report, error) {
	const open, closing = "<report>", "</report>"
	start := strings.LastIndex(reply, open)
	if start < 0 {
		return taskagents.Report{}, errors.New("回复里没有 <report> 块")
	}
	body, _, ok := strings.Cut(reply[start+len(open):], closing)
	if !ok {
		return taskagents.Report{}, errors.New("<report> 块没有以 </report> 结束")
	}
	var out reported
	dec := json.NewDecoder(bytes.NewReader([]byte(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return taskagents.Report{}, fmt.Errorf("<report> 块里不是要求的 JSON：%w", err)
	}
	var more json.RawMessage
	if err := dec.Decode(&more); err != io.EOF {
		return taskagents.Report{}, errors.New("<report> 块里只能有一个 JSON 对象，后面不能再有别的内容")
	}
	if strings.TrimSpace(out.Summary) == "" {
		return taskagents.Report{}, errors.New("summary 不能为空：写明执行了哪些查询、覆盖了什么、没覆盖什么、结果是什么")
	}
	rep := taskagents.Report{Task: a.Task, Worker: name, Summary: strings.TrimSpace(out.Summary)}
	for _, c := range out.Candidates {
		cand := production.Candidate{ID: c.ID, Kind: semantic.NodeKind(strings.ToLower(c.Kind)), Statement: c.Statement, Proposal: c.Proposal, Uncertainty: c.Uncertainty}
		for _, f := range c.Fields {
			field, err := g.field(a, f.Source, f.Name, f.Locator)
			if err != nil {
				return taskagents.Report{}, fmt.Errorf("候选节点 %s：%w", c.ID, err)
			}
			cand.Fields = append(cand.Fields, field)
		}
		rep.Candidates = append(rep.Candidates, cand)
	}
	if err := production.Check(rep.Candidates); err != nil {
		return taskagents.Report{}, fmt.Errorf("候选节点不符合 Node Contract：%w", err)
	}
	return rep, nil
}

// field is the field named of source, as a rests on it: a data source a may
// read is a database, a document, named by its path, or by its name if no
// data source is named so, a document named by its path; either at the
// version of its file in the package.
func (g *Groups) field(a taskagents.Assignment, source, name, locator string) (production.Field, error) {
	f := production.Field{Source: source, Name: name, Locator: locator}
	path := ""
	docs := g.documents(a)
	if i := slices.IndexFunc(g.Package.DataSources, func(s taskpack.Source) bool { return s.Name == source }); i >= 0 && slices.Contains(a.Sources, source) {
		f.Type, path = semantic.Database, g.Package.DataSources[i].Path
	} else if i := slices.IndexFunc(docs, func(d string) bool {
		return d == source || taskpack.DocumentName(d) == source && !g.namesSource(source)
	}); i >= 0 {
		f.Type, path = semantic.Document, docs[i]
		f.Source = path
	} else {
		return f, fmt.Errorf("字段 %s.%s 的来源不在这道题能用的数据源（%s）和文档里", source, name, strings.Join(a.Sources, "、"))
	}
	i := slices.IndexFunc(g.Package.Files, func(file taskpack.File) bool { return file.Path == path })
	if i < 0 || g.Package.Files[i].SHA256 == "" {
		return f, fmt.Errorf("任务包没有给出 %s 的指纹，说不出字段 %s.%s 的来源版本", path, source, name)
	}
	f.Version = "sha256:" + g.Package.Files[i].SHA256
	return f, nil
}
