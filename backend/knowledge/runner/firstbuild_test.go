package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// builds is a scripted Knowledge Runtime for the gate: the tasks whose work
// is kept, the version a run left the layer at and what is wrong with it, and
// the builds kept. Like a database, it does nothing for a context done.
type builds struct {
	mu       sync.Mutex
	kept     map[string]Build
	saves    int
	work     map[string]bool
	version  string
	problems []string
	stall    bool // the database stalls: reads wait until ctx is done
	// onScope and onUsable, if set, are called as the scope is read and as
	// the layer is judged; onSaved, once a build is kept, its error
	// answering the save, as when the answer is lost.
	onScope, onUsable func()
	onSaved           func(Build) error
	// onSave, if set, is called before a build is kept; its error answers
	// the save, which keeps nothing, as when the write is yet to be made.
	onSave func(Build) error
	// usableErr fails the judging of the layer.
	usableErr error
}

func (s *builds) LoadBuild(ctx context.Context, evaluation string) (Build, bool, error) {
	if err := ctx.Err(); err != nil {
		return Build{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.kept[evaluation]
	return b, ok, nil
}

func (s *builds) SaveBuild(ctx context.Context, b Build) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.onSave != nil {
		if err := s.onSave(b); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept, ok := s.kept[b.Evaluation]
	if b.Revision != kept.Revision+1 {
		return fmt.Errorf("build %s revision %d: %w", b.Evaluation, b.Revision, ErrStaleBuild)
	}
	if kept.State == BuildEnded {
		return fmt.Errorf("build %s: %w", b.Evaluation, ErrEnded)
	}
	if !ok && len(b.Dropped) > 0 || ok && !(slices.Equal(b.Tasks, kept.Tasks) && slices.Equal(b.Dropped, kept.Dropped)) && !Dropping(kept, b) {
		return fmt.Errorf("build %s: %w", b.Evaluation, ErrOtherTasks)
	}
	for _, other := range s.kept {
		if !ok && other.Evaluation != b.Evaluation && slices.ContainsFunc(b.Tasks, func(task string) bool { return slices.Contains(other.Tasks, task) }) {
			return fmt.Errorf("build %s: a task of %s: %w", b.Evaluation, other.Evaluation, ErrTaskTaken)
		}
	}
	if s.kept == nil {
		s.kept = map[string]Build{}
	}
	s.kept[b.Evaluation] = b
	s.saves++
	if s.onSaved != nil {
		return s.onSaved(b)
	}
	return nil
}

func (s *builds) Unkept(ctx context.Context, tasks []string) ([]string, error) {
	if s.stall {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(tasks), func(task string) bool { return s.work[task] }), nil
}

func (s *builds) FirstScope(ctx context.Context, tasks []string) (Scope, error) {
	if s.onScope != nil {
		s.onScope()
	}
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	var sc Scope
	for _, task := range tasks {
		sc.Items = append(sc.Items, item(task+"/c1", "new"))
	}
	return sc, nil
}

func (s *builds) Usable(ctx context.Context, run string, tasks []string) (string, []string, error) {
	if s.onUsable != nil {
		s.onUsable()
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if s.usableErr != nil {
		return "", nil, s.usableErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version, slices.Clone(s.problems), nil
}

func (s *builds) accept(task string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.work == nil {
		s.work = map[string]bool{}
	}
	s.work[task] = true
}

// TestTheSecondRoundWaitsForTheFirstBuild: the build waits for the tasks the
// first round dispatched, and only those, rework not counted again; it starts
// once all their work is kept, runs once however often and however many at
// once it is advanced, and releases the second round with a usable layer.
func TestTheSecondRoundWaitsForTheFirstBuild(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{outcomes: []Outcome{{Version: "v4", Changes: []Change{chg("c1", "T1/c1", "a")}}}}
	s := &space{}
	bs := &builds{version: "v4"}
	g := &Gate{Runner: newRunner(k, s), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T3", "T1", "T2", "T1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1", "T2", "T3"}); err != nil {
		t.Errorf("confirming the same tasks again: %v", err)
	}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1", "T2", "T3", "T4"}); !errors.Is(err, ErrOtherTasks) {
		t.Errorf("confirming other tasks: %v", err)
	}
	bs.accept("T1")
	bs.accept("T1") // reworked
	bs.accept("T2")
	b, err := g.Advance(ctx, "E1")
	if err != nil || b.State != BuildWaiting || b.Released() || len(b.Problems) != 1 || !strings.Contains(b.Problems[0], "T3") {
		t.Fatalf("with T3's work not kept: %+v, %v", b, err)
	}
	if len(s.scopes) != 0 {
		t.Fatal("the build started before the first round's work was kept")
	}
	bs.accept("T3")
	bs.accept("T9") // never dispatched in the first round: not waited for, not organized
	var wg sync.WaitGroup
	results := make([]Build, 5)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = g.Advance(ctx, "E1")
		}()
	}
	wg.Wait()
	if len(s.scopes) != 1 || len(s.scopes[0].Items) != 3 {
		t.Fatalf("the build ran %d times, over %+v; want once, over the three tasks", len(s.scopes), s.scopes)
	}
	b, err = g.Advance(ctx, "E1")
	if err != nil || !b.Released() || b.Version != "v4" || b.Attempt != 1 || b.Run != "first-build/E1/1" {
		t.Fatalf("after the build: %+v, %v", b, err)
	}
	if len(s.scopes) != 1 {
		t.Error("advancing a ready build ran it again")
	}
	if _, err := g.Dispatched(ctx, "E2", []string{"T1"}); !errors.Is(err, ErrTaskTaken) {
		t.Errorf("another Evaluation dispatching E1's T1: %v", err)
	}
	if other, err := g.Dispatched(ctx, "E2", []string{"T9"}); err != nil || other.State != BuildWaiting {
		t.Errorf("another Evaluation's build: %+v, %v", other, err)
	}
}

// TestADroppedTaskIsNotWaitedFor: a task of the first round Task Agents
// dropped is waited for no longer, and the build starts once the rest's work
// is kept; dropping it again, or one never dispatched, changes nothing; a
// build that started refuses a task dropped; one left waiting for no task
// never starts. The first round is what it was confirmed as, the tasks
// dropped with the rest. Tasks dropped together are dropped in one revision.
func TestADroppedTaskIsNotWaitedFor(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{outcomes: []Outcome{{Version: "v4", Changes: []Change{chg("c1", "T1/c1", "a")}}}}
	s := &space{}
	bs := &builds{version: "v4"}
	g := &Gate{Runner: newRunner(k, s), Builds: bs}
	must(t, errOf(g.Dispatched(ctx, "E1", []string{"T1", "T2"})))
	bs.accept("T1")
	if b, err := g.Dropped(ctx, "E1", "T2"); err != nil || !slices.Equal(b.Tasks, []string{"T1"}) {
		t.Fatalf("dropping T2: %+v, %v", b, err)
	}
	for _, task := range []string{"T2", "T9"} {
		if b, err := g.Dropped(ctx, "E1", task); err != nil || !slices.Equal(b.Tasks, []string{"T1"}) {
			t.Errorf("dropping %s, not waited for: %+v, %v", task, b, err)
		}
	}
	if b, err := g.Dispatched(ctx, "E1", []string{"T2", "T1"}); err != nil || !slices.Equal(b.Tasks, []string{"T1"}) {
		t.Errorf("confirming the first round again, T2 dropped: %+v, %v", b, err)
	}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); !errors.Is(err, ErrOtherTasks) {
		t.Errorf("confirming a first round of T1 alone: %v", err)
	}
	b, err := g.Advance(ctx, "E1")
	if err != nil || !b.Released() || len(s.scopes) != 1 {
		t.Fatalf("with T2 dropped and T1's work kept: %+v, %v", b, err)
	}
	if _, err := g.Dropped(ctx, "E1", "T1"); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("dropping a task of a build that started: %v", err)
	}

	must(t, errOf(g.Dispatched(ctx, "E2", []string{"T5", "T6"})))
	saves := bs.saves
	if b, err := g.Dropped(ctx, "E2", "T5", "T6"); err != nil || len(b.Tasks) != 0 || bs.saves != saves+1 {
		t.Errorf("dropping two tasks: %+v, %v, %d revisions", b, err, bs.saves-saves)
	}
	if b, err := g.Advance(ctx, "E2"); err != nil || b.State != BuildWaiting || len(b.Problems) != 1 || len(s.scopes) != 1 {
		t.Errorf("a build waiting for no task: %+v, %v, %d runs", b, err, len(s.scopes))
	}
}

