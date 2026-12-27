// Package taskagents is Task Agents (blueprint object 48): the space of
// agents that work on a task of an Evaluation. They ask of the semantic layer
// Knowledge Runtime keeps (relation 55), answer from it what it answers, and
// dispatch to the Worker groups what it does not, one task a Worker, no more
// than are idle; they accept or return each Worker's work as it comes back,
// and only accepted work is written. The second round waits for the first
// build of the semantic layer, through Knowledge Runner's gate (#9).
//
// What is judgement is the agents': what to ask, whether what is known
// answers the question, what to dispatch, whether a Worker did enough. What
// must hold is this package's: each decision comes back in a set form and is
// checked before anything is done on it; no more tasks are dispatched than
// Workers are idle, no more asks made than a decision may, no source used the
// task was not granted; the second round does not start before the first
// build is released; work is written only once accepted.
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
	"time"

	"entry/taskpack"
	"factory"
	"harness"
	"knowledge/production"
	krunner "knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
	"runner"
)

// Task is what an Evaluation works on: a task package, the question its
// instruction asks, and the data sources of it the Workers may read.
type Task struct {
	Package taskpack.Package
	Sources []string
}

// Workers is what Task Agents need of the Worker groups (#38).
type Workers interface {
	// Idle says how many Worker groups are idle now.
	Idle(ctx context.Context) (int, error)
	// Do has a Worker group do the assignment alone, and returns its report.
	Do(ctx context.Context, a Assignment) (Report, error)
	// Write has the Worker group that made the report write its work, which
	// acceptance shows Task Agents accepted, to its own place.
	Write(ctx context.Context, r Report, acceptance production.Acceptance) error
}

// Assignment is a task dispatched to a Worker group: what to find, about
// what, over what range, by what measure, from which data sources. One
// returned comes back with why, every time, and to the group that did it.
type Assignment struct {
	Task    string
	Subject string
	Scope   string
	Measure string
	Brief   string
	Sources []string
	Returns []string
	Worker  string
}

// Report is a Worker group's work on a task: what it did and found, in words
// (the queries, what they covered, what they did not, what came of them), and
// its candidates under the Node Contract.
type Report struct {
	Task       string
	Worker     string
	Summary    string
	Candidates []production.Candidate
	// Collaboration is the ID of the Worker group's collaboration whose
	// reply the report is, "" if the group does not say.
	Collaboration string
}

// Gate is Knowledge Runner's gate of the first build (#9).
type Gate interface {
	Dispatched(ctx context.Context, evaluation string, tasks []string) (krunner.Build, error)
	Dropped(ctx context.Context, evaluation string, tasks ...string) (krunner.Build, error)
	Advance(ctx context.Context, evaluation string) (krunner.Build, error)
	Retry(ctx context.Context, b krunner.Build, most int) (krunner.Build, error)
	Ended(ctx context.Context, evaluation string) (krunner.Build, error)
}

// Space is the space of Task Agents, assembled by component management: its
// assembly, the instance a turn's input goes to and its answer comes from,
// and the instances that ask of the semantic layer, which get the knowledge
// tool.
type Space struct {
	Assembly    factory.Assembly
	Entry       string
	Askers      []string
	Concurrency int
	// Emit receives the events of every turn; nil discards them.
	Emit func(runner.Event)
}

// Evaluation is Task Agents working on one task, with their required
// parameters (relations 10 to 14).
type Evaluation struct {
	// ID names the Evaluation: one Run's, its first build's, and its tasks'
	// prefix. Each Run takes a new one.
	ID    string
	Space Space
	// Workers are the Worker groups that may be dispatched to.
	Workers Workers
	// MaxAsks is the most asks one decision may make of the semantic layer.
	MaxAsks int
	// TaskType is the type of task the space is assembled for; a task of
	// another is refused.
	TaskType string
	// Memory is what an earlier Evaluation left, when it is inherited; nil
	// starts afresh.
	Memory *Memory
	// Knowledge is the Knowledge Runtime whose semantic layer is asked of,
	// and KnowledgeTool the tool its asks go through, serving k (see
	// ServeKnowledge).
	Knowledge     *runtime.Runtime
	KnowledgeTool func(k Knowledge) harness.Tool
	Gate          Gate
	// Rounds is the most rounds the Evaluation takes: in the last, the
	// space answers.
	Rounds int
	// Facts is told what Task Agents do as they do it; nil tells no one.
	Facts func(Fact)
}

