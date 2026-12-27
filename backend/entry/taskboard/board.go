// Package taskboard is the Task Board (blueprint object 58): where external
// test tasks come in. People submit a Harbor task, or a dataset of them; the
// board fetches and checks every task before it registers the submission,
// hands the tasks over to an Evaluation one at a time, in order, each with
// what the last of them before it to end well left to remember, and keeps
// the state and the score of every task for people to see. How a task is
// answered and scored is the Evaluation's; the board only shows it.
package taskboard

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"entry/taskpack"
)

// State is where a task is.
type State string

const (
	Registered State = "registered"  // checked and registered; not handed over yet
	HandedOver State = "handed-over" // handed over to an Evaluation
	Running    State = "running"     // the Evaluation is at work on it
	Answered   State = "answered"    // answered; not scored yet
	Scored     State = "scored"      // answered and scored by the task's verifier
	Unscored   State = "unscored"    // answered; the task has no verifier
	Failed     State = "failed"      // the Evaluation did not end with a score, or with an answer to a task without a verifier
)

// Over reports whether a task in state s is done with, one way or another.
func (s State) Over() bool { return s == Scored || s == Unscored || s == Failed }

// Handover is a task handed over to an Evaluation.
type Handover struct {
	ID         string           // the Evaluation's: one run's, never handed over again
	Submission string           // the ID of the submission the task is of: its tasks share it
	Dir        string           // the task's directory, a Harbor task
	Package    taskpack.Package // what the task says of itself
	Sources    []string         // the data sources it may read: all of its package's
	// Memory is what the Evaluation of the last task before it in its
	// submission to end well left to remember, as it gave it; nil if none
	// did, or it left nothing. The board keeps it and hands it on, and never
	// reads it.
	Memory json.RawMessage
}

// Outcome is how an Evaluation ended.
type Outcome struct {
	Answer string          // the answer, as delivered at the task's artifact
	Memory json.RawMessage // what to remember, for the next task; nil for nothing
	Scored bool            // whether the task's verifier scored the answer
	Reward float64         // the verifier's reward, if Scored
}

// Progress is told how an Evaluation goes.
type Progress interface {
	Running()               // the Evaluation is at work
	Answered(answer string) // it has the answer, and goes on to score it
}

// Evaluation answers a task handed over, and scores the answer if the task
// has a verifier. It ends with ctx.
type Evaluation interface {
	Evaluate(ctx context.Context, h Handover, p Progress) (Outcome, error)
}

// Submission is what one person submitted at once: one task, or a dataset of
// them, in the order they are handed over.
type Submission struct {
	ID    string    `json:"id"`
	Seq   int64     `json:"seq"` // its place in the order submissions came in, as the board counts them
	Name  string    `json:"name"`
	By    string    `json:"by"` // who submitted it
	At    time.Time `json:"at"`
	Tasks []Task    `json:"tasks"`
}

// Task is a task of a submission, and where it is.
type Task struct {
	Dir      string `json:"dir"` // its directory in the submission; "." for a task submitted alone
	Name     string `json:"name"`
	TaskType string `json:"task_type"`
	Level    string `json:"level,omitempty"`
	Scored   bool   `json:"scored"` // whether it has a verifier

	State      State     `json:"state"`
	Evaluation string    `json:"evaluation,omitempty"` // the ID of the Evaluation it was handed over to
	Answer     string    `json:"answer,omitempty"`
	Reward     *float64  `json:"reward,omitempty"` // set once Scored
	Reason     string    `json:"reason,omitempty"` // why it failed
	Updated    time.Time `json:"updated"`
}

// ErrRefused is wrapped by the error of a submission the board refuses for
// what it is: one not said who submits it, not a Harbor task or dataset, an
// archive or directory holding what the board does not take, or a task not
// whole, whose files cannot be downloaded or do not match. The board failing
// to keep it is another error, except while fetching a task's files: what
// went wrong there is not told apart, and the reason says what it was.
var ErrRefused = errors.New("taskboard: the submission is refused")

// A submission's directory in the board's: the tasks as submitted, with what
// was fetched for them, its record, and what each Evaluation of its tasks
// left to remember, by the task's number. A submission still being checked
// is in its ID with partSuffix.
const (
	tasksDir   = "tasks"
	recordFile = "submission.json"
	memoryDir  = "memory"
	cacheDir   = ".cache" // the files downloaded for every submission, by checksum
	partSuffix = ".part"
)

