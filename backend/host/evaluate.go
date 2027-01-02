package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"entry/taskboard"
	"evaluation"
	"evaluation/verifier"
	"factory"
	"harness"
	krunner "knowledge/runner"
	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"oversight/agenttrace"
	"runner"
	"semanticagents"
	"taskagents"
	"workers"
)

// The Evaluation the Task Board hands its tasks over to (evaluation): the
// Task Agents answer each task, dispatching Worker groups and asking the
// semantic layer Semantic Agents organize, and the task's verifier, run by
// Harbor, scores the answer. Each of the three spaces is an assembly
// published here, named when the service starts; what each instance of a
// space does is read from its names (see the evaluator's checks).

// evaluationConfig names what the Evaluation runs on: the published
// assemblies of the Task Agents, the Worker groups and Semantic Agents, how
// many Worker groups work at once, and the harbor command that scores. No
// assembly named is no Evaluation: what is submitted is registered and stays
// so.
type evaluationConfig struct {
	TaskAgents, Workers, Semantic string
	WorkerGroups                  int
	Harbor                        string
}

// The Evaluation's budgets, those its spaces were seen to run well within on
// real models (the blueprint keeps those runs' lessons).
var (
	semanticBudget = krunner.Budget{Layers: 3, Rounds: 60, Duration: 30 * time.Minute, Stall: 2, Tokens: 20_000_000}
	maxAsks        = 20 // asks of the semantic layer one decision of the Task Agents may make
	taskRounds     = 3  // rounds of the Task Agents, the last of which answers
)

// evaluator is the Evaluation's Answerer: the three spaces, checked to be laid
// out as their conventions say, each Evaluation's data kept under dir.
type evaluator struct {
	s                              *server
	taskAgents, workers, semantic  assembly
	groups                         int
	dir                            string // evaluations/: of each submission, its knowledge database and its Evaluations
	self                           string // the service's executable, which serves the agents' tools
	taskEntry, workerEntry, runner string
	intake                         string
	askers                         []string
	// run runs a taskagents.Evaluation; nil runs it as it is
	// (taskagents.Evaluation.Run). Tests script it.
	run func(*taskagents.Evaluation, context.Context, taskagents.Task) (taskagents.Result, error)
}

var _ evaluation.Answerer = (*evaluator)(nil)

