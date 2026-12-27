package taskboard_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"entry/taskboard"
)

const data = "country,payments\nNL,3\nBE,2\n"

// option changes a fixture task.
type option func(*fixture)

type fixture struct {
	url     string // where its data is downloaded from; "" keeps it with the task
	scored  bool   // whether it has a verifier
	corrupt bool   // whether its data is not what its metadata says
	noAsk   bool   // whether it lacks its instruction
}

func downloaded(url string) option { return func(f *fixture) { f.url = url } }
func scored(f *fixture)            { f.scored = true }
func corrupt(f *fixture)           { f.corrupt = true }
func noInstruction(f *fixture)     { f.noAsk = true }

// writeTask writes in dir the Harbor task named fixture/<name>: one data
// source, kept with it or downloaded, delivering its answer at
// /app/answer.txt.
func writeTask(t *testing.T, dir, name string, opts ...option) {
	t.Helper()
	var f fixture
	for _, o := range opts {
		o(&f)
	}
	sum := sha256.Sum256([]byte(data))
	if !f.noAsk {
		write(t, dir, "instruction.md", "Which country has the most payments? Write its code to /app/answer.txt.\n")
	}
	write(t, dir, "environment/Dockerfile", "FROM python:3.11-slim\nCOPY context/ /data/context/\n")
	switch {
	case f.corrupt:
		write(t, dir, "environment/context/payments.csv", "country,payments\nNL,9\n")
	case f.url == "":
		write(t, dir, "environment/context/payments.csv", data)
	}
	if f.scored {
		write(t, dir, "tests/test.sh", "#!/bin/bash\necho 1 > /logs/verifier/reward.txt\n")
	}
	write(t, dir, "task.toml", fmt.Sprintf(`schema_version = "1.4"
artifacts = ["/app/answer.txt"]

[task]
name = "fixture/%s"

[metadata]
difficulty = "easy"

[metadata.fuwalls]
task_type = "支付数据分析"

[metadata.fuwalls.compute]
query_timeout_seconds = 30
max_rows = 200
max_result_bytes = 20000
max_queries = 50

[[metadata.fuwalls.data_sources]]
name = "payments"
path = "context/payments.csv"
kind = "表"

[[metadata.fuwalls.files]]
path = "context/payments.csv"
url = %q
size = %d
sha256 = "%s"
`, name, f.url, len(data), hex.EncodeToString(sum[:])))
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// serve serves the fixture's data, counting the downloads.
func serve(t *testing.T) (string, *int) {
	t.Helper()
	var mu sync.Mutex
	n := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		*n++
		mu.Unlock()
		fmt.Fprint(w, data)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/payments.csv", n
}

func open(t *testing.T, dir string) *taskboard.Board {
	t.Helper()
	b, err := taskboard.Open(dir, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestADatasetIsRegistered(t *testing.T) {
	url, downloads := serve(t)
	ds := filepath.Join(t.TempDir(), "countries")
	writeTask(t, filepath.Join(ds, "b-second"), "second", downloaded(url))
	writeTask(t, filepath.Join(ds, "a-first"), "first", scored)
	writeTask(t, filepath.Join(ds, "c-third"), "third", downloaded(url))
	write(t, ds, "REVIEW.md", "not a task\n")
	write(t, ds, "notes/readme.md", "not a task either\n")
	b := open(t, t.TempDir())

	s, err := b.Submit(context.Background(), ds, "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "countries" || s.By != "alice" || s.At.IsZero() || s.ID == "" {
		t.Errorf("submission %+v: want it named after its directory, by alice, with an ID and a time", s)
	}
	var names []string
	for _, task := range s.Tasks {
		names = append(names, task.Name)
		if task.State != taskboard.Registered || task.TaskType != "支付数据分析" || task.Level != "easy" {
			t.Errorf("task %+v: want it registered, with its task type and level", task)
		}
		if task.Scored != (task.Name == "fixture/first") {
			t.Errorf("task %s scored %v: only the one with tests/ has a verifier", task.Name, task.Scored)
		}
	}
	if want := []string{"fixture/first", "fixture/second", "fixture/third"}; !slices.Equal(names, want) {
		t.Errorf("tasks %v, want %v: by their directories' names", names, want)
	}
	if *downloads != 1 {
		t.Errorf("downloaded %d times: a file two tasks list is downloaded once", *downloads)
	}
	if got := b.Submissions(); len(got) != 1 || got[0].ID != s.ID {
		t.Errorf("submissions %+v, want the one submitted", got)
	}
	if got, ok := b.Submission(s.ID); !ok || len(got.Tasks) != 3 {
		t.Errorf("submission %s: %+v, %v", s.ID, got, ok)
	}
	if _, ok := b.Submission("0123456789abcdef"); ok {
		t.Error("found a submission never made")
	}
}

func TestATaskAloneIsNamedAfterItself(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "folder")
	writeTask(t, dir, "alone")
	b := open(t, t.TempDir())
	s, err := b.Submit(context.Background(), dir, "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "fixture/alone" || len(s.Tasks) != 1 || s.Tasks[0].Dir != "." {
		t.Errorf("submission %+v: want the task alone, named after itself", s)
	}
	named, err := b.Submit(context.Background(), dir, "a name given", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if named.Name != "a name given" || named.ID == s.ID {
		t.Errorf("submission %+v: want the name given, and an ID of its own", named)
	}
}

func TestASubmissionIsRefusedSayingWhyForEachTask(t *testing.T) {
	ds := t.TempDir()
	writeTask(t, filepath.Join(ds, "good"), "good")
	writeTask(t, filepath.Join(ds, "corrupt"), "corrupt", corrupt)
	writeTask(t, filepath.Join(ds, "unasked"), "unasked", noInstruction)
	boardDir := t.TempDir()
	b := open(t, boardDir)

	_, err := b.Submit(context.Background(), ds, "", "alice")
	if !errors.Is(err, taskboard.ErrRefused) {
		t.Fatalf("a dataset with tasks not whole: %v, want it refused", err)
	}
	for _, want := range []string{"corrupt: ", "unasked: ", "instruction.md", "payments.csv"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v: does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "good: ") {
		t.Errorf("%v: blames the task that is whole", err)
	}
	if strings.Contains(err.Error(), boardDir) {
		t.Errorf("%v: says where the board keeps it", err)
	}
	if got := b.Submissions(); len(got) != 0 {
		t.Errorf("submissions %+v after a refusal", got)
	}
	assertOnlyCache(t, boardDir)
}

func TestARefusalFromFetchingKeepsTheBoardsPathToItself(t *testing.T) {
	url, _ := serve(t)
	boardDir := t.TempDir()
	b := open(t, boardDir)
	write(t, boardDir, ".cache", "not a directory") // the cache cannot be made
	task := t.TempDir()
	writeTask(t, task, "fetched", downloaded(url))
	_, err := b.Submit(context.Background(), task, "", "alice")
	if !errors.Is(err, taskboard.ErrRefused) || strings.Contains(err.Error(), boardDir) {
		t.Errorf("a submission whose files cannot be fetched: %v; want it refused, without where the board is (%s)", err, boardDir)
	}
}

// assertOnlyCache fails unless the board in dir holds nothing but its cache
// of downloads.
func assertOnlyCache(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != ".cache" {
			t.Errorf("the board holds %s after a refusal", e.Name())
		}
	}
}

func TestWhatIsNotASubmissionIsRefused(t *testing.T) {
	b := open(t, t.TempDir())
	empty := t.TempDir()
	write(t, empty, "readme.md", "no task here\n")
	if _, err := b.Submit(context.Background(), empty, "", "alice"); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "task.toml") {
		t.Errorf("a directory without tasks: %v", err)
	}
	task := t.TempDir()
	writeTask(t, task, "anonymous")
	if _, err := b.Submit(context.Background(), task, "", " "); !errors.Is(err, taskboard.ErrRefused) {
		t.Error("a submission by no one was registered")
	}
	if _, err := b.Submit(context.Background(), filepath.Join(t.TempDir(), "missing"), "", "alice"); err == nil {
		t.Error("a directory that does not exist was registered")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	url, _ := serve(t)
	fetched := t.TempDir()
	writeTask(t, fetched, "fetched", downloaded(url))
	if _, err := b.Submit(ctx, fetched, "", "alice"); !errors.Is(err, context.Canceled) || errors.Is(err, taskboard.ErrRefused) {
		t.Errorf("a submission whose context ended: %v, want the context's end, not a refusal", err)
	}
	linked := t.TempDir()
	writeTask(t, linked, "linked")
	link(t, t.TempDir(), filepath.Join(linked, "environment", "outside"))
	if _, err := b.Submit(context.Background(), linked, "", "alice"); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "environment/outside") {
		t.Errorf("a directory holding a link: %v", err)
	}
}

// link makes name a link to the directory target: a junction on Windows,
// which needs no privilege, as a symbolic link may.
func link(t *testing.T, target, name string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

// evaluation is a scripted Evaluation: it answers each task as answer says,
// and records what it was handed.
type evaluation struct {
	mu     sync.Mutex
	handed []taskboard.Handover
	answer func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error)
}

func (e *evaluation) Evaluate(ctx context.Context, h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
	e.mu.Lock()
	e.handed = append(e.handed, h)
	e.mu.Unlock()
	return e.answer(h, p)
}

// run runs the board on e until every task of the submissions is over, and
// returns them.
func run(t *testing.T, b *taskboard.Board, e taskboard.Evaluation) []taskboard.Submission {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx, e) }()
	deadline := time.Now().Add(10 * time.Second)
	for !allOver(b.Submissions()) {
		if time.Now().After(deadline) {
			t.Fatalf("the tasks are not over: %+v", b.Submissions())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
	return b.Submissions()
}

func allOver(subs []taskboard.Submission) bool {
	for _, s := range subs {
		for _, t := range s.Tasks {
			switch t.State {
			case taskboard.Scored, taskboard.Unscored, taskboard.Failed:
			default:
				return false
			}
		}
	}
	return true
}

func dataset(t *testing.T, names ...string) string {
	t.Helper()
	ds := filepath.Join(t.TempDir(), "ds")
	for _, n := range names {
		opts := []option{}
		if strings.HasPrefix(n, "scored") {
			opts = append(opts, scored)
		}
		writeTask(t, filepath.Join(ds, n), n, opts...)
	}
	return ds
}

func TestTasksAreHandedOverInOrderWithWhatToRemember(t *testing.T) {
	b := open(t, t.TempDir())
	s, err := b.Submit(context.Background(), dataset(t, "a-blind", "scored-b", "scored-c"), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	var seen []taskboard.State
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		state := func() taskboard.State {
			got, _ := b.Submission(s.ID)
			for _, task := range got.Tasks {
				if task.Evaluation == h.ID {
					return task.State
				}
			}
			return ""
		}
		seen = append(seen, state())
		p.Running()
		seen = append(seen, state())
		answer := "NL from " + h.Package.Name
		p.Answered(answer)
		seen = append(seen, state())
		return taskboard.Outcome{Answer: answer, Memory: json.RawMessage(fmt.Sprintf(`{"after":%q}`, h.Package.Name)), Scored: h.Package.Scored, Reward: 0.5}, nil
	}}
	subs := run(t, b, e)

	if want := []taskboard.State{taskboard.HandedOver, taskboard.Running, taskboard.Answered}; !slices.Equal(seen[:3], want) {
		t.Errorf("states as the Evaluation went %v, want %v", seen[:3], want)
	}
	var memories []string
	ids := map[string]bool{}
	for i, h := range e.handed {
		memories = append(memories, string(h.Memory))
		ids[h.ID] = true
		if !slices.Equal(h.Sources, []string{"payments"}) {
			t.Errorf("handover %d grants %v: every data source of the package", i, h.Sources)
		}
		if h.Submission != s.ID {
			t.Errorf("handover %d is of submission %q, want %q", i, h.Submission, s.ID)
		}
		if _, err := os.Stat(filepath.Join(h.Dir, "task.toml")); err != nil {
			t.Errorf("handover %d: its directory is not the task: %v", i, err)
		}
		if h.Package.Instruction == "" {
			t.Errorf("handover %d: no instruction", i)
		}
	}
	if want := []string{"", `{"after":"fixture/a-blind"}`, `{"after":"fixture/scored-b"}`}; !slices.Equal(memories, want) {
		t.Errorf("memories handed over %q, want %q", memories, want)
	}
	if len(ids) != 3 {
		t.Errorf("Evaluation IDs %v: one of its own for each task", ids)
	}
	tasks := subs[0].Tasks
	if tasks[0].State != taskboard.Unscored || tasks[0].Reward != nil || tasks[0].Answer != "NL from fixture/a-blind" {
		t.Errorf("the blind task %+v: want it answered and unscored", tasks[0])
	}
	for _, task := range tasks[1:] {
		if task.State != taskboard.Scored || task.Reward == nil || *task.Reward != 0.5 {
			t.Errorf("task %+v: want it scored 0.5", task)
		}
	}
}

