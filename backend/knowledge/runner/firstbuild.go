package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// The first build of the semantic layer (#9). Once every task the first
// round of an Evaluation actually dispatched is accepted and its work kept,
// Knowledge Runner runs the first Semantic Run over that work; Task Agents go
// on to the second round only once it left a semantic layer usable to ask
// of. It is the one time the main line waits for organization: after it,
// organizing goes on beside the main line (#10).
//
// Task Agents say which tasks the first round dispatched, and accept them;
// Knowledge Runtime keeps the work, tells whether the work of each task is
// kept, and whether the layer a run left is usable. The gate only coordinates:
// it starts the build once, whatever is notified how often, takes it up after
// a restart, and releases the second round, or says why not.

// BuildState is where the first build of an Evaluation stands.
type BuildState string

const (
	// BuildWaiting: the first round's work is not all accepted and kept yet.
	BuildWaiting BuildState = "waiting"
	// BuildRunning: the first build's Semantic Run is going on.
	BuildRunning BuildState = "building"
	// BuildReady: the build left a usable semantic layer, at Version; the
	// second round may go on, and organizing is beside the main line now.
	BuildReady BuildState = "ready"
	// BuildFailed: the build ended without a usable layer, for Problems; it
	// may be tried again.
	BuildFailed BuildState = "failed"
	// BuildEnded: the Evaluation ended before the build released its second
	// round. The build is never tried again, and holds its first round's
	// work back no longer: what of it no attempt organized is organized
	// beside the main line.
	BuildEnded BuildState = "ended"
)

// Build is the first build of an Evaluation's semantic layer: the first
// round's tasks it waits for, where it stands, the attempts at it and the
// Semantic Run of the latest, the version it released, and what keeps it
// from being released.
type Build struct {
	Evaluation string
	// Tasks are the first round's tasks the build waits for; Dropped, those
	// of them Task Agents dropped since, waited for no longer.
	Tasks   []string
	Dropped []string `json:",omitempty"`
	State   BuildState
	Attempt int    `json:",omitempty"`
	Run     string `json:",omitempty"`
	Version string `json:",omitempty"`
	// Problems say why the build failed, or, for one waiting, which tasks'
	// work is not kept yet.
	Problems []string `json:",omitempty"`
	// Revision orders the build's records: each kept is one higher.
	Revision int
	Updated  time.Time
}

// Released reports whether the second round may go on.
func (b Build) Released() bool { return b.State == BuildReady }

// Builds is what the gate needs of Knowledge Runtime.
type Builds interface {
	// LoadBuild returns the build kept for the Evaluation, and whether there
	// is one.
	LoadBuild(ctx context.Context, evaluation string) (Build, bool, error)
	// SaveBuild keeps b if it is the next revision of the build kept, or
	// the first of one never kept; otherwise it fails with an error that
	// wraps ErrStaleBuild. A later revision waits for the tasks the first
	// did, or, Dropping them, fewer. The first of one never kept naming a task of
	// another Evaluation's build fails with an error that wraps ErrTaskTaken.
	SaveBuild(ctx context.Context, b Build) error
	// Unkept returns those of the tasks no accepted work of which is kept.
	Unkept(ctx context.Context, tasks []string) ([]string, error)
	// FirstScope returns what the first build organizes: the candidates of
	// the tasks' work.
	FirstScope(ctx context.Context, tasks []string) (Scope, error)
	// Usable returns the version the run left the semantic layer at, the
	// last it committed, and what keeps the layer at that version from being
	// usable to ask of, of the tasks' work; none, if it is.
	Usable(ctx context.Context, run string, tasks []string) (version string, problems []string, err error)
}

// ErrStaleBuild is wrapped by the error of Builds.SaveBuild given a record
// that is not the next revision of the build kept.
var ErrStaleBuild = errors.New("runner: the build was changed meanwhile")

// ErrOtherTasks is wrapped by the error of confirming, for a first round
// confirmed already, other tasks.
var ErrOtherTasks = errors.New("runner: the first round was confirmed with other tasks")

// ErrNotWaiting is wrapped by the error of dropping a task of a first round
// whose build no longer waits for it.
var ErrNotWaiting = errors.New("runner: the first build waits for its first round no longer")

// ErrBuilding is wrapped by the error of ending a first build an attempt is
// being made at: it is left to the attempt, and may be ended once that ended.
var ErrBuilding = errors.New("runner: an attempt at the first build is going on")