func errOf(_ Build, err error) error { return err }

// TestAnEndedBuildIsNeverTriedAgain: an Evaluation ended before its first
// build released the second round ends the build in one revision, the
// attempts and why the last failed kept, whether it waited or failed; ended,
// it is never advanced, tried again nor dropped from, nor ended again. A
// build ready is left as it is; one an attempt is being made at, to it.
func TestAnEndedBuildIsNeverTriedAgain(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{outcomes: []Outcome{{Version: "v2"}, {Version: "v3", Changes: []Change{chg("c1", "T1/c1", "a")}}}}
	s := &space{}
	bs := &builds{problems: []string{"no concept is in effect"}, work: map[string]bool{"T1": true}}
	g := &Gate{Runner: newRunner(k, s), Builds: bs}
	must(t, errOf(g.Dispatched(ctx, "E1", []string{"T1"})))
	failed, err := g.Advance(ctx, "E1")
	if err != nil || failed.State != BuildFailed {
		t.Fatalf("the build: %+v, %v", failed, err)
	}
	saves := bs.saves
	ended, err := g.Ended(ctx, "E1")
	if err != nil || ended.State != BuildEnded || ended.Released() || ended.Attempt != 1 || ended.Run != failed.Run ||
		!slices.Equal(ended.Problems, failed.Problems) || ended.Revision != failed.Revision+1 || bs.saves != saves+1 {
		t.Fatalf("ending a failed build: %+v, %v, %d revisions", ended, err, bs.saves-saves)
	}
	// The layer usable now, by what was organized beside the main line, the
	// build stays ended, and the second round is not released.
	bs.version, bs.problems = "v3", nil
	for name, got := range map[string]func() (Build, error){
		"advanced":    func() (Build, error) { return g.Advance(ctx, "E1") },
		"tried again": func() (Build, error) { return g.Retry(ctx, ended, 0) },
		"ended again": func() (Build, error) { return g.Ended(ctx, "E1") },
	} {
		if b, err := got(); err != nil || b.State != BuildEnded || b.Released() || b.Revision != ended.Revision {
			t.Errorf("an ended build %s: %+v, %v", name, b, err)
		}
	}
	if _, err := g.Dropped(ctx, "E1", "T1"); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("dropping a task of an ended build: %v", err)
	}
	if len(s.scopes) != 1 || bs.saves != saves+1 {
		t.Errorf("an ended build ran %d times, kept %d revisions since", len(s.scopes), bs.saves-saves)
	}

	// Waiting: ended before it started, it never starts.
	must(t, errOf(g.Dispatched(ctx, "E2", []string{"T2"})))
	if b, err := g.Ended(ctx, "E2"); err != nil || b.State != BuildEnded {
		t.Fatalf("ending a waiting build: %+v, %v", b, err)
	}
	bs.accept("T2")
	if b, err := g.Advance(ctx, "E2"); err != nil || b.State != BuildEnded || len(s.scopes) != 1 {
		t.Errorf("an ended build advanced, its work kept: %+v, %v, ran %d times", b, err, len(s.scopes))
	}

	// Ready: it holds no work back, and is left as it is.
	must(t, errOf(g.Dispatched(ctx, "E3", []string{"T3"})))
	bs.accept("T3")
	ready, err := g.Advance(ctx, "E3")
	if err != nil || !ready.Released() {
		t.Fatalf("the build: %+v, %v", ready, err)
	}
	if b, err := g.Ended(ctx, "E3"); err != nil || !b.Released() || b.Revision != ready.Revision {
		t.Errorf("ending a ready build: %+v, %v", b, err)
	}

	// Building, an attempt being made at it here: left to the attempt.
	must(t, errOf(g.Dispatched(ctx, "E4", []string{"T4"})))
	building, _, _ := bs.LoadBuild(ctx, "E4")
	must(t, g.attempt(ctx, &building))
	g.Runner.claim(building.Run)
	if b, err := g.Ended(ctx, "E4"); !errors.Is(err, ErrBuilding) || b.State != BuildRunning || b.Revision != building.Revision {
		t.Errorf("ending a build an attempt is made at: %+v, %v", b, err)
	}
	g.Runner.release(building.Run)

	// Not kept, a build is not told ended.
	must(t, errOf(g.Dispatched(ctx, "E5", []string{"T5"})))
	bs.onSave = func(Build) error { bs.onSave = nil; return errors.New("the database is gone") }
	if b, err := g.Ended(ctx, "E5"); err == nil || b.State != BuildWaiting {
		t.Errorf("ending, the keeping failing: %+v, %v; want it as found, waiting", b, err)
	}

	if _, err := g.Ended(ctx, "E9"); err == nil {
		t.Error("ending the build of a first round never dispatched")
	}
}