func TestOneFailingDoesNotStopTheTasksAfterIt(t *testing.T) {
	boardDir := t.TempDir()
	b := open(t, boardDir)
	if _, err := b.Submit(context.Background(), dataset(t, "a", "b", "c", "d"), "", "alice"); err != nil {
		t.Fatal(err)
	}
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		switch h.Package.Name {
		case "fixture/b":
			return taskboard.Outcome{}, fmt.Errorf("the space gave no answer in %s", h.Dir)
		case "fixture/c":
			p.Answered("NL")
			return taskboard.Outcome{}, errors.New("the verifier broke")
		}
		return taskboard.Outcome{Answer: "NL", Memory: json.RawMessage(`"` + h.Package.Name + `"`)}, nil
	}}
	tasks := run(t, b, e)[0].Tasks

	if tasks[1].State != taskboard.Failed || !strings.HasPrefix(tasks[1].Reason, "the space gave no answer in ") || strings.Contains(tasks[1].Reason, boardDir) {
		t.Errorf("task b %+v: want it failed, saying why, without where the board keeps it", tasks[1])
	}
	if tasks[2].State != taskboard.Failed || tasks[2].Answer != "NL" || tasks[2].Reason != "the verifier broke" {
		t.Errorf("task c %+v: want it failed with the answer it had", tasks[2])
	}
	if tasks[3].State != taskboard.Unscored {
		t.Errorf("task d %+v: the tasks after a failure are still done", tasks[3])
	}
	if got := string(e.handed[3].Memory); got != `"fixture/a"` {
		t.Errorf("task d remembers %s: what the last Evaluation to end well left", got)
	}
}