// ErrEnded is wrapped by the error of keeping a revision of a first build
// that ended: it is kept as it ended.
var ErrEnded = errors.New("runner: the first build ended")

// ErrTaskTaken is wrapped by the error of confirming, for a first round,
// a task another Evaluation's first round dispatched: work is kept by task,
// so a task is of one Evaluation.
var ErrTaskTaken = errors.New("runner: the task is of another Evaluation's first round")

// Gate holds an Evaluation's second round until its first build is done.
// Its Runner is the one Runner of its Knowledge Runtime, as every Runner is:
// a build found building with no run going on in it was left by a restart.
type Gate struct {
	Runner *Runner
	Builds Builds
	// Now tells the time; nil means time.Now.
	Now func() time.Time
}

func (g *Gate) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Dispatched records the tasks the first round of the Evaluation actually
// dispatched, as Task Agents confirm them: the build waits for these, no
// others; a task's rework is the task. Confirming the same again changes
// nothing; other tasks are refused with an error that wraps ErrOtherTasks,
// and a task another Evaluation's first round dispatched with one that wraps
// ErrTaskTaken.
func (g *Gate) Dispatched(ctx context.Context, evaluation string, tasks []string) (Build, error) {
	tasks = slices.Compact(slices.Sorted(slices.Values(tasks)))
	if evaluation == "" || len(tasks) == 0 || tasks[0] == "" {
		return Build{}, errors.New("runner: a first round names its Evaluation and the tasks it dispatched")
	}
	for {
		b, ok, err := g.loadBuild(ctx, evaluation)
		switch {
		case err != nil:
			return Build{}, err
		case ok && slices.Equal(b.dispatched(), tasks):
			return b, nil
		case ok:
			return b, fmt.Errorf("%w: %s dispatched %v", ErrOtherTasks, evaluation, b.Tasks)
		}
		b = Build{Evaluation: evaluation, Tasks: tasks, State: BuildWaiting}
		if err := g.keep(ctx, &b); !errors.Is(err, ErrStaleBuild) {
			return b, err
		}
	}
}

// dispatched are the tasks the first round dispatched: those the build waits
// for and those dropped, in order.
func (b Build) dispatched() []string {
	return slices.Sorted(slices.Values(append(slices.Clone(b.Tasks), b.Dropped...)))
}

// Dropped takes tasks out of the first round the Evaluation's build waits
// for, all in one revision, so that the build is never seen waiting for some
// of them alone: Task Agents ended them without accepting their work, so none
// of it will be kept. A task dropped is still of the first round that
// dispatched it. Dropping tasks the build does not wait for, or
// again, changes nothing; once the build started, tasks of it are refused
// with an error that wraps ErrNotWaiting. A build left waiting for no task
// never starts.
func (g *Gate) Dropped(ctx context.Context, evaluation string, tasks ...string) (Build, error) {
	for {
		b, err := g.load(ctx, evaluation)
		if err != nil {
			return Build{}, err
		}
		dropping := slices.DeleteFunc(slices.Clone(tasks), func(t string) bool { return !slices.Contains(b.Tasks, t) })
		switch {
		case len(dropping) == 0:
			return b, nil
		case b.State != BuildWaiting:
			return b, fmt.Errorf("%w: %s's first build is %s", ErrNotWaiting, evaluation, b.State)
		}
		b.Tasks = slices.DeleteFunc(slices.Clone(b.Tasks), func(t string) bool { return slices.Contains(dropping, t) })
		b.Dropped = slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(b.Dropped), dropping...))))
		if err := g.keep(ctx, &b); !errors.Is(err, ErrStaleBuild) {
			return b, err
		}
	}
}

// Dropping reports whether b is kept build k with tasks of its first round
// dropped: both waiting, b waiting for fewer of k's tasks and no other, the
// rest dropped. Builds keep such a revision as they keep one waiting for the
// same tasks.
func Dropping(k, b Build) bool {
	return k.State == BuildWaiting && b.State == BuildWaiting && len(b.Tasks) < len(k.Tasks) &&
		!slices.ContainsFunc(b.Tasks, func(t string) bool { return !slices.Contains(k.Tasks, t) }) &&
		slices.Equal(b.dispatched(), k.dispatched())
}

