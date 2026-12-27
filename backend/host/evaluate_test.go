package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"entry/taskboard"
	"evaluation"
	"harness"
	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"semanticagents"
)

// conventionalSemantic is a bus laid out as semanticagents.Conventional reads
// Semantic Agents: Knowledge Runner's entry publishes new items and the items
// of each task, each to the member given the task, whose prompt holds its
// contract; the members publish change requests to Knowledge Runtime's
// intake and hear their receipts.
func conventionalSemantic() spec {
	topics := map[string]topicSpec{"nodes.new": {Publishers: []string{"runner"}, Subscribers: []string{"classifier"}}}
	harnesses := map[string]harnessSpec{
		"runner": {Kind: "knowledge-runner", Description: "Knowledge Runner"},
		"intake": {Kind: "knowledge-runtime"},
	}
	var members []string
	for _, task := range slices.Sorted(maps.Keys(semanticagents.TaskContracts)) {
		m := map[string]string{"classify": "classifier", "consolidate": "consolidator", "relate": "relater", "abstract": "abstractor", "verify": "verifier"}[task]
		members = append(members, m)
		harnesses[m] = harnessSpec{Kind: "editor", Credential: "local", Model: "m", Prompt: []string{semanticagents.TaskContracts[task].Prompt}}
		topics["tasks."+task] = topicSpec{Publishers: []string{"runner"}, Subscribers: []string{m}}
		topics["receipts."+m] = topicSpec{Publishers: []string{"intake"}, Subscribers: []string{m}}
	}
	topics["changes"] = topicSpec{Publishers: members, Subscribers: []string{"intake"}}
	return spec{Collaboration: collaborationSpec{Type: "bus", Entry: "runner", Topics: topics}, Harnesses: harnesses}
}

// taskAgentsSpec is a group chat its lead moderates, with an asker and a
// reviewer.
func taskAgentsSpec() spec {
	member := harnessSpec{Kind: "editor", Credential: "local", Model: "m"}
	return spec{
		Collaboration: collaborationSpec{Type: "group_chat", Entry: "lead"},
		Harnesses:     map[string]harnessSpec{"lead": member, "asker": member, "reviewer": member},
	}
}

// workersSpec is one agent that does each task.
func workersSpec() spec {
	return spec{
		Collaboration: collaborationSpec{Type: "solo", Entry: "worker"},
		Harnesses:     map[string]harnessSpec{"worker": {Kind: "editor", Credential: "local", Model: "m"}},
	}
}

// publishAssembly creates the assembly sp describes and publishes it.
func (f *fixture) publishAssembly(sp spec) assembly {
	f.t.Helper()
	a := f.createAssembly(sp)
	var published assembly
	f.expect(http.StatusOK, "POST", "/api/assemblies/"+a.ID+"/publish", nil, &published)
	return published
}

// evaluationFixture is a service holding the contracts of Semantic Agents'
// tasks, and the configuration of an Evaluation over three assemblies it
// published, laid out as their spaces' conventions say.
func evaluationFixture(t *testing.T) (*fixture, *server, evaluationConfig) {
	t.Helper()
	f := newFixture(t)
	for task, c := range semanticagents.TaskContracts {
		f.putPrompt(c.Prompt, "按「"+task+"」任务契约做。")
	}
	cfg := evaluationConfig{
		TaskAgents:   f.publishAssembly(taskAgentsSpec()).ID,
		Workers:      f.publishAssembly(workersSpec()).ID,
		Semantic:     f.publishAssembly(conventionalSemantic()).ID,
		WorkerGroups: 2,
	}
	s, err := newServer(f.data, "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.shutdown(context.Background()) })
	return f, s, cfg
}

// TestTheEvaluationRunsOnThreePublishedAssemblies: started with none of the
// assemblies named, the service hands nothing over; named, each must be
// published, ready and laid out as its space's convention says, or the
// service does not start, saying which and why.
func TestTheEvaluationRunsOnThreePublishedAssemblies(t *testing.T) {
	f, s, cfg := evaluationFixture(t)
	if e, err := s.evaluation(evaluationConfig{WorkerGroups: 2}); e != nil || err != nil {
		t.Errorf("no assembly named: %v, %v; want no Evaluation", e, err)
	}
	if e, err := s.evaluation(cfg); err != nil || e == nil || e.Verifier != nil {
		t.Errorf("three assemblies named, no harbor: %+v, %v; want an Evaluation scoring nothing", e, err)
	}
	withHarbor := cfg
	withHarbor.Harbor = "harbor"
	if e, err := s.evaluation(withHarbor); err != nil || e.Verifier == nil {
		t.Errorf("with harbor: %+v, %v; want it to score", e, err)
	}

	draft := f.createAssembly(workersSpec()).ID
	noAsker := taskAgentsSpec()
	noAsker.Harnesses["questioner"] = noAsker.Harnesses["asker"]
	delete(noAsker.Harnesses, "asker")
	notConventional := conventionalSemantic()
	delete(notConventional.Collaboration.Topics, "tasks.verify")
	notConventional.Collaboration.Topics["receipts.verifier"] = topicSpec{Publishers: []string{"intake"}, Subscribers: []string{"verifier"}}
	for name, tc := range map[string]struct {
		change func(*evaluationConfig)
		says   string
	}{
		"one named":      {func(c *evaluationConfig) { c.Workers, c.Semantic = "", "" }, "name each of -task-agents, -workers and -semantic, or none"},
		"harbor alone":   {func(c *evaluationConfig) { *c = evaluationConfig{WorkerGroups: 2, Harbor: "harbor"} }, "-harbor scores the Evaluation's answers"},
		"no group":       {func(c *evaluationConfig) { c.WorkerGroups = 0 }, "-worker-groups"},
		"no such":        {func(c *evaluationConfig) { c.Workers = "0123456789abcdef" }, "-workers 0123456789abcdef"},
		"a draft":        {func(c *evaluationConfig) { c.Workers = draft }, "-workers " + draft + ": not published"},
		"no asker":       {func(c *evaluationConfig) { c.TaskAgents = f.publishAssembly(noAsker).ID }, "no instance asks of the semantic layer"},
		"a space's":      {func(c *evaluationConfig) { c.Workers = cfg.Semantic }, "the Worker groups hold no instance a space provides"},
		"no convention":  {func(c *evaluationConfig) { c.Semantic = f.publishAssembly(notConventional).ID }, `no topic "tasks.verify" for task verify`},
		"not a semantic": {func(c *evaluationConfig) { c.Semantic = cfg.Workers }, "holds a knowledge-runner instance"},
	} {
		c := cfg
		tc.change(&c)
		if _, err := s.evaluation(c); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want it refused saying %q", name, err, tc.says)
		}
	}
}