func TestWhatToRememberComesOnlyFromATaskThatEndedWell(t *testing.T) {
	dir := t.TempDir()
	b := open(t, dir)
	s, err := b.Submit(context.Background(), dataset(t, "a", "b", "c", "d", "e"), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		switch h.Package.Name {
		case "fixture/a":
			return taskboard.Outcome{Answer: "NL", Memory: json.RawMessage(`"a"`)}, nil
		case "fixture/b":
			// It leaves nothing to remember: the next task gets nothing, not a's.
			return taskboard.Outcome{Answer: "NL"}, nil
		case "fixture/c":
			// Its memory is somehow kept, but it fails: never handed on.
			write(t, filepath.Join(dir, s.ID), "memory/3.json", `"c"`)
			return taskboard.Outcome{}, errors.New("broke")
		case "fixture/d":
			// Where its memory goes is taken by a directory: it fails,
			// keeping its answer.
			if err := os.MkdirAll(filepath.Join(dir, s.ID, "memory", "4.json", "taken"), 0o755); err != nil {
				t.Error(err)
			}
			return taskboard.Outcome{Answer: "NL", Memory: json.RawMessage(`"d"`)}, nil
		}
		return taskboard.Outcome{Answer: "NL"}, nil
	}}
	tasks := run(t, b, e)[0].Tasks

	var memories []string
	for _, h := range e.handed {
		memories = append(memories, string(h.Memory))
	}
	if want := []string{"", `"a"`, "", "", ""}; !slices.Equal(memories, want) {
		t.Errorf("memories handed over %q, want %q", memories, want)
	}
	if tasks[3].State != taskboard.Failed || tasks[3].Answer != "NL" || !strings.Contains(tasks[3].Reason, "could not be kept") {
		t.Errorf("task d %+v: want it failed for its memory, keeping its answer", tasks[3])
	}
	if tasks[4].State != taskboard.Unscored {
		t.Errorf("task e %+v: the board goes on after a memory it could not keep", tasks[4])
	}
}