// maxReturns is how many times one task may be returned: after that it is
// accepted or dropped.
const maxReturns = 2

// maxAttempts is how many times a turn is taken for a decision that holds.
const maxAttempts = 3

// maxBuilds is how many times the first build is tried before the
// Evaluation gives up on the second round.
const maxBuilds = 3

// Run works on task until the space answers it, and returns the answer with
// what the Evaluation went through.
func (e *Evaluation) Run(ctx context.Context, task Task) (Result, error) {
	switch {
	case e.ID == "" || e.Space.Entry == "" || e.Workers == nil || e.Knowledge == nil || e.KnowledgeTool == nil || e.Gate == nil:
		return Result{}, errors.New("taskagents: ID, Space.Entry, Workers, Knowledge, KnowledgeTool and Gate are required")
	case e.MaxAsks <= 0 || e.Rounds <= 0:
		return Result{}, errors.New("taskagents: MaxAsks and Rounds must be above 0")
	case len(e.Space.Askers) == 0 || e.Space.Assembly.Harnesses == nil:
		return Result{}, errors.New("taskagents: the space names no asker to ask of the semantic layer")
	case task.Package.TaskType != e.TaskType:
		return Result{}, fmt.Errorf("taskagents: the space is assembled for tasks of type %q, not %q", e.TaskType, task.Package.TaskType)
	case len(task.Sources) == 0:
		return Result{}, errors.New("taskagents: the task is granted no data source")
	}
	for _, asker := range e.Space.Askers {
		if _, ok := e.Space.Assembly.Harnesses.Get(asker); !ok {
			return Result{}, fmt.Errorf("taskagents: asker %q is no instance of the space", asker)
		}
	}
	dir, err := os.MkdirTemp("", "taskagents-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	r := &run{e: e, task: task, dir: dir}
	for r.round = 1; ; r.round++ {
		if r.round == 2 {
			if err := r.firstBuild(ctx); err != nil {
				return r.result, r.stop(ctx, err)
			}
		}
		d, err := r.decide(ctx)
		if err != nil {
			return r.result, err
		}
		if d.Answer != "" {
			r.result.Answer, r.result.Basis, r.result.Rounds = d.Answer, d.Basis, r.round
			return r.result, nil
		}
		if err := r.dispatch(ctx, d.Dispatch); err != nil {
			if r.round == 1 {
				err = r.stop(ctx, err)
			}
			return r.result, err
		}
	}
}

// stop ends the Evaluation, with err, before the first build is released.
// The Evaluation is over, each Run being of an ID of its own, and Task
// Agents say so: the first build is ended, never to be tried again, and the
// first round's work accepted is organized beside the main line. It does so
// however ctx ended. A Run that dispatched no first round, or was refused
// one, has no build of its own to end.
func (r *run) stop(ctx context.Context, err error) error {
	if !slices.ContainsFunc(r.tracks(), func(t Track) bool { return t.Round == 1 }) {
		return err
	}
	if _, end := r.e.Gate.Ended(context.WithoutCancel(ctx), r.e.ID); end != nil {
		err = errors.Join(err, fmt.Errorf("taskagents: ending the first build: %w", end))
	}
	return err
}

// run is the state of an Evaluation's Run.
type run struct {
	e     *Evaluation
	task  Task
	dir   string
	round int
	// released is the semantic version the first build was released at,
	// the second round's to read; InitialVersion while there is none.
	released runtime.Version

	mu     sync.Mutex // the result's tracks, while tasks are worked on at once
	result Result
	facts  sync.Mutex // the facts told, one at a time
	// decisions are the space's decisions so far, as it is told them.
	decisions []string
}

// firstBuild has the gate build the semantic layer from the first round's
// accepted work, which it was told of as the round was dispatched, and waits
// until it is released, as long as ctx lets it; a build that failed is tried
// again, up to maxBuilds attempts in all.
func (r *run) firstBuild(ctx context.Context) error {
	if !slices.ContainsFunc(r.result.Tracks, func(t Track) bool { return t.Round == 1 && t.State == Accepted }) {
		return nil // nothing to build from: the second round asks of what is there
	}
	r.tell(Fact{Kind: FactBuilding})
	b, err := r.e.Gate.Advance(ctx, r.e.ID)
	for err == nil {
		switch {
		// Another builds it, or has claimed it and is yet to keep it
		// building: a build still waiting for work says which. It is waited
		// for.
		case b.State == krunner.BuildRunning, b.State == krunner.BuildWaiting && len(b.Problems) == 0:
			select {
			case <-ctx.Done():
				return fmt.Errorf("taskagents: waiting for the first build: %w", context.Cause(ctx))
			case <-time.After(buildPoll):
			}
			b, err = r.e.Gate.Advance(ctx, r.e.ID)
			continue
		// The attempts made, by whoever made them, as the gate kept them:
		// it tries the build again only as found, and within the most. As
		// found still, another has claimed the attempt: it is waited for.
		case b.State == krunner.BuildFailed && b.Attempt < maxBuilds:
			seen := b
			if b, err = r.e.Gate.Retry(ctx, b, maxBuilds); err == nil && b.Revision == seen.Revision {
				select {
				case <-ctx.Done():
					return fmt.Errorf("taskagents: waiting for the first build: %w", context.Cause(ctx))
				case <-time.After(buildPoll):
				}
			}
			continue
		}
		break
	}
	if err != nil {
		return fmt.Errorf("taskagents: first build: %w", err)
	}
	if !b.Released() {
		return fmt.Errorf("taskagents: the first build is %s, not released: %v", b.State, b.Problems)
	}
	v, err := strconv.ParseInt(b.Version, 10, 64)
	if err != nil {
		return fmt.Errorf("taskagents: the first build was released at %q, no semantic version", b.Version)
	}
	r.released = runtime.Version(v)
	r.tell(Fact{Kind: FactBuilt, Detail: b.Version})
	return nil
}

// buildPoll is how often a first build another runs is looked at again.
const buildPoll = time.Second

// decide has the space decide whether to answer or what to dispatch: at the
// version the first build was released at in the second round, at the
// latest version otherwise.
func (r *run) decide(ctx context.Context) (decision, error) {
	version, err := r.latest(ctx)
	if err != nil {
		return decision{}, err
	}
	if r.round == 2 && r.released != runtime.InitialVersion {
		version = r.released
	}
	// The last round dispatches nothing: the Workers are not asked.
	idle := 0
	if r.round < r.e.Rounds {
		if idle, err = r.e.Workers.Idle(ctx); err != nil {
			return decision{}, err
		}
	}
	handed, err := r.handedBack(ctx, version)
	if err != nil {
		return decision{}, err
	}
	s := situation{run: r, version: version, handed: handed, idle: idle}
	// Each attempt is a fresh collaboration, which does not see what an
	// earlier one read: it has asks of its own, counted apart, so that what
	// one left, such as a lock, does not reach the next.
	reads := func(attempt int) string { return filepath.Join(r.dir, fmt.Sprintf("reads-%d-%d", r.round, attempt)) }
	tools := func(attempt int) map[string][]harness.Tool {
		if version == runtime.InitialVersion {
			return nil
		}
		usage := filepath.Join(r.dir, fmt.Sprintf("asks-%d-%d", r.round, attempt))
		tool := r.e.KnowledgeTool(Knowledge{Runtime: r.e.Knowledge, Version: version, MaxAsks: r.e.MaxAsks, Usage: usage, Reads: reads(attempt)})
		out := map[string][]harness.Tool{}
		for _, asker := range r.e.Space.Askers {
			out[asker] = []harness.Tool{tool}
		}
		return out
	}
	var d decision
	by, err := r.turn(ctx, fmt.Sprintf("r%d-decide", r.round), s.decide(), tools, func(reply string, attempt int) error {
		if version != runtime.InitialVersion {
			s.reads = reads(attempt)
		}
		var err error
		d, err = s.decision(reply)
		return err
	})
	if err != nil {
		return decision{}, err
	}
	if d.Answer != "" {
		r.result.Version = version
	}
	r.decisions = append(r.decisions, d.summary(r.round, version))
	r.tell(Fact{Kind: FactDecided, Collaboration: by, Detail: d.summary(r.round, version)})
	return d, nil
}

// handedBack are the items the semantic layer hands back at version.
func (r *run) handedBack(ctx context.Context, version runtime.Version) ([]*semantic.Unresolved, error) {
	if version == runtime.InitialVersion {
		return nil, nil
	}
	var out []*semantic.Unresolved
	err := r.e.Knowledge.At(ctx, version, func(snap runtime.Snapshot) (err error) {
		out, err = handedBack(snap)
		return err
	})
	return out, err
}

// latest is the latest committed version of the semantic layer.
func (r *run) latest(ctx context.Context) (runtime.Version, error) {
	var v runtime.Version
	err := r.e.Knowledge.View(ctx, func(rd runtime.Reader) (err error) {
		v, err = rd.Version()
		return err
	})
	return v, err
}

// turn has the space take a turn on input, the askers of each attempt given
// what tools, if set, says, until its reply holds a decision accept takes:
// told why one did not, it tries again, up to maxAttempts. It returns the ID
// of the collaboration whose reply held.
func (r *run) turn(ctx context.Context, name, input string, tools func(attempt int) map[string][]harness.Tool, accept func(reply string, attempt int) error) (string, error) {
	emit := r.e.Space.Emit
	if emit == nil {
		emit = func(runner.Event) {}
	}
	prompt := input
	for attempt := 1; ; attempt++ {
		a := r.e.Space.Assembly
		if tools != nil {
			if extra := tools(attempt); len(extra) > 0 {
				merged := map[string][]harness.Tool{}
				for k, v := range a.Tools {
					merged[k] = v
				}
				for k, v := range extra {
					merged[k] = append(slices.Clip(merged[k]), v...)
				}
				a.Tools = merged
			}
		}
		u, err := factory.Build(a)
		if err != nil {
			return "", fmt.Errorf("taskagents: %w", err)
		}
		id := fmt.Sprintf("%s-%s-%d", r.e.ID, name, attempt)
		reply, err := runner.Collaborate(ctx, u, id, r.e.Space.Entry, prompt, runner.Options{Concurrency: r.e.Space.Concurrency}, emit)
		if err != nil {
			return "", fmt.Errorf("taskagents: %s: %w", name, err)
		}
		err = accept(reply, attempt)
		if err == nil {
			return id, nil
		}
		if attempt == maxAttempts {
			return "", fmt.Errorf("taskagents: %s: no decision that holds in %d attempts: %w", name, maxAttempts, err)
		}
		prompt = input + "\n\n## 上一次的决定不能采用\n" + err.Error() + "\n请改正后重新给出决定。"
	}
}

// dispatch hands the tasks to Worker groups at once, one a group, and has
// each report reviewed as it comes back, until every task is accepted or
// dropped. A task that fails stops the others, and the round fails with it.
func (r *run) dispatch(ctx context.Context, tasks []dispatched) error {
	var (
		wg       sync.WaitGroup
		review   sync.Mutex // the space reviews one report at a time
		mu       sync.Mutex // the first task that failed, and whether its failure stopped the round
		failed   = -1
		stopping bool
		errs     = make([]error, len(tasks))
		ids      = make([]string, len(tasks))
	)
	working, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	for i := range tasks {
		ids[i] = fmt.Sprintf("%s-r%d-t%d", r.e.ID, r.round, i+1)
	}
	// The first round's tasks are the first build's, before any of their
	// work is written: organizing beside the main line leaves them to it.
	if r.round == 1 {
		b, err := r.e.Gate.Dispatched(ctx, r.e.ID, ids)
		if err != nil {
			return fmt.Errorf("taskagents: first round: %w", err)
		}
		// A build the gate made before, and took further, is another Run's
		// of the same ID: its work is not this one's.
		if b.Revision != 1 {
			return fmt.Errorf("taskagents: first round: %s has a first build of an earlier run, %s at revision %d: each Run takes a new ID", r.e.ID, b.State, b.Revision)
		}
	}
	for i, d := range tasks {
		id := ids[i]
		r.track(Track{Task: id, Round: r.round, Subject: d.Subject, Scope: d.Scope, Measure: d.Measure, Brief: d.Brief, Sources: d.Sources, Covers: d.Covers, State: Dispatched})
		r.tell(Fact{Kind: FactDispatched, Task: id})
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := Assignment{Task: id, Subject: d.Subject, Scope: d.Scope, Measure: d.Measure, Brief: d.Brief, Sources: d.Sources}
			err := r.work(working, a, &review)
			if err == nil {
				return
			}
			mu.Lock()
			if failed < 0 {
				// The round stops for the failure unless the caller stopped
				// it first: the cause that took effect says which.
				f := &failure{err}
				stop(f)
				failed, stopping = i, context.Cause(working) == error(f)
			}
			first, byFailure := ids[failed], stopping
			mu.Unlock()
			// Stopped by the round stopping for another task's failure, it
			// fails for that task; else for what it failed with.
			var stopped *failure
			if first != id && byFailure && (errors.Is(err, context.Canceled) || errors.As(err, &stopped)) {
				reason := fmt.Sprintf("stopped as task %s failed", first)
				r.update(id, func(t *Track) { t.State, t.Reason = Failed, reason })
				r.tell(Fact{Kind: FactFailed, Task: id, Detail: reason})
				return
			}
			errs[i] = err
			r.update(id, func(t *Track) { t.State, t.Reason = Failed, err.Error() })
			r.tell(Fact{Kind: FactFailed, Task: id, Detail: err.Error()})
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// failure is what a round is stopped with as one of its tasks fails.
type failure struct{ err error }

func (f *failure) Error() string { return f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

// work has a Worker group do a and the space review each report, returning
// it until it is accepted, and written, or dropped.
func (r *run) work(ctx context.Context, a Assignment, review *sync.Mutex) error {
	for {
		rep, err := r.e.Workers.Do(ctx, a)
		if err != nil {
			return fmt.Errorf("taskagents: task %s: %w", a.Task, err)
		}
		rep.Task, a.Worker = a.Task, rep.Worker
		r.update(a.Task, func(t *Track) { t.Worker, t.Summary = rep.Worker, rep.Summary })
		r.tell(Fact{Kind: FactReported, Task: a.Task, Worker: rep.Worker, Collaboration: rep.Collaboration, Detail: rep.Summary})
		// Work the Node Contract refuses, or that rests on data the task was
		// not granted, is returned as it is, without the space.
		v, err := r.check(a, rep)
		if err == nil {
			review.Lock()
			v, err = r.review(ctx, a, rep)
			review.Unlock()
			if err != nil {
				return err
			}
		}
		switch v.Verdict {
		case accept:
			acceptance := production.Acceptance{Task: a.Task, Worker: rep.Worker, By: r.e.Space.Entry}
			if err := r.e.Workers.Write(ctx, rep, acceptance); err != nil {
				return fmt.Errorf("taskagents: writing task %s's work: %w", a.Task, err)
			}
			r.update(a.Task, func(t *Track) { t.State, t.Reason = Accepted, v.Reason })
			r.tell(Fact{Kind: FactAccepted, Task: a.Task, Worker: rep.Worker, Collaboration: v.By, Detail: v.Reason})
			return nil
		case drop:
			if r.round == 1 {
				if _, err := r.e.Gate.Dropped(ctx, r.e.ID, a.Task); err != nil {
					return fmt.Errorf("taskagents: dropping task %s from the first build: %w", a.Task, err)
				}
			}
			r.update(a.Task, func(t *Track) { t.State, t.Reason = Dropped, v.Reason })
			r.tell(Fact{Kind: FactDropped, Task: a.Task, Worker: rep.Worker, Collaboration: v.By, Detail: v.Reason})
			return nil
		}
		a.Returns = append(a.Returns, v.Reason)
		r.update(a.Task, func(t *Track) { t.State, t.Returns = Returned, slices.Clone(a.Returns) })
		r.tell(Fact{Kind: FactReturned, Task: a.Task, Worker: rep.Worker, Collaboration: v.By, Detail: v.Reason})
	}
}

// check returns a report its candidates the Node Contract refuses, or that
// rests on data the assignment was not granted, saying why, if it may still
// be returned; else it drops it.
func (r *run) check(a Assignment, rep Report) (verdict, error) {
	at := semantic.Stamp{By: semantic.Caller{Role: semantic.RoleWorker, Name: rep.Worker}}
	acceptance := production.Acceptance{Task: rep.Task, Worker: rep.Worker, By: r.e.Space.Entry}
	_, err := production.NewWork(rep.Task, rep.Task, rep.Candidates, acceptance, at)
	if err == nil {
		err = r.granted(a, rep)
	}
	if err == nil {
		return verdict{}, nil
	}
	reason := "工作总结里的候选节点不能写入：" + err.Error()
	if r.returns(rep.Task) >= maxReturns {
		return verdict{Verdict: drop, Reason: reason}, errors.New(reason)
	}
	return verdict{Verdict: give, Reason: reason}, errors.New(reason)
}

// granted fails unless every field rep's candidates rest on is, as its type
// says, a document of the package or the dictionary of a data source the
// assignment was granted, by its path or by the name the package's tools read
// it by, or else of a data source granted: a document may be named as a data
// source is.
func (r *run) granted(a Assignment, rep Report) error {
	documents := map[string]bool{}
	read := func(path string) { documents[path], documents[taskpack.DocumentName(path)] = true, true }
	for _, d := range r.task.Package.Documents {
		read(d.Path)
	}
	for _, src := range r.task.Package.DataSources {
		if src.Dictionary != "" && slices.Contains(a.Sources, src.Name) {
			read(src.Dictionary)
		}
	}
	for _, c := range rep.Candidates {
		for _, f := range c.Fields {
			if f.Type == semantic.Document && !documents[f.Source] || f.Type != semantic.Document && !slices.Contains(a.Sources, f.Source) {
				return fmt.Errorf("候选节点 %s 依据的 %s.%s 不在这道题的数据源（%s）或任务包的文档里", c.ID, f.Source, f.Name, strings.Join(a.Sources, "、"))
			}
		}
	}
	return nil
}

// review has the space accept, return or drop a report.
func (r *run) review(ctx context.Context, a Assignment, rep Report) (verdict, error) {
	s := situation{run: r}
	left := maxReturns - len(a.Returns)
	var v verdict
	name := fmt.Sprintf("r%d-%s-review%d", r.round, a.Task, len(a.Returns)+1)
	by, err := r.turn(ctx, name, s.review(a, rep, left), nil, func(reply string, _ int) error {
		var err error
		v, err = parseVerdict(reply, left)
		return err
	})
	v.By = by
	return v, err
}

func (r *run) returns(task string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.result.Tracks {
		if t.Task == task {
			return len(t.Returns)
		}
	}
	return 0
}

func (r *run) track(t Track) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.result.Tracks = append(r.result.Tracks, t)
}

func (r *run) update(task string, f func(*Track)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.result.Tracks {
		if r.result.Tracks[i].Task == task {
			f(&r.result.Tracks[i])
		}
	}
}

// tracks is a copy of the tracks so far.
func (r *run) tracks() []Track {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.result.Tracks)
}