// TestABuildLeftBuildingIsEnded: a build left building with no attempt made
// at it, by a failure of Knowledge Runtime as its run began, or by a
// restart, is ended as the Evaluation ends, its run ended as abandoned, not
// made, so that its work is not held back for good.
func TestABuildLeftBuildingIsEnded(t *testing.T) {
	ctx := context.Background()
	// The run's first record is not kept: the attempt errs, ctx live, and
	// the build stays building.
	k := &knowledge{failSave: 1}
	s := &space{}
	bs := &builds{work: map[string]bool{"T1": true}}
	g := &Gate{Runner: newRunner(k, s), Builds: bs}
	must(t, errOf(g.Dispatched(ctx, "E1", []string{"T1"})))
	if b, err := g.Advance(ctx, "E1"); err == nil || b.State != BuildRunning {
		t.Fatalf("an attempt whose run was not kept: %+v, %v", b, err)
	}
	k.mu.Lock()
	k.failSave = 0 // the disk has room again
	k.mu.Unlock()
	b, err := g.Ended(ctx, "E1")
	if err != nil || b.State != BuildEnded || len(b.Problems) != 1 || !strings.Contains(b.Problems[0], "left building") || len(s.scopes) != 0 {
		t.Fatalf("ending a build left building: %+v, %v; the space was given %v", b, err, s.scopes)
	}
	if rec, ok, _ := k.LoadRun(ctx, b.Run); !ok || rec.Exit.Reason != Abandoned {
		t.Errorf("its run %+v, kept %v; want it abandoned", rec, ok)
	}

	// Its run ended, the build's keeping fails: ended again, the run is
	// found ended, not made, and the build is ended.
	k = &knowledge{failSave: 1}
	s = &space{}
	bs = &builds{work: map[string]bool{"T1": true}}
	g = &Gate{Runner: newRunner(k, s), Builds: bs}
	must(t, errOf(g.Dispatched(ctx, "E1", []string{"T1"})))
	if b, err := g.Advance(ctx, "E1"); err == nil || b.State != BuildRunning {
		t.Fatalf("an attempt whose run was not kept: %+v, %v", b, err)
	}
	k.mu.Lock()
	k.failSave = 0
	k.mu.Unlock()
	bs.onSave = func(b Build) error {
		bs.onSave = nil
		return errors.New("the database is gone")
	}
	if b, err := g.Ended(ctx, "E1"); err == nil || b.State != BuildRunning {
		t.Fatalf("ending, the build's keeping failing: %+v, %v; want it as found, building", b, err)
	}
	if kept, _, _ := bs.LoadBuild(ctx, "E1"); kept.State != BuildRunning {
		t.Fatalf("the build kept %+v; want it still building", kept)
	}
	saved := len(k.saved)
	if b, err := g.Ended(ctx, "E1"); err != nil || b.State != BuildEnded || len(s.scopes) != 0 || len(k.saved) != saved {
		t.Errorf("ended again: %+v, %v; the space was given %v, %d run records kept since", b, err, s.scopes, len(k.saved)-saved)
	}

	// Left by a restart, its run kept running.
	k = &knowledge{}
	bs = &builds{work: map[string]bool{"T1": true}}
	before := &Gate{Runner: newRunner(k, &space{}), Builds: bs}
	must(t, errOf(before.Dispatched(ctx, "E1", []string{"T1"})))
	left, _, _ := bs.LoadBuild(ctx, "E1")
	must(t, before.attempt(ctx, &left))
	gen, err := k.Begin(ctx, left.Run)
	must(t, err)
	must(t, k.SaveRun(ctx, RunRecord{ID: left.Run, Generation: gen, Revision: 1, Budget: budget, Started: t0, State: Running, Layers: []Layer{{Number: 1, Scope: scope(item("T1/c1", "new"))}}}))
	s = &space{}
	after := &Gate{Runner: newRunner(k, s), Builds: bs}
	if b, err := after.Ended(ctx, "E1"); err != nil || b.State != BuildEnded || len(s.scopes) != 0 {
		t.Fatalf("ending a build left by a restart: %+v, %v; the space was given %v", b, err, s.scopes)
	}
	if rec, _, _ := k.LoadRun(ctx, left.Run); rec.Exit.Reason != Abandoned {
		t.Errorf("its run %+v; want it abandoned", rec)
	}
}