// interrupted is why a task the board left at an Evaluation, when it last
// stopped, failed: an Evaluation's ID is one run's, so it is not run again.
const interrupted = "the Task Board stopped while the task was at its Evaluation, which did not end"

// stopped is why a task failed whose Evaluation the board ended as it
// stopped.
const stopped = "the Task Board stopped, ending the task's Evaluation unfinished"

// Board keeps the submissions in a directory of its own.
type Board struct {
	dir    string
	client *http.Client

	mu   sync.Mutex
	subs []*Submission // in the order they came in
	seq  int64         // the Seq of the last submission
	wake chan struct{} // a new submission came in
	// kept is why the first record that could not be kept since Run last
	// looked could not be; Run stops on it.
	kept error
}

// Open opens the board kept in dir, making it if there is none. A task its
// last run left at an Evaluation has failed, and is kept so; a submission
// left half checked is removed. Files are downloaded with client.
func Open(dir string, client *http.Client) (*Board, error) {
	// Absolute, as what others say of the board's files is: so that said
	// leaves where it is out of what they say.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	b := &Board{dir: dir, client: client, wake: make(chan struct{}, 1)}
	for _, e := range entries {
		switch name := e.Name(); {
		case strings.HasSuffix(name, partSuffix):
			if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
				return nil, err
			}
		case validID(name):
			s, err := b.load(name)
			if err != nil {
				return nil, err
			}
			b.subs = append(b.subs, s)
			b.seq = max(b.seq, s.Seq)
		}
	}
	slices.SortFunc(b.subs, func(x, y *Submission) int { return cmp.Compare(x.Seq, y.Seq) })
	return b, nil
}

func (b *Board) load(id string) (*Submission, error) {
	data, err := os.ReadFile(filepath.Join(b.dir, id, recordFile))
	if err != nil {
		return nil, err
	}
	var s Submission
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("taskboard: %s: %w", id, err)
	}
	if s.ID != id {
		return nil, fmt.Errorf("taskboard: %s holds the record of %q", id, s.ID)
	}
	changed := false
	for i := range s.Tasks {
		if t := &s.Tasks[i]; t.State != Registered && !t.State.Over() {
			t.State, t.Reason, t.Updated = Failed, interrupted, time.Now()
			changed = true
		}
	}
	if changed {
		if err := b.save(&s); err != nil {
			return nil, err
		}
	}
	return &s, nil
}

// Submissions returns every submission, in the order they came in.
func (b *Board) Submissions() []Submission {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Submission, len(b.subs))
	for i, s := range b.subs {
		out[i] = s.clone()
	}
	return out
}

// Submission returns the submission with the given ID, and whether there is
// one.
func (b *Board) Submission(id string) (Submission, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.subs {
		if s.ID == id {
			return s.clone(), true
		}
	}
	return Submission{}, false
}

func (s *Submission) clone() Submission {
	c := *s
	c.Tasks = slices.Clone(s.Tasks)
	return c
}

// Submit registers the Harbor task, or dataset of tasks, in dir, as by
// submits it under name: it copies it into the board, and registers it once
// every task in it is fetched and checked. A dataset is a directory of tasks,
// handed over in the order of their directories' names; whatever else it
// holds is not a task, and is left alone, as Harbor does. When name is empty,
// a task submitted alone is named after itself, and a dataset after its
// directory. Submit refuses the submission, saying why for each task, if any
// task is not whole.
func (b *Board) Submit(ctx context.Context, dir, name, by string) (Submission, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Submission{}, err
	}
	return b.submit(ctx, name, filepath.Base(abs), by, func(tasks string) error {
		if err := plain(abs); err != nil {
			return err
		}
		return os.CopyFS(tasks, os.DirFS(abs))
	})
}

// plain refuses dir unless it holds only directories and regular files: a
// link would keep pointing outside the board once copied in.
func plain(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			rel, _ := filepath.Rel(dir, path)
			return fmt.Errorf("%w: %s is neither a directory nor a regular file", ErrRefused, filepath.ToSlash(rel))
		}
		return nil
	})
}