func TestSubmissionsKeepTheirOrderWhateverTheClock(t *testing.T) {
	dir := t.TempDir()
	b := open(t, dir)
	first, err := b.Submit(context.Background(), dataset(t, "a"), "first", "alice")
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.Submit(context.Background(), dataset(t, "b"), "second", "alice")
	if err != nil {
		t.Fatal(err)
	}
	// The clock was set back between the two.
	record := filepath.Join(dir, second.ID, "submission.json")
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var kept taskboard.Submission
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	kept.At = first.At.Add(-time.Hour)
	raw, _ = json.Marshal(kept)
	if err := os.WriteFile(record, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	again := open(t, dir)
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		return taskboard.Outcome{Answer: "NL"}, nil
	}}
	run(t, again, e)
	if len(e.handed) != 2 || e.handed[0].Package.Name != "fixture/a" {
		t.Errorf("handed over %+v: the first submitted goes first", e.handed)
	}
	third, err := again.Submit(context.Background(), dataset(t, "c"), "third", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if subs := again.Submissions(); subs[len(subs)-1].ID != third.ID || third.Seq <= second.Seq {
		t.Errorf("a submission after reopening comes %d, after %d", third.Seq, second.Seq)
	}
}

func TestABoardOpenedWhereItIsNamedRelativelyKeepsItsPathsToItself(t *testing.T) {
	t.Chdir(t.TempDir())
	b := open(t, "board")
	if _, err := b.Submit(context.Background(), dataset(t, "a"), "", "alice"); err != nil {
		t.Fatal(err)
	}
	var where string
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		where, _ = filepath.Abs(h.Dir) // as a verifier says where the task is
		return taskboard.Outcome{}, fmt.Errorf("verifier: %s: broke", where)
	}}
	task := run(t, b, e)[0].Tasks[0]
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(where) || strings.Contains(task.Reason, cwd) || !strings.HasPrefix(task.Reason, "verifier: ") {
		t.Errorf("reason %q: without where the board is (in %s)", task.Reason, cwd)
	}
}