// TestAnAttemptMadeAsTheBuildEndsIsNotMade: an attempt whose keeping meets
// the build ended meanwhile is not made: nothing runs, and the build stays
// ended.
func TestAnAttemptMadeAsTheBuildEndsIsNotMade(t *testing.T) {
	ctx := context.Background()
	s := &space{}
	bs := &builds{problems: []string{"no concept is in effect"}, work: map[string]bool{"T1": true}}
	g := &Gate{Runner: newRunner(&knowledge{outcomes: []Outcome{{Version: "v2"}}}, s), Builds: bs}
	must(t, errOf(g.Dispatched(ctx, "E1", []string{"T1"})))
	failed, err := g.Advance(ctx, "E1")
	if err != nil || failed.State != BuildFailed {
		t.Fatalf("the build: %+v, %v", failed, err)
	}
	var ended Build
	bs.onSave = func(b Build) error {
		if b.State == BuildRunning {
			bs.onSave = nil
			var err error
			ended, err = g.Ended(ctx, "E1")
			must(t, err)
		}
		return nil
	}
	if b, err := g.Retry(ctx, failed, 0); err != nil || b.State != BuildEnded || b.Revision != ended.Revision {
		t.Errorf("an attempt made as the build ended: %+v, %v; want the build as it ended", b, err)
	}
	if kept, _, _ := bs.LoadBuild(ctx, "E1"); kept.State != BuildEnded || kept.Revision != ended.Revision || len(s.scopes) != 1 {
		t.Errorf("kept %+v; the build ran %d times", kept, len(s.scopes))
	}
}