// TestTheBoardHandsItsTasksOverToTheEvaluation: started with an Evaluation,
// the board hands each task over to it, saying so while it does; a task its
// agents cannot answer fails, saying why, and its Evaluation keeps what it
// went through. Without an Evaluation, the board says it hands none over.
func TestTheBoardHandsItsTasksOverToTheEvaluation(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.handOver(ctx, nil); err != nil || s.handingOver() {
		t.Fatalf("no Evaluation: %v, handing over %v", err, s.handingOver())
	}
	sub, err := s.board.Submit(ctx, taskPack(t), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handOver(ctx, e); err != nil || !s.handingOver() {
		t.Fatalf("an Evaluation: %v, handing over %v", err, s.handingOver())
	}
	deadline := time.Now().Add(testTimeout)
	for {
		got, _ := s.board.Submission(sub.ID)
		if task := got.Tasks[0]; task.State == taskboard.Failed {
			if !strings.Contains(task.Reason, "answering") {
				t.Errorf("the task failed for %q: want its answering said", task.Reason)
			}
			kept := filepath.Join(s.data, "evaluations", sub.ID, task.Evaluation)
			for _, name := range []string{"result.json", eventsFile} {
				if _, err := os.Stat(filepath.Join(kept, name)); err != nil {
					t.Errorf("the Evaluation kept no %s: %v", name, err)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the task is still %s", got.Tasks[0].State)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-s.handing
	if s.handingOver() {
		t.Error("the board says it hands tasks over once it stopped")
	}
}

// TestAnEvaluationRefusesAMemoryItCannotRead: what is handed over to remember
// must be what an Evaluation left.
func TestAnEvaluationRefusesAMemoryItCannotRead(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := taskboard.Handover{ID: "s1-2", Submission: "s1", Dir: taskPack(t), Memory: json.RawMessage(`"not a memory"`)}
	if _, _, err := e.Answerer.Answer(context.Background(), h); err == nil || !strings.Contains(err.Error(), "the memory handed over") {
		t.Errorf("answering with %s: %v", h.Memory, err)
	}
}

// TestAnEvaluationsSpacesAreLaidOutByConvention: each space of an Evaluation
// runs on its published assembly, entered as its convention says; the Worker
// groups' agents read the task package, Semantic Agents' members read it and
// the semantic layer of the submission's own knowledge database, which its
// tasks share, and the instances its space provides are given no tool.
func TestAnEvaluationsSpacesAreLaidOutByConvention(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ev := e.Answerer.(*evaluator)
	h := taskboard.Handover{ID: "s1-1", Submission: "s1", Dir: filepath.Join(t.TempDir(), "task"), Sources: []string{"payments", "fees"}}
	at := ev.placesOf(h)
	if other := ev.placesOf(taskboard.Handover{ID: "s1-2", Submission: "s1"}); other.knowledge != at.knowledge || other.dir == at.dir {
		t.Errorf("two tasks of a submission keep %+v and %+v: one knowledge database, each its own directory", at, other)
	}
	store, err := knowledgesql.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	defer rt.Close()
	sp, err := ev.spaces(h, at, rt, func(event) {})
	if err != nil {
		t.Fatal(err)
	}
	if sp.taskAgents.Entry != "lead" || !slices.Equal(sp.taskAgents.Askers, []string{"asker"}) {
		t.Errorf("the Task Agents enter at %q and ask through %v", sp.taskAgents.Entry, sp.taskAgents.Askers)
	}
	if sp.taskAgents.Assembly.Tools != nil {
		t.Errorf("the Task Agents are given tools %v: their askers are given theirs by each ask", sp.taskAgents.Assembly.Tools)
	}
	if sp.workers.Space.Entry != "worker" || !slices.Equal(sp.workers.Names, []string{"worker-1", "worker-2"}) {
		t.Errorf("the Worker groups enter at %q, named %v", sp.workers.Space.Entry, sp.workers.Names)
	}
	toolNames := func(tools []harness.Tool) (names []string) {
		for _, tool := range tools {
			names = append(names, tool.Name)
		}
		return names
	}
	if got := toolNames(sp.workers.Space.Assembly.Tools["worker"]); !slices.Equal(got, []string{"taskpack"}) {
		t.Errorf("a worker is given %v", got)
	}
	taskpack := strings.Join(sp.workers.Space.Assembly.Tools["worker"][0].Args, " ")
	if want := "taskpack-tools -package " + h.Dir + " -grant payments,fees -usage " + filepath.Join(at.dir, "taskpack-usage.json"); taskpack != want {
		t.Errorf("the task package is served as %q, want %q", taskpack, want)
	}
	if sp.semantic.Entry != "runner" || sp.semantic.Intake != "intake" || sp.semantic.Tasks["verifier"] != "verify" {
		t.Errorf("Semantic Agents enter at %q, take change requests at %q, give tasks %v", sp.semantic.Entry, sp.semantic.Intake, sp.semantic.Tasks)
	}
	tools := sp.semantic.Assembly.Tools
	if got := toolNames(tools["classifier"]); !slices.Equal(got, []string{"semantic", "taskpack"}) {
		t.Errorf("a member of Semantic Agents is given %v", got)
	}
	if layer := strings.Join(tools["classifier"][0].Args, " "); layer != "semantic-tools -knowledge "+at.knowledge {
		t.Errorf("the semantic layer is served as %q", layer)
	}
	if _, ok := tools["runner"]; ok {
		t.Errorf("Knowledge Runner's entry is given tools %v", tools["runner"])
	}
	if sp.semantic.Assembly.Descriptions["runner"] != "Knowledge Runner" {
		t.Errorf("the entry is described as %q", sp.semantic.Assembly.Descriptions["runner"])
	}
}

// TestTheAgentsAreGivenAbsolutePaths: started on a relative data directory,
// as the service usually is, the service keeps its data at an absolute path,
// so the paths in it it gives the agents hold wherever they work.
func TestTheAgentsAreGivenAbsolutePaths(t *testing.T) {
	t.Chdir(t.TempDir())
	s, err := newServer("data", "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	defer s.shutdown(context.Background())
	if !filepath.IsAbs(s.data) {
		t.Errorf("the data directory is %q: every path the agents are given is in it", s.data)
	}
}

// TestTheServiceWaitsForTheBoardToStop: shutting down, the service waits
// until the board stops handing its tasks over (handedOver, which shutdown
// waits on), and says so if it does not in time.
func TestTheServiceWaitsForTheBoardToStop(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	late, end := context.WithCancel(context.Background())
	end()
	if err := s.handedOver(late); err == nil || !strings.Contains(err.Error(), "still hands a task over") {
		t.Errorf("waiting while the board hands over: %v", err)
	}
	cancel()
	if err := s.handedOver(context.Background()); err != nil {
		t.Errorf("waiting once it stops: %v", err)
	}
	if s.handingOver() {
		t.Error("the board hands tasks over after the service shut down")
	}
}

// TestNothingIsHandedOverWithoutABoard: an Evaluation cannot run when the
// board it would take tasks from cannot open.
func TestNothingIsHandedOverWithoutABoard(t *testing.T) {
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "taskboard"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(data, "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	defer s.shutdown(context.Background())
	if err := s.handOver(context.Background(), &evaluation.Evaluation{}); !errors.Is(err, errBoardUnavailable) || s.handingOver() {
		t.Errorf("handing over with no board: %v", err)
	}
}

// TestATaskRunsOnSpacesStillReady: a credential taken out while the service
// runs fails the next task, saying which space lacks it.
func TestATaskRunsOnSpacesStillReady(t *testing.T) {
	f, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.data, "credentials.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	ev := e.Answerer.(*evaluator)
	h := taskboard.Handover{ID: "s1-1", Submission: "s1", Dir: t.TempDir()}
	if _, err := ev.spaces(h, ev.placesOf(h), nil, func(event) {}); err == nil || !strings.Contains(err.Error(), "the semantic") || !strings.Contains(err.Error(), `unknown credential "local"`) {
		t.Errorf("assembling the spaces with no credential: %v", err)
	}
}