// evaluation returns the Evaluation cfg describes, nil for none. It fails,
// saying why, unless each assembly cfg names is published, ready and laid out
// as its space's convention says.
func (s *server) evaluation(cfg evaluationConfig) (*evaluation.Evaluation, error) {
	named := []string{cfg.TaskAgents, cfg.Workers, cfg.Semantic}
	switch {
	case !slices.ContainsFunc(named, func(id string) bool { return id != "" }) && cfg.Harbor != "":
		return nil, errors.New("-harbor scores the Evaluation's answers: name its assemblies, -task-agents, -workers and -semantic, too")
	case !slices.ContainsFunc(named, func(id string) bool { return id != "" }):
		return nil, nil
	case slices.Contains(named, ""):
		return nil, errors.New("the Evaluation runs on three published assemblies: name each of -task-agents, -workers and -semantic, or none")
	case cfg.WorkerGroups < 1:
		return nil, errors.New("-worker-groups: at least one Worker group works")
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	e := &evaluator{s: s, groups: cfg.WorkerGroups, dir: s.evaluationsDir(), self: self}
	var bad []error
	for _, space := range []struct {
		flag, id string
		into     *assembly
		check    func(assembly) error
	}{
		{"-task-agents", cfg.TaskAgents, &e.taskAgents, e.checkTaskAgents},
		{"-workers", cfg.Workers, &e.workers, e.checkWorkers},
		{"-semantic", cfg.Semantic, &e.semantic, e.checkSemantic},
	} {
		a, err := s.published(space.id)
		if err == nil {
			err = space.check(a)
		}
		if err != nil {
			bad = append(bad, fmt.Errorf("%s %s: %w", space.flag, space.id, err))
			continue
		}
		*space.into = a
	}
	if err := errors.Join(bad...); err != nil {
		return nil, err
	}
	ev := &evaluation.Evaluation{Answerer: e}
	if cfg.Harbor != "" {
		ev.Verifier = verifier.Harbor{Command: cfg.Harbor, Jobs: filepath.Join(s.data, "harbor")}
	}
	return ev, nil
}

// published returns the assembly with id, which must be published and ready.
func (s *server) published(id string) (assembly, error) {
	a, err := s.assemblies.get(id)
	if err != nil {
		return assembly{}, err
	}
	if a.Status != statusPublished {
		return assembly{}, errors.New("not published")
	}
	return a, s.ready(a)
}

// checkTaskAgents reads the Task Agents' space: its entry is the
// collaboration's, and the instances that ask of the semantic layer are those
// named asker, or asker-<something>.
func (e *evaluator) checkTaskAgents(a assembly) error {
	if held := a.Spec.heldSpaceKinds(); len(held) > 0 {
		return fmt.Errorf("the Task Agents hold no instance a space provides, not %s", strings.Join(held, ", "))
	}
	if e.taskEntry = a.Spec.Collaboration.Entry; e.taskEntry == "" {
		return errors.New("the Task Agents' collaboration has an entry, which each turn goes to")
	}
	for name := range a.Spec.Harnesses {
		if name == "asker" || strings.HasPrefix(name, "asker-") {
			e.askers = append(e.askers, name)
		}
	}
	slices.Sort(e.askers)
	if len(e.askers) == 0 {
		return errors.New(`no instance asks of the semantic layer: name one "asker", or "asker-<something>"`)
	}
	return nil
}

// checkWorkers reads the Worker groups' space: its entry, the collaboration's,
// is given each task.
func (e *evaluator) checkWorkers(a assembly) error {
	if held := a.Spec.heldSpaceKinds(); len(held) > 0 {
		return fmt.Errorf("the Worker groups hold no instance a space provides, not %s", strings.Join(held, ", "))
	}
	if e.workerEntry = a.Spec.Collaboration.Entry; e.workerEntry == "" {
		return errors.New("the Worker groups' collaboration has an entry, which each task goes to")
	}
	return nil
}

// checkSemantic reads Semantic Agents' space by its convention
// (semanticagents.Conventional): its entry is the knowledge-runner instance,
// its intake the knowledge-runtime one.
func (e *evaluator) checkSemantic(a assembly) error {
	for name, h := range a.Spec.Harnesses {
		switch h.Kind {
		case "knowledge-runner":
			e.runner = name
		case "knowledge-runtime":
			e.intake = name
		}
	}
	if e.runner == "" {
		return errors.New("Semantic Agents' space holds a knowledge-runner instance, its entry")
	}
	fa, err := e.s.assembly(a, places{}, nil)
	if err != nil {
		return err
	}
	_, err = semanticagents.Conventional(fa, e.runner, e.intake, nil)
	return err
}

// Answer answers the task handed over: the Task Agents work on it, with the
// Worker groups and Semantic Agents, over the knowledge database of its
// submission, which its tasks share. What is left to remember is what the
// Task Agents went through, never how the answer scored.
func (e *evaluator) Answer(ctx context.Context, h taskboard.Handover) (_ string, _ json.RawMessage, err error) {
	var memory *taskagents.Memory
	if h.Memory != nil {
		memory = new(taskagents.Memory)
		if err := json.Unmarshal(h.Memory, memory); err != nil {
			return "", nil, fmt.Errorf("the memory handed over: %w", err)
		}
	}
	at := e.placesOf(h)
	if err := os.MkdirAll(at.dir, 0o755); err != nil {
		return "", nil, err
	}
	store, err := knowledgesql.Open(at.knowledge)
	if err != nil {
		return "", nil, err
	}
	rt := runtime.New(store)
	defer rt.Close()
	events, err := e.s.beginRecord(h.ID, filepath.Join(at.dir, eventsFile))
	if err != nil {
		return "", nil, err
	}
	record := func(ev event) {
		ev.Evaluation = h.ID
		events.add(ev)
	}
	record(event{Kind: agenttrace.AnswerStarted, Time: time.Now().UTC()})
	defer func() {
		end := event{Kind: agenttrace.AnswerEnded, Time: time.Now().UTC()}
		if err != nil {
			end.Data = err.Error()
		}
		record(end)
		if cerr := events.close(); err == nil {
			err = cerr
		}
		e.s.endRecord(h.ID)
	}()
	sp, err := e.spaces(h, at, rt, record)
	if err != nil {
		return "", nil, err
	}
	task := taskagents.Task{Package: h.Package, Sources: h.Sources}
	ev := &taskagents.Evaluation{
		ID:        h.ID,
		Space:     sp.taskAgents,
		Workers:   sp.workers,
		MaxAsks:   maxAsks,
		TaskType:  h.Package.TaskType,
		Memory:    memory,
		Knowledge: rt,
		KnowledgeTool: func(k taskagents.Knowledge) harness.Tool {
			return harness.Tool{Name: "knowledge", Command: e.self, Args: []string{
				"knowledge-tools", "-knowledge", at.knowledge, "-version", strconv.FormatInt(int64(k.Version), 10),
				"-max-asks", strconv.Itoa(k.MaxAsks), "-usage", k.Usage, "-reads", k.Reads}}
		},
		Gate:   &krunner.Gate{Runner: &krunner.Runner{Knowledge: rt, Space: sp.semantic, Budget: semanticBudget}, Builds: rt},
		Rounds: taskRounds,
		Facts: func(f taskagents.Fact) {
			data, _ := json.Marshal(agenttrace.FactData{Round: f.Round, Task: f.Task, Worker: f.Worker, Collaboration: f.Collaboration, Detail: f.Detail}) // it always marshals
			record(event{Space: spaceTaskAgents, Kind: agenttrace.FactPrefix + string(f.Kind), Data: string(data), Time: f.Time})
		},
	}
	run := e.run
	if run == nil {
		run = (*taskagents.Evaluation).Run
	}
	res, err := run(ev, ctx, task)
	if err := errors.Join(err, saveJSON(filepath.Join(at.dir, resultFile), res)); err != nil {
		return "", nil, err
	}
	if res.Answer == "" {
		return "", nil, errors.New("the Task Agents gave no answer")
	}
	remember, err := json.Marshal(res.Memory(task))
	return res.Answer, remember, err
}

// evaluationPlaces are where an Evaluation keeps its data: dir its own, the
// knowledge database its submission's tasks share.
type evaluationPlaces struct {
	dir, knowledge string
}

func (e *evaluator) placesOf(h taskboard.Handover) evaluationPlaces {
	return evaluationPlaces{dir: filepath.Join(e.dir, h.Submission, h.ID), knowledge: e.s.knowledgeOf(h.Submission)}
}

// resultFile, in an Evaluation's directory, is what it came to, a
// taskagents.Result.
const resultFile = "result.json"

// knowledgeOf is where the knowledge database of the submission sub is, one
// the Task Board holds.
func (s *server) knowledgeOf(sub string) string {
	return filepath.Join(s.evaluationsDir(), sub, "knowledge.db")
}

// The names of the Evaluation's spaces: the directories each keeps its
// agents' workspace and conversations in, and the space its events say they
// are of.
const (
	spaceTaskAgents = "task-agents"
	spaceWorkers    = "workers"
	spaceSemantic   = "semantic"
)

// evaluationSpaces are the three spaces of one Evaluation.
type evaluationSpaces struct {
	semantic   *semanticagents.Space
	workers    *workers.Groups
	taskAgents taskagents.Space
}

// spaces assembles the spaces of the Evaluation of h, kept at at, over rt,
// their events told to emit. Each agent of the Worker groups reads the task
// package; each member of Semantic Agents reads it too, and the semantic
// layer; the Task Agents' askers are given what they read by each ask.
func (e *evaluator) spaces(h taskboard.Handover, at evaluationPlaces, rt *runtime.Runtime, emit func(event)) (evaluationSpaces, error) {
	of := func(space string) func(runner.Event) {
		return func(ev runner.Event) {
			emit(event{Space: space, Collaboration: ev.Collaboration, Round: ev.Round, Agent: ev.Agent, Kind: ev.Kind, Data: string(ev.Data), Time: ev.Time})
		}
	}
	taskpack := harness.Tool{Name: "taskpack", Command: e.self, Args: []string{
		"taskpack-tools", "-package", h.Dir, "-grant", strings.Join(h.Sources, ","), "-usage", filepath.Join(at.dir, "taskpack-usage.json")}}
	semanticTools := harness.Tool{Name: "semantic", Command: e.self, Args: []string{"semantic-tools", "-knowledge", at.knowledge}}

	semanticAssembly, err := e.spaceAssembly(e.semantic, at.dir, spaceSemantic, func(_ string, h harnessSpec) []harness.Tool {
		if slices.Contains(spaceKinds, h.Kind) {
			return nil
		}
		return []harness.Tool{semanticTools, taskpack}
	})
	if err != nil {
		return evaluationSpaces{}, err
	}
	semantic, err := semanticagents.Conventional(semanticAssembly, e.runner, e.intake, rt)
	if err != nil {
		return evaluationSpaces{}, err
	}
	semantic.Concurrency, semantic.Emit = e.semantic.Spec.Concurrency, of(spaceSemantic)

	workerAssembly, err := e.spaceAssembly(e.workers, at.dir, spaceWorkers, func(string, harnessSpec) []harness.Tool {
		return []harness.Tool{taskpack}
	})
	if err != nil {
		return evaluationSpaces{}, err
	}
	groups := &workers.Groups{
		Space:   workers.Space{Assembly: workerAssembly, Entry: e.workerEntry, Concurrency: e.workers.Spec.Concurrency, Emit: of(spaceWorkers)},
		Package: h.Package,
		Work:    rt,
	}
	for i := range e.groups {
		groups.Names = append(groups.Names, "worker-"+strconv.Itoa(i+1))
	}

	taskAssembly, err := e.spaceAssembly(e.taskAgents, at.dir, spaceTaskAgents, nil)
	if err != nil {
		return evaluationSpaces{}, err
	}
	return evaluationSpaces{
		semantic: semantic,
		workers:  groups,
		taskAgents: taskagents.Space{Assembly: taskAssembly, Entry: e.taskEntry, Askers: e.askers,
			Concurrency: e.taskAgents.Spec.Concurrency, Emit: of(spaceTaskAgents)},
	}, nil
}

// spaceAssembly is the assembly of a space of the Evaluation in dir, under
// name, if a is still ready: its agents work in an empty workspace of their
// own and keep their conversations beside it; tools gives an instance its
// tools, nil none.
func (e *evaluator) spaceAssembly(a assembly, dir, name string, tools func(string, harnessSpec) []harness.Tool) (factory.Assembly, error) {
	// Ready when the service started, it may not be now: a credential it
	// runs with may have been taken out since.
	if err := e.s.ready(a); err != nil {
		return factory.Assembly{}, fmt.Errorf("the %s: %w", name, err)
	}
	at := places{workspace: filepath.Join(dir, name, "workspace"), conversations: filepath.Join(dir, name, "conversations")}
	for _, d := range []string{at.workspace, at.conversations} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return factory.Assembly{}, err
		}
	}
	var given map[string][]harness.Tool
	if tools != nil {
		given = map[string][]harness.Tool{}
		for n, h := range a.Spec.Harnesses {
			if t := tools(n, h); len(t) > 0 {
				given[n] = t
			}
		}
	}
	return e.s.assembly(a, at, given)
}