// submit registers what put puts in the directory it is given, which does
// not exist yet; put wraps ErrRefused around what it refuses. A dataset is
// named folder, the name of the directory it was submitted in, if name is
// empty.
func (b *Board) submit(ctx context.Context, name, folder, by string, put func(tasks string) error) (Submission, error) {
	if strings.TrimSpace(by) == "" {
		return Submission{}, fmt.Errorf("%w: it must say who submits it", ErrRefused)
	}
	id := newID()
	part := filepath.Join(b.dir, id+partSuffix)
	if err := os.Mkdir(part, 0o755); err != nil {
		return Submission{}, err
	}
	defer os.RemoveAll(part) // a no-op once registered
	if err := put(filepath.Join(part, tasksDir)); err != nil {
		return Submission{}, fmt.Errorf("taskboard: %w", err)
	}
	s, err := b.check(ctx, part, name, folder)
	if err != nil {
		return Submission{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s.ID, s.Seq, s.By, s.At = id, b.seq+1, by, time.Now()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return Submission{}, err
	}
	if err := os.WriteFile(filepath.Join(part, recordFile), data, 0o644); err != nil {
		return Submission{}, err
	}
	if err := os.Rename(part, filepath.Join(b.dir, id)); err != nil {
		return Submission{}, err
	}
	b.seq = s.Seq
	b.subs = append(b.subs, s)
	select {
	case b.wake <- struct{}{}:
	default:
	}
	return s.clone(), nil
}

// check fetches and checks every task in part's tasks, and returns the
// submission they make, not yet named for who submitted it, or when.
func (b *Board) check(ctx context.Context, part, name, folder string) (*Submission, error) {
	root := filepath.Join(part, tasksDir)
	dirs, err := taskDirs(root)
	if err != nil {
		return nil, err
	}
	s := &Submission{Name: name}
	var problems []error
	for _, d := range dirs {
		p, err := b.fetch(ctx, filepath.Join(root, d))
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", d, err))
			continue
		}
		s.Tasks = append(s.Tasks, Task{Dir: d, Name: p.Name, TaskType: p.TaskType, Level: p.Level, Scored: p.Scored, State: Registered, Updated: time.Now()})
	}
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if err := errors.Join(problems...); err != nil {
		// Said without where the board keeps it.
		return nil, fmt.Errorf("%w:\n%s", ErrRefused, b.said(strings.ReplaceAll(err.Error(), root+string(filepath.Separator), "")))
	}
	switch {
	case s.Name != "":
	case dirs[0] == ".":
		s.Name = s.Tasks[0].Name
	case folder != "":
		s.Name = folder
	default:
		return nil, fmt.Errorf("%w: a dataset must be named", ErrRefused)
	}
	return s, nil
}

// fetch downloads what the task in dir lists and does not hold, checks every
// file of it, and reads it.
func (b *Board) fetch(ctx context.Context, dir string) (taskpack.Package, error) {
	if err := taskpack.Fetch(ctx, b.client, dir, filepath.Join(b.dir, cacheDir), nil); err != nil {
		return taskpack.Package{}, err
	}
	return taskpack.Load(dir)
}

// taskDirs returns the tasks in root: "." if root is a task, or else the
// directories in it that are, by name.
func taskDirs(root string) ([]string, error) {
	if isTask(root) {
		return []string{"."}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && isTask(filepath.Join(root, e.Name())) {
			dirs = append(dirs, e.Name())
		}
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("%w: it is neither a Harbor task nor a dataset of them: no task.toml", ErrRefused)
	}
	return dirs, nil // os.ReadDir sorts by name
}

func isTask(dir string) bool {
	fi, err := os.Lstat(filepath.Join(dir, "task.toml"))
	return err == nil && fi.Mode().IsRegular()
}

// Run hands the registered tasks over to e, one at a time, the submissions in
// the order they came in, and each submission's tasks in its order, until ctx
// ends. A task gets what the last Evaluation of its submission to end well
// left to remember: one failing does not stop the tasks after it. Run fails
// if a record or a memory cannot be kept, as the board could then no longer
// say where its tasks are.
func (b *Board) Run(ctx context.Context, e Evaluation) error {
	for {
		s, i, ok := b.next()
		if !ok {
			select {
			case <-ctx.Done():
				return context.Cause(ctx)
			case <-b.wake:
				continue
			}
		}
		b.hand(ctx, e, s, i)
		b.mu.Lock()
		err := b.kept
		b.kept = nil
		b.mu.Unlock()
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
	}
}

// next returns the next task to hand over: the first registered one.
func (b *Board) next() (*Submission, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.subs {
		for i, t := range s.Tasks {
			if t.State == Registered {
				return s, i, true
			}
		}
	}
	return nil, 0, false
}