// TestAFirstBuildThatLeavesNoUsableLayerFails: a build whose run ends
// without a usable layer, or is stopped by a failure, fails, saying why, and
// does not release the second round; tried again, it runs as a run of its
// own, and releases it once the layer is usable.
func TestAFirstBuildThatLeavesNoUsableLayerFails(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{outcomes: []Outcome{{Version: "v2"}, {Version: "v3", Changes: []Change{chg("c1", "T1/c1", "a")}}}}
	s := &space{}
	bs := &builds{problems: []string{"no concept is in effect"}}
	g := &Gate{Runner: newRunner(k, s), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	bs.accept("T1")
	b, err := g.Advance(ctx, "E1")
	if err != nil || b.State != BuildFailed || b.Released() || !slices.Equal(b.Problems, []string{"no concept is in effect"}) {
		t.Fatalf("a build leaving no usable layer: %+v, %v", b, err)
	}
	if again, _ := g.Advance(ctx, "E1"); again.State != BuildFailed || len(s.scopes) != 1 {
		t.Errorf("advancing a failed build: %+v, ran %d times", again, len(s.scopes))
	}
	failed := b
	if at, err := g.Retry(ctx, failed, 1); err != nil || at.Revision != failed.Revision || len(s.scopes) != 1 {
		t.Errorf("trying again a build that made the most attempts: %+v, %v, ran %d times", at, err, len(s.scopes))
	}
	again, err := g.Retry(ctx, failed, 3)
	if err != nil || again.State != BuildFailed || again.Attempt != 2 || len(s.scopes) != 2 {
		t.Fatalf("tried again, the layer still not usable: %+v, %v", again, err)
	}
	// Found failed by one who tried it again meanwhile, failing again: as it
	// is kept, not tried a third time.
	if at, err := g.Retry(ctx, failed, 0); err != nil || at.Revision != again.Revision || len(s.scopes) != 2 {
		t.Errorf("trying again revision %d of a build kept at %d: %+v, %v, ran %d times", failed.Revision, again.Revision, at, err, len(s.scopes))
	}
	bs.version, bs.problems = "v3", nil
	b, err = g.Retry(ctx, again, 3)
	if err != nil || !b.Released() || b.Attempt != 3 || b.Run != "first-build/E1/3" || b.Version != "v3" {
		t.Fatalf("tried a third time: %+v, %v", b, err)
	}
	if at, err := g.Retry(ctx, b, 0); err != nil || at.Revision != b.Revision || len(s.scopes) != 3 {
		t.Errorf("trying a ready build again: %+v, %v, ran %d times", at, err, len(s.scopes))
	}

	k = &knowledge{failOut: errors.New("the database is gone")}
	bs = &builds{work: map[string]bool{"T1": true}}
	g = &Gate{Runner: newRunner(k, &space{}), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	b, err = g.Advance(ctx, "E1")
	if err != nil || b.State != BuildFailed || len(b.Problems) == 0 || !strings.Contains(b.Problems[0], string(Failed)) {
		t.Errorf("a build whose run failed: %+v, %v", b, err)
	}
}

// TestAFirstBuildIsTakenUpAfterARestart: a build left building by a restart
// is taken up by the next advance: the run it left is ended as abandoned,
// and the build fails, to be tried again, rather than run twice at once.
func TestAFirstBuildIsTakenUpAfterARestart(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{}
	bs := &builds{work: map[string]bool{"T1": true}}
	before := &Gate{Runner: newRunner(k, &space{}), Builds: bs}
	if _, err := before.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	b, _, _ := bs.LoadBuild(ctx, "E1")
	if err := before.attempt(ctx, &b); err != nil {
		t.Fatal(err)
	}
	// The attempt began its run and kept it running, then the service
	// stopped.
	gen, err := k.Begin(ctx, b.Run)
	must(t, err)
	must(t, k.SaveRun(ctx, RunRecord{ID: b.Run, Generation: gen, Revision: 1, Budget: budget, Started: t0, State: Running, Layers: []Layer{{Number: 1, Scope: scope(item("T1/c1", "new"))}}}))

	s := &space{}
	after := &Gate{Runner: newRunner(k, s), Builds: bs}
	b, err = after.Advance(ctx, "E1")
	if err != nil || b.State != BuildFailed || !strings.Contains(b.Problems[0], string(Abandoned)) || len(s.scopes) != 0 {
		t.Fatalf("taken up after a restart: %+v, %v; the space was given %v", b, err, s.scopes)
	}
}

// TestAFirstBuildReleasesTheVersionItWasJudgedAt: the second round is
// released at the version the layer was judged usable at, not one the run
// says it ended at.
func TestAFirstBuildReleasesTheVersionItWasJudgedAt(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{outcomes: []Outcome{{Version: "v4", Changes: []Change{chg("c1", "T1/c1", "a")}}}}
	bs := &builds{work: map[string]bool{"T1": true}, version: "v3"}
	g := &Gate{Runner: newRunner(k, &space{}), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	if b, err := g.Advance(ctx, "E1"); err != nil || !b.Released() || b.Version != "v3" {
		t.Errorf("released %+v, %v; want at v3, the version judged usable", b, err)
	}
}

// TestACancelledFirstBuildIsKeptFailed: a build whose run is cancelled by
// the caller is kept failed, saying so, to be tried again; not left building.
func TestACancelledFirstBuildIsKeptFailed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &space{work: func(ctx context.Context, _ int) error {
		cancel()
		return ctx.Err()
	}}
	bs := &builds{work: map[string]bool{"T1": true}}
	g := &Gate{Runner: newRunner(&knowledge{}, s), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	if b, err := g.Advance(ctx, "E1"); err != nil || b.State != BuildFailed || !strings.Contains(b.Problems[0], string(Cancelled)) {
		t.Errorf("cancelled: %+v, %v", b, err)
	}
	if kept, _, _ := bs.LoadBuild(context.Background(), "E1"); kept.State != BuildFailed {
		t.Errorf("kept %+v: want it failed, to be tried again", kept)
	}
}

// TestABuildCancelledAsItsRunIsKeptIsKeptFailed: a build whose caller
// cancels while its run's record is being kept is kept failed all the same,
// to be tried again: a run kept is taken up and ended as abandoned, not run
// again; one never kept never ran.
func TestABuildCancelledAsItsRunIsKeptIsKeptFailed(t *testing.T) {
	for _, tc := range []struct {
		name string
		save int
		want string
	}{
		{"as how it ended is kept", 2, string(Abandoned)},
		{"as it begins", 1, "cancelled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			k := &knowledge{cancelSave: tc.save, cancel: cancel}
			s := &space{}
			bs := &builds{work: map[string]bool{"T1": true}}
			g := &Gate{Runner: newRunner(k, s), Builds: bs}
			if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
				t.Fatal(err)
			}
			b, err := g.Advance(ctx, "E1")
			if err != nil || b.State != BuildFailed || !strings.Contains(b.Problems[0], tc.want) {
				t.Errorf("cancelled %s: %+v, %v", tc.name, b, err)
			}
			if kept, _, _ := bs.LoadBuild(context.Background(), "E1"); kept.State != BuildFailed {
				t.Errorf("kept %+v: want it failed, to be tried again", kept)
			}
			if rec, ok, _ := k.LoadRun(context.Background(), b.Run); ok && rec.State == Running {
				t.Errorf("the run is kept running: %+v", rec)
			}
			if len(s.scopes) > 1 {
				t.Errorf("the space was given %v: want the run organized once at most", s.scopes)
			}
			// The record the cancelled save would have kept, written late,
			// is stale: the run was ended at a generation of its own.
			if err := k.SaveRun(context.Background(), *k.late); !errors.Is(err, ErrStaleRecord) {
				t.Errorf("the run's record written late: %v", err)
			}
			if rec, _, _ := k.LoadRun(context.Background(), b.Run); rec.State == Running {
				t.Errorf("the run is kept running: %+v", rec)
			}
		})
	}
}

// TestABuildCancelledAsItsScopeIsReadIsKeptFailed: a build whose caller
// cancels as the first round's candidates are read is kept failed, to be
// tried again, its run ended as cancelled at a generation of its own: what an
// earlier start of it may yet write, late, is stale.
func TestABuildCancelledAsItsScopeIsReadIsKeptFailed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &space{}
	k := &knowledge{}
	bs := &builds{work: map[string]bool{"T1": true}, onScope: cancel}
	g := &Gate{Runner: newRunner(k, s), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	// An earlier start of the attempt's run began it, and its first save
	// is yet to be written.
	gen, err := k.Begin(ctx, "first-build/E1/1")
	must(t, err)
	late := RunRecord{ID: "first-build/E1/1", Generation: gen, Revision: 1, Budget: budget, Started: t0, State: Running,
		Layers: []Layer{{Number: 1, Scope: scope(item("T1/c1", "new"))}}}
	b, err := g.Advance(ctx, "E1")
	if err != nil || b.State != BuildFailed || !strings.Contains(b.Problems[0], "before it began") || len(s.scopes) != 0 {
		t.Errorf("cancelled as its scope was read: %+v, %v; the space was given %v", b, err, s.scopes)
	}
	if kept, _, _ := bs.LoadBuild(context.Background(), "E1"); kept.State != BuildFailed {
		t.Errorf("kept %+v: want it failed, to be tried again", kept)
	}
	if err := k.SaveRun(context.Background(), late); !errors.Is(err, ErrStaleRecord) {
		t.Errorf("the earlier start's record written late: %v", err)
	}
}

// TestAnAttemptIsKeptOnlyByWhoeverRunsIt: an advance meeting an attempt
// going on here, its run over and its layer being judged, leaves it to
// whoever runs it, cancelled as it may be; the attempt keeps how it ended.
func TestAnAttemptIsKeptOnlyByWhoeverRunsIt(t *testing.T) {
	judging, judged := make(chan struct{}), make(chan struct{})
	k := &knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "T1/c1", "a")}}}}
	bs := &builds{work: map[string]bool{"T1": true}, version: "v2"}
	bs.onUsable = func() {
		bs.onUsable = nil
		close(judging)
		<-judged
	}
	g := &Gate{Runner: newRunner(k, &space{}), Builds: bs}
	if _, err := g.Dispatched(context.Background(), "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	var first Build
	var firstErr error
	done := make(chan struct{})
	go func() {
		first, firstErr = g.Advance(context.Background(), "E1")
		close(done)
	}()
	<-judging
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	k.mu.Lock()
	k.onLoad = cancel
	k.mu.Unlock()
	if b, err := g.Advance(ctx, "E1"); err != nil || b.State != BuildRunning {
		t.Errorf("meeting the attempt going on: %+v, %v; want it left building", b, err)
	}
	close(judged)
	<-done
	if firstErr != nil || !first.Released() {
		t.Errorf("the attempt: %+v, %v; want it released", first, firstErr)
	}
	if kept, _, _ := bs.LoadBuild(context.Background(), "E1"); !kept.Released() {
		t.Errorf("kept %+v: want it released", kept)
	}
}