// Ended ends the Evaluation's first build, as Task Agents stop the
// Evaluation before the build released its second round: the Evaluation is
// over, and the build is never advanced again. From then on its first
// round's work is organized beside the main line, which leaves alone only
// the work of the tasks of builds neither ready nor ended: what of it an
// attempt organized already stays as it is, the rest waits to be organized,
// as all work does. That the Evaluation is over is its Task Agents' to say:
// how many attempts the build made does not tell it, how many there may be
// being theirs to set. A build waiting or failed is ended in one revision,
// the attempts it made and why the last failed kept; one ended already, or
// ready, which holds no work back, is returned as it is. One building is
// left to the attempt being made at it, with an error that wraps
// ErrBuilding; found building with no attempt made at it, as left by a
// failure or a restart, it is ended too, its run ended as abandoned, not
// made.
func (g *Gate) Ended(ctx context.Context, evaluation string) (Build, error) {
	for {
		b, err := g.load(ctx, evaluation)
		if err != nil {
			return Build{}, err
		}
		switch b.State {
		case BuildEnded, BuildReady:
			return b, nil
		case BuildRunning:
			if !g.Runner.claim(b.Run) {
				return b, fmt.Errorf("%w: %s, attempt %d", ErrBuilding, evaluation, b.Attempt)
			}
			ended, err := g.endLeft(ctx, b)
			if !errors.Is(err, ErrStaleBuild) {
				return ended, err
			}
			continue
		}
		ended := b
		ended.State = BuildEnded
		switch err := g.keep(ctx, &ended); {
		case err == nil:
			return ended, nil
		case !errors.Is(err, ErrStaleBuild):
			// The keeping failed: the build is returned as it was found,
			// a write of it made, its answer lost, found the next call.
			return b, err
		}
	}
}

// endLeft ends b, found building with its attempt's run claimed here, so no
// attempt is being made at it: its run, if kept running, is ended as
// abandoned, as after a restart, or, if never kept, fenced off, as one that
// never ran; then the build is ended. One kept otherwise meanwhile is not,
// with an error that wraps ErrStaleBuild.
func (g *Gate) endLeft(ctx context.Context, b Build) (Build, error) {
	defer g.Runner.release(b.Run)
	if kept, err := g.load(ctx, b.Evaluation); err != nil {
		return b, err
	} else if kept.Revision != b.Revision {
		return kept, fmt.Errorf("runner: %s's first build: %w", b.Evaluation, ErrStaleBuild)
	}
	const left = "the attempt was found left building, no one making it, as the Evaluation ended"
	if _, kept, err := g.Runner.takeUp(ctx, b.Run); err != nil {
		return b, err
	} else if !kept {
		scope, err := g.firstScope(ctx, b.Tasks)
		if err != nil {
			return b, err
		}
		if _, err := g.Runner.fenceOff(ctx, b.Run, scope, Abandoned, left); err != nil {
			return b, err
		}
	}
	ended := b
	ended.State, ended.Problems = BuildEnded, []string{left}
	if err := g.keep(ctx, &ended); err != nil {
		// The keeping failed: the build is returned as it was found, a
		// write of it made, its answer lost, found the next call.
		return b, err
	}
	return ended, nil
}

// Advance takes the Evaluation's first build as far as it goes now, and
// returns where it stands; Task Agents call it as tasks are accepted, and
// whenever they would go on to the second round. Waiting, it starts the build
// once the work of every task dispatched is kept; building, it takes up the
// build left by a restart, or leaves it to the attempt going on; ready,
// failed or ended, it returns the build as it is. However often it is called, and by
// how many at once, each attempt runs once.
func (g *Gate) Advance(ctx context.Context, evaluation string) (Build, error) {
	for {
		b, err := g.load(ctx, evaluation)
		if err != nil {
			return Build{}, err
		}
		switch b.State {
		case BuildRunning:
			return g.takeUp(ctx, b)
		case BuildWaiting:
			if len(b.Tasks) == 0 {
				b.Problems = []string{"every task of the first round was dropped: there is nothing to build from"}
				return b, nil
			}
			unkept, err := g.unkept(ctx, b.Tasks)
			if err != nil {
				return b, err
			}
			if len(unkept) > 0 {
				b.Problems = nil
				for _, task := range unkept {
					b.Problems = append(b.Problems, "no accepted work of task "+task+" is kept yet")
				}
				return b, nil
			}
			if built, err := g.next(ctx, b); !errors.Is(err, ErrStaleBuild) {
				return built, err
			}
		default:
			return b, nil
		}
	}
}