func (b *Board) hand(ctx context.Context, e Evaluation, s *Submission, i int) {
	dir := filepath.Join(b.dir, s.ID, tasksDir, s.Tasks[i].Dir)
	h := Handover{ID: fmt.Sprintf("%s-%d", s.ID, i+1), Submission: s.ID, Dir: dir}
	p, err := taskpack.Load(dir)
	if err == nil {
		h.Memory, err = b.memory(s, i)
	}
	if err != nil {
		b.update(s, i, func(t *Task) { t.State, t.Reason = Failed, b.said(err.Error()) })
		return
	}
	if !b.update(s, i, func(t *Task) { t.State, t.Evaluation = HandedOver, h.ID }) {
		return // the board could not say it is handed over; Run stops
	}
	h.Package = p
	for _, src := range p.DataSources {
		h.Sources = append(h.Sources, src.Name)
	}
	out, err := e.Evaluate(ctx, h, progress{b, s, i})
	if err != nil {
		reason := b.said(err.Error())
		if ctx.Err() != nil {
			reason = stopped
			// What else went wrong, as leaving containers running.
			if more := besides(err, context.Cause(ctx)); len(more) > 0 {
				reason += ": " + b.said(strings.Join(more, "; "))
			}
		}
		b.update(s, i, func(t *Task) { t.State, t.Reason = Failed, reason })
		return
	}
	// The memory is kept before the record says the task ended well, which
	// is what makes the memory count: a memory kept for a task the record
	// does not say so of is never handed on.
	if out.Memory != nil {
		if err := b.keepMemory(s, i, out.Memory); err != nil {
			b.update(s, i, func(t *Task) {
				t.State, t.Answer, t.Reason = Failed, out.Answer, "what its Evaluation left to remember could not be kept: "+b.said(err.Error())
			})
			return
		}
	}
	b.update(s, i, func(t *Task) {
		t.Answer = out.Answer
		if t.State, t.Reward = Unscored, nil; out.Scored {
			t.State, t.Reward = Scored, &out.Reward
		}
	})
}

// memory returns what the last Evaluation of the tasks of s before task i to
// end well left to remember; nil if none did, or it left nothing.
func (b *Board) memory(s *Submission, i int) (json.RawMessage, error) {
	for j := i - 1; j >= 0; j-- {
		if t := s.Tasks[j]; t.State == Scored || t.State == Unscored {
			data, err := os.ReadFile(b.memoryPath(s, j))
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return data, err
		}
	}
	return nil, nil
}

func (b *Board) keepMemory(s *Submission, i int, memory json.RawMessage) error {
	if err := os.MkdirAll(filepath.Join(b.dir, s.ID, memoryDir), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(b.memoryPath(s, i), memory)
}

func (b *Board) memoryPath(s *Submission, i int) string {
	return filepath.Join(b.dir, s.ID, memoryDir, fmt.Sprintf("%d.json", i+1))
}

// besides returns what err says beyond cause: err itself if it does not hold
// cause, and otherwise what the errors it wraps or joins say beyond it, so
// that cause wrapped on the way, as "evaluation: scoring: context canceled",
// says nothing more.
func besides(err, cause error) []string {
	if !errors.Is(err, cause) {
		return []string{err.Error()}
	}
	var more []string
	switch u := err.(type) {
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			more = append(more, besides(e, cause)...)
		}
	case interface{ Unwrap() error }:
		more = besides(u.Unwrap(), cause)
	}
	return more
}

// said is what an error says, as the board tells it: without where the
// board keeps it.
func (b *Board) said(text string) string {
	return strings.ReplaceAll(text, b.dir+string(filepath.Separator), "")
}

// update changes task i of s and keeps the record, reporting whether it
// could; if it could not, the task stays as the record has it, and Run
// stops.
func (b *Board) update(s *Submission, i int, change func(*Task)) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	was := s.Tasks[i]
	change(&s.Tasks[i])
	s.Tasks[i].Updated = time.Now()
	err := b.save(s)
	if err != nil {
		s.Tasks[i] = was
		if b.kept == nil {
			b.kept = err
		}
	}
	return err == nil
}

func (b *Board) save(s *Submission) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(b.dir, s.ID, recordFile), data)
}

type progress struct {
	b *Board
	s *Submission
	i int
}

func (p progress) Running() { p.b.update(p.s, p.i, func(t *Task) { t.State = Running }) }

func (p progress) Answered(answer string) {
	p.b.update(p.s, p.i, func(t *Task) { t.State, t.Answer = Answered, answer })
}

// writeFileAtomic replaces path with data, never leaving a partly written
// file.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return hex.EncodeToString(b[:])
}

// validID reports whether id has the form newID produces, which also keeps it
// from naming a path outside the board.
func validID(id string) bool {
	if len(id) != 16 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}