func TestSubmissionsAreHandedOverInTurn(t *testing.T) {
	b := open(t, t.TempDir())
	first, err := b.Submit(context.Background(), dataset(t, "a", "b"), "first", "alice")
	if err != nil {
		t.Fatal(err)
	}
	var second taskboard.Submission
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		if h.ID == first.ID+"-1" {
			// submitted while the board is at work; it waits its turn
			var err error
			if second, err = b.Submit(context.Background(), dataset(t, "c"), "second", "bob"); err != nil {
				t.Error(err)
			}
		}
		return taskboard.Outcome{Answer: "NL", Memory: json.RawMessage(`"` + h.Package.Name + `"`)}, nil
	}}
	run(t, b, e)

	var order []string
	for _, h := range e.handed {
		order = append(order, h.Package.Name)
	}
	if want := []string{"fixture/a", "fixture/b", "fixture/c"}; !slices.Equal(order, want) {
		t.Errorf("handed over %v, want %v", order, want)
	}
	if e.handed[2].Memory != nil {
		t.Errorf("the second submission's first task remembers %s: memory stays in its submission", e.handed[2].Memory)
	}
	if !strings.HasPrefix(e.handed[2].ID, second.ID) {
		t.Errorf("Evaluation %s for a task of %s", e.handed[2].ID, second.ID)
	}
}