// Retry tries the failed first build b, as its caller found it, again, as
// a Semantic Run of its own, if it made fewer attempts than most; 0 sets no
// most. A build kept otherwise meanwhile, as when another tries it again, or
// not failed, or that made most attempts, is returned as it is kept, and not
// tried: whoever retries a build, its attempts stay within most.
func (g *Gate) Retry(ctx context.Context, b Build, most int) (Build, error) {
	kept, err := g.load(ctx, b.Evaluation)
	switch {
	case err != nil:
		return Build{}, err
	case kept.Revision != b.Revision, kept.State != BuildFailed, most > 0 && kept.Attempt >= most:
		return kept, nil
	}
	tried, err := g.next(ctx, kept)
	if errors.Is(err, ErrStaleBuild) {
		// Kept otherwise as the attempt was being kept: as it is kept.
		return g.load(context.WithoutCancel(ctx), b.Evaluation)
	}
	return tried, err
}

func (g *Gate) load(ctx context.Context, evaluation string) (Build, error) {
	b, ok, err := g.loadBuild(ctx, evaluation)
	if err == nil && !ok {
		err = fmt.Errorf("runner: no first round of %s was dispatched", evaluation)
	}
	return b, err
}

// An attempt's run is claimed in the Runner from before the attempt is kept,
// or taken up, until how it ended is kept: an attempt being made or going on
// here is left to whoever makes it, and only it runs and ends it.

// next makes b's next attempt and builds it. One whose keeping failed for
// ctx done is ended as cancelled before its run began.
func (g *Gate) next(ctx context.Context, b Build) (Build, error) {
	run := attemptRun(b.Evaluation, b.Attempt+1)
	if !g.Runner.claim(run) {
		return b, nil
	}
	defer g.Runner.release(run)
	// Claimed, the build is as it was found, or another made the attempt
	// meanwhile, and it is left to how that was kept.
	if kept, err := g.load(context.WithoutCancel(ctx), b.Evaluation); err != nil {
		return b, err
	} else if kept.Revision != b.Revision {
		return kept, nil
	}
	at := b
	switch err := g.attempt(ctx, &at); {
	case err != nil && !errors.Is(err, ErrStaleBuild) && ctx.Err() != nil:
		return g.cancelled(ctx, at)
	case err != nil:
		return b, err
	}
	return g.build(ctx, at)
}

// cancelled ends b's attempt, whose keeping answered cancelled, as cancelled
// before its run began: the write of it may be made, its answer lost, or be
// yet to be made. Ended at the attempt's own revision, a write of it made
// late is stale; one made already is ended on top of.
func (g *Gate) cancelled(ctx context.Context, b Build) (Build, error) {
	ctx = context.WithoutCancel(ctx)
	for {
		ended := b
		ended.State, ended.Problems = BuildFailed, []string{"the run was cancelled before it began"}
		switch err := g.keep(ctx, &ended); {
		case err == nil:
			return ended, nil
		case !errors.Is(err, ErrStaleBuild):
			return b, err
		}
		kept, err := g.load(ctx, b.Evaluation)
		if err != nil {
			return b, err
		}
		if kept.Run != b.Run || kept.State != BuildRunning {
			return kept, nil
		}
		b = kept
	}
}

// takeUp takes up b's attempt, found building with no run going on, as left
// by a restart: if it is still as kept, not ended meanwhile.
func (g *Gate) takeUp(ctx context.Context, b Build) (Build, error) {
	if !g.Runner.claim(b.Run) {
		return b, nil
	}
	defer g.Runner.release(b.Run)
	kept, err := g.load(context.WithoutCancel(ctx), b.Evaluation)
	if err != nil {
		return b, err
	}
	if kept.Revision != b.Revision {
		return kept, nil
	}
	return g.build(ctx, b)
}

// attempt makes b the next attempt at the build, and keeps it.
func (g *Gate) attempt(ctx context.Context, b *Build) error {
	b.State, b.Attempt, b.Problems = BuildRunning, b.Attempt+1, nil
	b.Run = attemptRun(b.Evaluation, b.Attempt)
	return g.keep(ctx, b)
}

// attemptRun names the Semantic Run of an attempt at an Evaluation's first
// build.
func attemptRun(evaluation string, attempt int) string {
	return fmt.Sprintf("first-build/%s/%d", evaluation, attempt)
}

