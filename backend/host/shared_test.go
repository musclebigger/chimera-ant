package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"entry/taskboard"
	"knowledge/production"
	"knowledge/runtime"
	"knowledge/semantic"
	"taskagents"
)

// scoring scores every answer reward.
type scoring float64

func (r scoring) Verify(context.Context, string, string, string) (float64, error) {
	return float64(r), nil
}

// namedPack is the task package of taskPack, named name; with a verifier
// when scored.
func namedPack(t *testing.T, name string, scored bool) string {
	t.Helper()
	dir := taskPack(t)
	config := filepath.Join(dir, "task.toml")
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(strings.Replace(string(data), `name = "pack/sums"`, `name = "pack/`+name+`"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if scored {
		if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tests", "test.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestASubmissionsTasksShareWhatTheyLearn: the board hands over the tasks of
// a dataset in turn to the Evaluation, its Task Agents' run scripted to do
// what an answer leaves behind: the first task of the submission writes work
// only it could have found to the Knowledge Runtime its Evaluation is given,
// which the second task's Evaluation reads in its own, and a task of another
// submission cannot. This is the knowledge database the submission's tasks
// share; what the agents read of it is the semantic layer Knowledge Runner
// builds from such work, which the real run does. The first task's score is
// on the board alone: what the second inherits to remember holds none of it.
func TestASubmissionsTasksShareWhatTheyLearn(t *testing.T) {
	_, s, cfg := evaluationFixture(t)
	e, err := s.evaluation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.Verifier = scoring(0.25)
	const marker = "found by q1 alone: 7f3a"
	var mu sync.Mutex
	saw := map[string]bool{}                  // by Evaluation ID: whether it read the work q1 wrote
	inherited := map[string]json.RawMessage{} // by Evaluation ID: what it was handed over to remember
	ev := e.Answerer.(*evaluator)
	ev.run = func(te *taskagents.Evaluation, ctx context.Context, task taskagents.Task) (taskagents.Result, error) {
		if task.Package.Name == "pack/q1" {
			err := te.Knowledge.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "W1"}, "work-q1", "task-q1",
				[]production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: marker,
					Fields: []production.Field{{Source: "a", Type: semantic.Database, Name: "x", Version: "v1"}}}},
				production.Acceptance{Task: "task-q1", Worker: "W1", By: "lead"})
			return taskagents.Result{Answer: "3", Basis: "x sums to 3"}, err
		}
		found := false
		err := te.Knowledge.View(ctx, func(r runtime.Reader) error {
			w, err := r.Work("work-q1")
			if runtime.IsNotFound(err) {
				return nil
			}
			found = err == nil && len(w.Candidates) == 1 && w.Candidates[0].Statement == marker
			return err
		})
		memory, merr := json.Marshal(te.Memory)
		mu.Lock()
		saw[te.ID], inherited[te.ID] = found, memory
		mu.Unlock()
		if err == nil {
			err = merr
		}
		return taskagents.Result{Answer: "3"}, err
	}

	ds := t.TempDir()
	for _, q := range []struct {
		name   string
		scored bool
	}{{"q1", true}, {"q2", false}} {
		if err := os.CopyFS(filepath.Join(ds, q.name), os.DirFS(namedPack(t, q.name, q.scored))); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared, err := s.board.Submit(ctx, ds, "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.board.Submit(ctx, namedPack(t, "elsewhere", false), "", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handOver(ctx, e); err != nil {
		t.Fatal(err)
	}
	ended := func(id string) taskboard.Submission {
		deadline := time.Now().Add(testTimeout)
		for {
			sub, _ := s.board.Submission(id)
			if over(sub) {
				return sub
			}
			if time.Now().After(deadline) {
				t.Fatalf("submission %s is still going: %+v", id, sub.Tasks)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	sharedSub, otherSub := ended(shared.ID), ended(other.ID)

	tasks := map[string]taskboard.Task{}
	for _, task := range append(sharedSub.Tasks, otherSub.Tasks...) {
		tasks[task.Name] = task
	}
	if q1 := tasks["pack/q1"]; q1.State != taskboard.Scored || q1.Reward == nil || *q1.Reward != 0.25 {
		t.Errorf("q1 on the board: %+v, want it scored 0.25", q1)
	}
	q2, elsewhere := tasks["pack/q2"], tasks["pack/elsewhere"]
	for _, task := range []taskboard.Task{q2, elsewhere} {
		if task.State != taskboard.Unscored {
			t.Errorf("%s ended %s: %s", task.Name, task.State, task.Reason)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !saw[q2.Evaluation] {
		t.Error("q2 did not read the work q1 of its submission wrote")
	}
	if saw[elsewhere.Evaluation] {
		t.Error("a task of another submission read the work q1 wrote")
	}
	memory := string(inherited[q2.Evaluation])
	if !strings.Contains(memory, "x sums to 3") {
		t.Errorf("q2 inherited %s: want what q1 went through", memory)
	}
	for _, score := range []string{"0.25", "eward", "core"} {
		if strings.Contains(memory, score) {
			t.Errorf("q2 inherited %s: it holds q1's score (%q)", memory, score)
		}
	}
	if string(inherited[elsewhere.Evaluation]) != "null" {
		t.Errorf("a task of another submission inherited %s", inherited[elsewhere.Evaluation])
	}
}

func over(s taskboard.Submission) bool {
	for _, t := range s.Tasks {
		switch t.State {
		case taskboard.Scored, taskboard.Unscored, taskboard.Failed:
		default:
			return false
		}
	}
	return len(s.Tasks) > 0
}