func TestASubmissionWakesABoardWithNothingToDo(t *testing.T) {
	b := open(t, t.TempDir())
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		return taskboard.Outcome{Answer: "NL"}, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx, e) }()
	time.Sleep(50 * time.Millisecond) // the board waits, with nothing to hand over
	s, err := b.Submit(context.Background(), dataset(t, "a"), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for got, _ := b.Submission(s.ID); got.Tasks[0].State != taskboard.Unscored; got, _ = b.Submission(s.ID) {
		if time.Now().After(deadline) {
			t.Fatalf("a submission to a waiting board is not handed over: %+v", got.Tasks)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Run: %v", err)
	}
}

func TestTheBoardIsKeptAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	b := open(t, dir)
	s, err := b.Submit(context.Background(), dataset(t, "a", "b", "c"), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		if h.Package.Name == "fixture/a" {
			return taskboard.Outcome{Answer: "NL", Memory: json.RawMessage(`"a"`)}, nil
		}
		p.Running()
		cancel() // the host stops while task b is at its Evaluation
		return taskboard.Outcome{}, context.Canceled
	}}
	if err := b.Run(ctx, e); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "0123456789abcdef.part"), 0o755); err != nil {
		t.Fatal(err) // a submission left half checked
	}

	again := open(t, dir)
	got, ok := again.Submission(s.ID)
	if !ok {
		t.Fatal("the submission is gone after a restart")
	}
	if got.Tasks[0].State != taskboard.Unscored || got.Tasks[1].State != taskboard.Failed || got.Tasks[2].State != taskboard.Registered {
		t.Fatalf("after a restart %+v: want a answered, b failed, c still registered", got.Tasks)
	}
	if r := got.Tasks[1].Reason; !strings.Contains(r, "stopped") || strings.Contains(r, "context canceled") {
		t.Errorf("task b's reason %q: say it was interrupted, and nothing more when nothing else went wrong", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "0123456789abcdef.part")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a submission left half checked is still there: %v", err)
	}
	e2 := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		return taskboard.Outcome{Answer: "NL"}, nil
	}}
	run(t, again, e2)
	if len(e2.handed) != 1 || e2.handed[0].Package.Name != "fixture/c" || string(e2.handed[0].Memory) != `"a"` {
		t.Errorf("after a restart handed over %+v: want only c, remembering a", e2.handed)
	}
}

func TestAStoppedTaskSaysOnlyWhatElseWentWrong(t *testing.T) {
	for name, c := range map[string]struct {
		err  func(cause error) error
		want string
	}{
		// As evaluation.Evaluation wraps it, and the verifier joins it with nothing.
		"wrapped": {func(cause error) error { return fmt.Errorf("evaluation: scoring: %w", errors.Join(cause, nil)) }, ""},
		"more": {func(cause error) error {
			return fmt.Errorf("evaluation: scoring: %w", errors.Join(cause, errors.New("removing task-5__abc__env, which harbor left running: docker gone")))
		}, ": removing task-5__abc__env, which harbor left running: docker gone"},
	} {
		b := open(t, t.TempDir())
		s, err := b.Submit(context.Background(), dataset(t, "a"), "", "alice")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
			cancel()
			return taskboard.Outcome{}, c.err(context.Cause(ctx))
		}}
		if err := b.Run(ctx, e); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: Run: %v", name, err)
		}
		got, _ := b.Submission(s.ID)
		if r := got.Tasks[0].Reason; !strings.HasPrefix(r, "the Task Board stopped") || strings.TrimPrefix(r, "the Task Board stopped, ending the task's Evaluation unfinished") != c.want {
			t.Errorf("%s: reason %q, want the stop and %q", name, r, c.want)
		}
	}
}