// build runs b's attempt, claimed, and keeps how it ended.
func (g *Gate) build(ctx context.Context, b Build) (Build, error) {
	scope, run, err := g.run(ctx, b)
	if err != nil && ctx.Err() == nil {
		// It stays building: advancing it again takes it up.
		return b, err
	}
	// How the build ended is kept even when ctx is done, each call within
	// the Runner's CallTimeout.
	ctx = context.WithoutCancel(ctx)
	if err != nil {
		// Cancelled: the run is as it is kept. One left running is ended
		// as abandoned, as after a restart, not run again; one never kept
		// never ran.
		var kept bool
		if run, kept, err = g.Runner.takeUp(ctx, b.Run); err != nil {
			return b, err
		}
		if !kept {
			// A start of it, this one or one before, may yet keep it, late:
			// ended at a generation of its own, that is stale.
			if scope.empty() {
				if scope, err = g.firstScope(ctx, b.Tasks); err != nil {
					return b, err
				}
			}
			if run, err = g.Runner.fenceOff(ctx, b.Run, scope, Cancelled, "the run was cancelled before it began"); err != nil {
				return b, err
			}
		}
	}
	// A run forced to stop fails the build, whatever its layer is; the
	// layer's problems say more, if it can be judged.
	e := run.Exit()
	forced := slices.Contains([]Reason{Failed, Cancelled, Abandoned}, e.Reason)
	j, err := g.usable(ctx, b)
	switch {
	case err != nil && !forced:
		return b, err
	case err != nil:
		j = judged{problems: []string{"whether the layer is usable is unknown: " + err.Error()}}
	}
	if forced {
		j.problems = append([]string{fmt.Sprintf("the run was forced to stop, %s: %s", e.Reason, e.Detail)}, j.problems...)
	}
	return g.finish(ctx, b, j)
}

// finish keeps how b ended, as judged: ready at the version the layer was
// judged usable at, or failed, for its problems.
func (g *Gate) finish(ctx context.Context, b Build, j judged) (Build, error) {
	b.State, b.Problems = BuildFailed, j.problems
	if len(j.problems) == 0 {
		b.State, b.Version = BuildReady, j.version
	}
	if err := g.keep(ctx, &b); errors.Is(err, ErrStaleBuild) {
		// Another took it up meanwhile, and kept how it ended.
		return g.load(ctx, b.Evaluation)
	} else if err != nil {
		return b, err
	}
	return b, nil
}

// run runs b's attempt, claimed, over the first round's candidates, and
// returns them, once read.
func (g *Gate) run(ctx context.Context, b Build) (Scope, *Run, error) {
	scope, err := g.firstScope(ctx, b.Tasks)
	if err != nil {
		return Scope{}, nil, err
	}
	run, err := g.Runner.claimed(ctx, b.Run, "", scope)
	return scope, run, err
}

// The calls to Knowledge Runtime, each within the Runner's CallTimeout.

func (g *Gate) loadBuild(ctx context.Context, evaluation string) (Build, bool, error) {
	type found struct {
		b  Build
		ok bool
	}
	f, err := bounded(ctx, g.Runner.callTimeout(), func(ctx context.Context) (found, error) {
		b, ok, err := g.Builds.LoadBuild(ctx, evaluation)
		return found{b, ok}, err
	})
	return f.b, f.ok, err
}

func (g *Gate) unkept(ctx context.Context, tasks []string) ([]string, error) {
	return bounded(ctx, g.Runner.callTimeout(), func(ctx context.Context) ([]string, error) {
		return g.Builds.Unkept(ctx, tasks)
	})
}

func (g *Gate) firstScope(ctx context.Context, tasks []string) (Scope, error) {
	return bounded(ctx, g.Runner.callTimeout(), func(ctx context.Context) (Scope, error) {
		return g.Builds.FirstScope(ctx, tasks)
	})
}

// judged is the version the layer a run left was judged at, and what keeps
// it from being usable.
type judged struct {
	version  string
	problems []string
}

func (g *Gate) usable(ctx context.Context, b Build) (judged, error) {
	return bounded(ctx, g.Runner.callTimeout(), func(ctx context.Context) (judged, error) {
		version, problems, err := g.Builds.Usable(ctx, b.Run, b.Tasks)
		return judged{version, problems}, err
	})
}

// keep keeps b as its next revision.
func (g *Gate) keep(ctx context.Context, b *Build) error {
	b.Revision++
	b.Updated = g.now()
	kept := *b
	if _, err := bounded(ctx, g.Runner.callTimeout(), func(ctx context.Context) (struct{}, error) {
		return struct{}{}, g.Builds.SaveBuild(ctx, kept)
	}); err != nil {
		b.Revision--
		return err
	}
	return nil
}