// TestABuildCancelledAsItsAttemptIsKeptIsKeptFailed: an attempt kept as
// its caller cancels, the answer lost, is ended as cancelled before its run
// began, not left building for a later advance to run.
func TestABuildCancelledAsItsAttemptIsKeptIsKeptFailed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &space{}
	bs := &builds{work: map[string]bool{"T1": true}}
	bs.onSaved = func(b Build) error {
		if b.State != BuildRunning {
			return nil
		}
		cancel()
		return context.Canceled
	}
	g := &Gate{Runner: newRunner(&knowledge{}, s), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	b, err := g.Advance(ctx, "E1")
	if err != nil || b.State != BuildFailed || !strings.Contains(b.Problems[0], "before it began") || len(s.scopes) != 0 {
		t.Errorf("cancelled as its attempt was kept: %+v, %v; the space was given %v", b, err, s.scopes)
	}
	if kept, _, _ := bs.LoadBuild(context.Background(), "E1"); kept.State != BuildFailed {
		t.Errorf("kept %+v: want it failed, to be tried again", kept)
	}
}

// TestACancelledAttemptKeptLateIsStale: an attempt whose keeping answered
// cancelled before the write was made is ended as cancelled at its own
// revision, so the write, made late, is stale and keeps nothing.
func TestACancelledAttemptKeptLateIsStale(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bs := &builds{work: map[string]bool{"T1": true}}
	var late *Build
	bs.onSave = func(b Build) error {
		if b.State != BuildRunning || late != nil {
			return nil
		}
		late = &b
		cancel()
		return context.Canceled
	}
	g := &Gate{Runner: newRunner(&knowledge{}, &space{}), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	if b, err := g.Advance(ctx, "E1"); err != nil || b.State != BuildFailed {
		t.Errorf("cancelled as its attempt was to be kept: %+v, %v", b, err)
	}
	if late == nil {
		t.Fatal("the attempt was never kept")
	}
	if err := bs.SaveBuild(context.Background(), *late); !errors.Is(err, ErrStaleBuild) {
		t.Errorf("the attempt kept late: %v", err)
	}
	if kept, _, _ := bs.LoadBuild(context.Background(), "E1"); kept.State != BuildFailed {
		t.Errorf("kept %+v: want it failed, to be tried again", kept)
	}
}

// TestABuildWhoseRunWasForcedToStopFailsWhateverItsLayer: a build whose run
// was forced to stop is kept failed even when its layer cannot be judged.
func TestABuildWhoseRunWasForcedToStopFailsWhateverItsLayer(t *testing.T) {
	ctx := context.Background()
	k := &knowledge{failOut: errors.New("the database is gone")}
	bs := &builds{work: map[string]bool{"T1": true}, usableErr: errors.New("the database is gone")}
	g := &Gate{Runner: newRunner(k, &space{}), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	b, err := g.Advance(ctx, "E1")
	if err != nil || b.State != BuildFailed || !strings.Contains(b.Problems[0], string(Failed)) {
		t.Errorf("a build whose run failed, its layer not judged: %+v, %v", b, err)
	}
}

// TestAnAttemptMadeMeanwhileIsNotMadeAgain: an advance that found the build
// waiting, then the attempt made by another before it claimed it, leaves the
// attempt as it is kept, cancelled as the advance may be.
func TestAnAttemptMadeMeanwhileIsNotMadeAgain(t *testing.T) {
	bs := &builds{work: map[string]bool{"T1": true}, usableErr: errors.New("the database is gone")}
	s := &space{}
	g := &Gate{Runner: newRunner(&knowledge{outcomes: []Outcome{{Version: "v2", Changes: []Change{chg("c1", "T1/c1", "a")}}}}, s), Builds: bs}
	if _, err := g.Dispatched(context.Background(), "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	found, _, _ := bs.LoadBuild(context.Background(), "E1") // waiting
	if _, err := g.Advance(context.Background(), "E1"); err == nil {
		t.Fatal("the layer judged with the database gone")
	}
	made, _, _ := bs.LoadBuild(context.Background(), "E1") // building, its run over
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := g.next(ctx, found)
	if kept, _, _ := bs.LoadBuild(context.Background(), "E1"); err != nil || kept.Revision != made.Revision || got.Revision != made.Revision {
		t.Errorf("an attempt made meanwhile: got %+v, %v; kept %+v; want it as it was kept, %+v", got, err, kept, made)
	}
}

// TestAnAttemptEndedMeanwhileIsNotTakenUp: an advance that found the build
// building, then the attempt ended by another before it took it up, leaves
// it as it ended, and runs nothing.
func TestAnAttemptEndedMeanwhileIsNotTakenUp(t *testing.T) {
	ctx := context.Background()
	s := &space{}
	bs := &builds{work: map[string]bool{"T1": true}}
	g := &Gate{Runner: newRunner(&knowledge{}, s), Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	b, _, _ := bs.LoadBuild(ctx, "E1")
	must(t, g.attempt(ctx, &b))
	found := b // building, as an advance found it
	ended := b
	ended.State, ended.Problems = BuildFailed, []string{"the run was cancelled before it began"}
	must(t, g.keep(ctx, &ended))

	got, err := g.takeUp(ctx, found)
	if err != nil || got.State != BuildFailed || len(s.scopes) != 0 {
		t.Errorf("taking up an attempt ended meanwhile: %+v, %v; the space was given %v", got, err, s.scopes)
	}
}

// TestTheGateWaitsForKnowledgeRuntimeOnlySoLong: a stalled read of
// Knowledge Runtime fails the advance within the Runner's CallTimeout,
// rather than hold it for good.
func TestTheGateWaitsForKnowledgeRuntimeOnlySoLong(t *testing.T) {
	ctx := context.Background()
	bs := &builds{}
	rn := newRunner(&knowledge{}, &space{})
	rn.CallTimeout = 20 * time.Millisecond
	g := &Gate{Runner: rn, Builds: bs}
	if _, err := g.Dispatched(ctx, "E1", []string{"T1"}); err != nil {
		t.Fatal(err)
	}
	bs.stall = true
	if _, err := g.Advance(ctx, "E1"); !errors.Is(err, ErrRuntimeTimeout) {
		t.Errorf("a stalled read: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