func TestATaskLeftAtItsEvaluationFailsWhenTheBoardReopens(t *testing.T) {
	dir := t.TempDir()
	b := open(t, dir)
	s, err := b.Submit(context.Background(), dataset(t, "a", "b"), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	// The process ends at once while task a is answered and being scored.
	record := filepath.Join(dir, s.ID, "submission.json")
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var kept taskboard.Submission
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	kept.Tasks[0].State, kept.Tasks[0].Answer = taskboard.Answered, "NL"
	raw, _ = json.Marshal(kept)
	if err := os.WriteFile(record, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	got, _ := open(t, dir).Submission(s.ID)
	if got.Tasks[0].State != taskboard.Failed || got.Tasks[0].Answer != "NL" || got.Tasks[1].State != taskboard.Registered {
		t.Errorf("after reopening %+v: want a failed, keeping its answer, and b registered", got.Tasks)
	}
	raw, _ = os.ReadFile(record)
	if !strings.Contains(string(raw), `"failed"`) {
		t.Error("the failure is not kept")
	}
}

func TestRunStopsWhenItCannotKeepWhereTheTasksAre(t *testing.T) {
	dir := t.TempDir()
	b := open(t, dir)
	s, err := b.Submit(context.Background(), dataset(t, "a", "b"), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	e := &evaluation{answer: func(h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
		if err := os.RemoveAll(filepath.Join(dir, s.ID)); err != nil {
			t.Error(err)
		}
		return taskboard.Outcome{Answer: "NL"}, nil
	}}
	err = b.Run(context.Background(), e)
	if err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v, want it to stop on the record it could not keep", err)
	}
	if got, _ := b.Submission(s.ID); got.Tasks[0].State != taskboard.HandedOver {
		t.Errorf("task a shows %s: what the board shows is what it kept, handed over", got.Tasks[0].State)
	}
	if len(e.handed) != 1 {
		t.Errorf("handed over %d tasks after a record could not be kept", len(e.handed))
	}
}

// zipOf zips the files, by their names in the archive; a name ending in /
// is a directory.
func zipOf(t *testing.T, files map[string]string, links ...string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range links {
		h := &zip.FileHeader{Name: name}
		h.SetMode(fs.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("../../outside")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

// zipOfOrdered zips files, then each of more in turn, empty; a name ending in
// / is a directory.
func zipOfOrdered(t *testing.T, files map[string]string, more ...string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range append(slices.Sorted(maps.Keys(files)), more...) {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[n])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

// filesOf reads every file in dir, by its slash-separated path under prefix.
func filesOf(t *testing.T, dir, prefix string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		text, err := os.ReadFile(path)
		out[prefix+filepath.ToSlash(rel)] = string(text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var enough = taskboard.Limits{Bytes: 1 << 20, Entries: 100}

func submitZip(b *taskboard.Board, r *bytes.Reader, name string) (taskboard.Submission, error) {
	return b.SubmitZip(context.Background(), r, r.Size(), name, "alice", enough)
}

func TestAZippedSubmissionIsRegistered(t *testing.T) {
	ds := dataset(t, "a", "scored-b")
	b := open(t, t.TempDir())

	wrapped := filesOf(t, ds, "countries/")
	wrapped["./"] = ""         // the archive's own top, as some zipping tools write it
	wrapped["countries/"] = "" // the directory's own entry, as zipping tools write it
	wrapped["./__MACOSX/countries/._b"] = "resource fork"
	wrapped["countries/a/"] = ""
	wrapped["__MACOSX/countries/._a"] = "resource fork"
	s, err := submitZip(b, zipOf(t, wrapped), "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "countries" || len(s.Tasks) != 2 || !s.Tasks[1].Scored {
		t.Errorf("a dataset in a directory: %+v, want it named after the directory", s)
	}

	bare, err := submitZip(b, zipOf(t, filesOf(t, ds, "")), "")
	if !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "named") {
		t.Errorf("a dataset at the archive's top, unnamed: %+v, %v", bare, err)
	}
	if bare, err = submitZip(b, zipOf(t, filesOf(t, ds, "")), "given"); err != nil || bare.Name != "given" {
		t.Errorf("a dataset at the archive's top, named: %+v, %v", bare, err)
	}

	task := filepath.Join(ds, "a")
	for _, prefix := range []string{"", "folder/"} {
		alone, err := submitZip(b, zipOf(t, filesOf(t, task, prefix)), "")
		if err != nil || alone.Name != "fixture/a" || len(alone.Tasks) != 1 || alone.Tasks[0].Dir != "." {
			t.Errorf("a task alone at %q: %+v, %v", prefix, alone, err)
		}
	}
}

func TestNamesOneOnlyByCaseAreRefusedWhereTheyAreOne(t *testing.T) {
	probe := t.TempDir()
	write(t, probe, "Case", "")
	if _, err := os.Stat(filepath.Join(probe, "case")); err != nil {
		t.Skip("names differing only in case are two names here")
	}
	task := t.TempDir()
	writeTask(t, task, "a")
	files := filesOf(t, task, "")
	b := open(t, t.TempDir())
	for name, more := range map[string][]string{
		"a file twice":               {"Instruction.md"},
		"a file, then its directory": {"Environment/Dockerfile/x"},
		"a directory, then its file": {"environment/data/", "Environment/Data"},
	} {
		if _, err := submitZip(b, zipOfOrdered(t, files, more...), ""); !errors.Is(err, taskboard.ErrRefused) {
			t.Errorf("%s by case: %v", name, err)
		}
	}
}

func TestAZipIsReadByItsNamesCleaned(t *testing.T) {
	task := t.TempDir()
	writeTask(t, task, "a")
	b := open(t, t.TempDir())
	// Names that stay inside the archive, written the long way round.
	for _, prefix := range []string{"w/../t/", "w//", "./w/", "w/./../"} {
		got, err := submitZip(b, zipOf(t, filesOf(t, task, prefix)), "")
		if err != nil || got.Name != "fixture/a" || len(got.Tasks) != 1 || got.Tasks[0].Dir != "." {
			t.Errorf("every entry under %q: %+v, %v; want the task alone, inside its directory", prefix, got, err)
		}
	}
}

func TestAZipReachingOutsideIsRefused(t *testing.T) {
	task := t.TempDir()
	writeTask(t, task, "a")
	files := filesOf(t, task, "")
	boardDir := t.TempDir()
	b := open(t, boardDir)
	for name, extra := range map[string]map[string]string{
		"parent":    {"../escaped.txt": "out"},
		"absolute":  {"/abs.txt": "out"},
		"backslash": {`environment\..\..\x.txt`: "out"},
		// inside the archive on Windows, a file named so elsewhere: either way, not a name to write
		"backslash inside": {`environment\inside.txt`: "in"},
	} {
		all := maps.Clone(files)
		maps.Copy(all, extra)
		if _, err := submitZip(b, zipOf(t, all), ""); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "not a path inside") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Every entry in one directory reaching outside: refused, not taken for a wrapper.
	for _, prefix := range []string{"../", `a\b/`} {
		if _, err := submitZip(b, zipOf(t, filesOf(t, task, prefix)), ""); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "not a path inside") {
			t.Errorf("every entry under %q: %v", prefix, err)
		}
	}
	fileThenDir := maps.Clone(files)
	fileThenDir["environment/data"] = "a file"
	fileThenDir["environment/data/inside.csv"] = "x\n"
	if _, err := submitZip(b, zipOf(t, fileThenDir), ""); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "both as a file and as a directory") {
		t.Errorf("a file where the archive puts a directory: %v", err)
	}
	if _, err := submitZip(b, zipOfOrdered(t, files, "environment/data/", "environment/data"), ""); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "both as a file and as a directory") {
		t.Errorf("a directory where the archive puts a file: %v", err)
	}
	if _, err := submitZip(b, zipOf(t, files, "environment/link"), ""); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "neither a directory nor a regular file") {
		t.Errorf("a link: %v", err)
	}
	r := zipOf(t, files)
	if _, err := b.SubmitZip(context.Background(), r, r.Size(), "", "alice", taskboard.Limits{Bytes: int64(len(data)), Entries: 100}); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "more than the board takes") {
		t.Errorf("an archive larger than the limit: %v", err)
	}
	if _, err := b.SubmitZip(context.Background(), r, r.Size(), "", "alice", taskboard.Limits{Bytes: 1 << 20, Entries: len(files) - 1}); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "entries") {
		t.Errorf("an archive of more entries than the limit: %v", err)
	}
	if _, err := submitZip(b, zipOfOrdered(t, files, "instruction.md"), ""); !errors.Is(err, taskboard.ErrRefused) || !strings.Contains(err.Error(), "twice") {
		t.Errorf("an archive holding a file twice: %v", err)
	}
	if _, err := b.SubmitZip(context.Background(), bytes.NewReader([]byte("not a zip")), 9, "", "alice", enough); !errors.Is(err, taskboard.ErrRefused) {
		t.Error("what is not a zip was registered")
	}
	if got := b.Submissions(); len(got) != 0 {
		t.Errorf("submissions %+v after refusals", got)
	}
	assertOnlyCache(t, boardDir)
	if _, err := os.Stat(filepath.Join(filepath.Dir(boardDir), "escaped.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file was written outside the board: %v", err)
	}
}
