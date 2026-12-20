package runner

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// State is where a Semantic Run stands.
type State string

const (
	// Running: the run goes on.
	Running State = "running"
	// Completed: nothing more to organize, and nothing left open.
	Completed State = "completed"
	// Waiting: nothing more can be organized now, but items are left open,
	// waiting for evidence, outside input or a later run.
	Waiting State = "waiting"
	// Forced: a limit was reached, there was no progress, or the run was
	// cancelled, failed or abandoned.
	Forced State = "forced"
)

// ErrNotRunning is returned by what only a running run can do.
var ErrNotRunning = errors.New("runner: the run is over")

// Run is one Semantic Run: the layers it went through and how it ended. It
// decides and does nothing else: told what took effect in a layer and what
// that calls for, it says whether there is a next layer and what it
// organizes, or how the run ends. Its state changes only through its methods,
// which refuse what its state does not allow; Record gives the state to keep,
// and RestoreRun takes it up again.
type Run struct {
	id         string
	previous   string
	generation int64 // of this attempt at the run, which Knowledge Runtime assigned
	revision   int   // how many times this attempt's record was given to keep
	budget     Budget
	started    time.Time
	state      State
	layers     []Layer
	stalled    int // layers in a row without progress
	exit       Exit

	// Derived from the layers.
	given       map[task]map[string]bool // the tasks given to a layer, with the causes they were given for
	seenChanges map[string]bool          // made already, by object, kind and digest
}

// NewRun starts a run with id, organizing first from the semantic version
// version, within budget. previous, when not empty, is the run this one takes
// up from.
func NewRun(id, previous string, first Scope, version string, budget Budget, now time.Time) (*Run, error) {
	switch {
	case id == "":
		return nil, errors.New("runner: a run needs an ID")
	case previous == id:
		return nil, errors.New("runner: a run cannot take up from itself")
	case first.empty():
		return nil, errors.New("runner: a run needs something to organize")
	}
	if err := budget.validate(); err != nil {
		return nil, err
	}
	r := &Run{id: id, previous: previous, budget: budget, started: now, state: Running,
		given: map[task]map[string]bool{}, seenChanges: map[string]bool{}}
	r.open(Scope{Whole: first.Whole, Items: merge(first.Items)}, version, now)
	return r, nil
}

// ID returns the run's ID.
func (r *Run) ID() string { return r.id }

// Previous returns the ID of the run this one took up from, if any.
func (r *Run) Previous() string { return r.previous }

// State returns where the run stands.
func (r *Run) State() State { return r.state }

// Exit returns how the run ended; it is the zero Exit while the run goes on.
func (r *Run) Exit() Exit { return r.exit }

// Layers returns the run's layers, the last one still open while the run
// goes on.
func (r *Run) Layers() []Layer { return slices.Clone(r.layers) }

// since is the semantic version the current layer began at.
func (r *Run) since() string { return r.layers[len(r.layers)-1].Since }

func (r *Run) current() *Layer { return &r.layers[len(r.layers)-1] }

// used is what the run had used when its last layer to be over was.
func (r *Run) used() Usage {
	for i := len(r.layers) - 1; i >= 0; i-- {
		if r.layers[i].Closed {
			return r.layers[i].Used
		}
	}
	return Usage{}
}

func (r *Run) open(scope Scope, version string, now time.Time) {
	r.layers = append(r.layers, Layer{Number: len(r.layers) + 1, Scope: scope, Since: version, Started: now})
	r.remember(scope)
}

// remember notes the tasks of scope as given, with their causes.
func (r *Run) remember(scope Scope) {
	for _, i := range scope.Items {
		k := taskOf(i)
		if r.given[k] == nil {
			r.given[k] = map[string]bool{}
		}
		for _, c := range i.Causes {
			r.given[k][c] = true
		}
	}
}

// OnIdle takes what took effect in the current layer and what it calls for,
// once the space has gone quiet, and decides: it returns the scope of the
// next layer, or nil if the run is over, as Exit then tells.
//
// What a layer calls for is the objects its changes affect, the signals of
// the semantic indexes, and what the Semantic Agents propose. One task called
// for by several sources is given once, with all its causes. A task given to
// a layer before is given again only when its input changed since: a change
// not seen before affects its object, or a signal not seen before calls for
// it; a proposal alone does not give it again. The run goes on while there is
// a task to give, or Knowledge Runtime asks to widen to all of the semantic
// layer. It ends Completed or Waiting,
// depending on whether items are left open, once nothing is left to organize.
// It is forced to stop when layers in a row make no change not made before,
// or when it reaches its limit of layers, time or tokens; used is what the run
// has used so far.
func (r *Run) OnIdle(out Outcome, used Usage, now time.Time) (*Scope, error) {
	if r.state != Running {
		return nil, ErrNotRunning
	}
	cur := r.current()
	cur.close(out, used, now)
	d := Decision{}
	d.NewChanges, d.RepeatedChanges = r.progress(out.Changes)
	if d.NewChanges > 0 {
		r.stalled = 0
	} else {
		r.stalled++
	}
	next := Scope{Whole: out.Widen}
	next.Items, d.Merged, d.AlreadyOrganized = r.toGive(out)
	d.Items = len(out.Impacts) + len(out.Signals) + len(out.Proposals)

	switch {
	case next.empty():
		state, note := Completed, "nothing left to organize and nothing open"
		if len(out.Unresolved) > 0 {
			state, note = Waiting, fmt.Sprintf("nothing left to organize now; %d items are left open", len(out.Unresolved))
		}
		d.Note = note
		cur.Decision = d
		r.end(Exit{State: state, Version: out.Version, Unresolved: out.Unresolved, Used: used})
		return nil, nil
	case r.stalled >= r.budget.Stall:
		return r.stop(d, NoProgress, fmt.Sprintf("%d layers in a row made no new change", r.stalled), out, next)
	case now.Sub(r.started) >= r.budget.Duration:
		return r.stop(d, OutOfTime, fmt.Sprintf("the run took %s, its limit", r.budget.Duration), out, next)
	case r.budget.Tokens > 0 && used.Tokens >= r.budget.Tokens:
		return r.stop(d, OutOfTokens, fmt.Sprintf("the run used %d tokens, its limit %d", used.Tokens, r.budget.Tokens), out, next)
	case len(r.layers) >= r.budget.Layers:
		return r.stop(d, OutOfLayers, fmt.Sprintf("the run took %d layers, its limit", r.budget.Layers), out, next)
	}
	d.Continue = true
	d.Note = fmt.Sprintf("%d items to organize next", len(next.Items))
	if next.Whole {
		d.Note = "all of the semantic layer to organize next, as asked"
	}
	cur.Decision = d
	r.open(next, out.Version, now)
	return &next, nil
}

func (r *Run) stop(d Decision, reason Reason, detail string, out Outcome, remaining Scope) (*Scope, error) {
	d.Note = detail
	cur := r.current()
	cur.Decision = d
	r.force(reason, detail, out, remaining, cur.Used)
	return nil, nil
}

// Interrupt ends the run when it stopped before it was over: the space
// stopped, or the run was found left running. It takes what took effect in
// the current layer so far and what the run used, and keeps both what the layer was given and what
// it called for for a later run, since which of them the layer got through is
// not known.
func (r *Run) Interrupt(out Outcome, used Usage, reason Reason, detail string, now time.Time) error {
	if r.state != Running {
		return ErrNotRunning
	}
	switch reason {
	case OutOfRounds, OutOfTime, OutOfTokens, Cancelled, Failed, Abandoned:
	default:
		return fmt.Errorf("runner: %q is not a reason a run is interrupted for", reason)
	}
	cur := r.current()
	cur.close(out, used, now)
	remaining := Scope{Whole: cur.Scope.Whole || out.Widen,
		Items: merge(slices.Concat(cur.Scope.Items, out.Impacts, out.Signals, out.Proposals))}
	cur.Decision = Decision{Note: detail}
	r.force(reason, detail, out, remaining, used)
	return nil
}

func (r *Run) force(reason Reason, detail string, out Outcome, remaining Scope, used Usage) {
	r.end(Exit{State: Forced, Reason: reason, Detail: detail, Version: out.Version,
		Unresolved: out.Unresolved, Remaining: remaining, Used: used})
}

func (r *Run) end(e Exit) {
	if e.Version == "" {
		e.Version = r.since()
	}
	r.state = e.State
	r.exit = e
}

// progress counts the changes not made before and those made before, and
// remembers them.
func (r *Run) progress(changes []Change) (fresh, repeated int) {
	for _, c := range changes {
		k := changeKey(c)
		if r.seenChanges[k] {
			repeated++
			continue
		}
		r.seenChanges[k] = true
		fresh++
	}
	return fresh, repeated
}

func changeKey(c Change) string {
	return fmt.Sprintf("%q %q %q", c.Object, c.Kind, c.Digest)
}

// toGive returns the tasks the outcome calls for that are to be given to the
// next layer, each once, in the order they first come; how many of what was
// called for were merged into a task called for by another source too; and
// how many were left out, a task given before whose input had not changed.
//
// Whether a task is given and which causes it keeps are decided apart: a task
// never given is given; a task given before is given again only if a change
// or a signal not seen before calls for it. A task that is given keeps every
// cause not seen before, proposals included.
func (r *Run) toGive(out Outcome) (items []Item, merged, already int) {
	type calls struct {
		n       int      // how many items called for the task
		fresh   []string // the causes not seen before, in order
		changed bool     // whether a change or a signal not seen before is among them
	}
	var order []task
	byTask := map[task]*calls{}
	note := func(i Item, changesInput bool) {
		k := taskOf(i)
		c := byTask[k]
		if c == nil {
			c = &calls{}
			byTask[k] = c
			order = append(order, k)
		}
		c.n++
		for _, cause := range i.Causes {
			if r.given[k][cause] || slices.Contains(c.fresh, cause) {
				continue
			}
			c.fresh = append(c.fresh, cause)
			c.changed = c.changed || changesInput
		}
	}
	for _, i := range out.Impacts {
		note(i, true)
	}
	for _, i := range out.Signals {
		note(i, true)
	}
	for _, i := range out.Proposals {
		note(i, false)
	}
	for _, k := range order {
		c := byTask[k]
		if _, before := r.given[k]; before && !c.changed {
			already += c.n
			continue
		}
		merged += c.n - 1
		items = append(items, Item{Object: k.object, Task: k.task, Causes: c.fresh})
	}
	return items, merged, already
}

// merge makes items one per task, with the causes of all its items, in the
// order the tasks first come.
func merge(items []Item) []Item {
	var out []Item
	at := map[task]int{}
	for _, i := range items {
		k := taskOf(i)
		n, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, Item{Object: i.Object, Task: i.Task})
			n = len(out) - 1
		}
		for _, c := range i.Causes {
			if !slices.Contains(out[n].Causes, c) {
				out[n].Causes = append(out[n].Causes, c)
			}
		}
	}
	return out
}

// RunRecord is a run's state as it is kept.
type RunRecord struct {
	ID       string
	Previous string
	// Generation and Revision order the records of a run: an attempt at the
	// run has its own generation, which Knowledge Runtime assigns, greater
	// than the attempts' before; each record it gives to keep has a revision
	// higher than the last.
	Generation int64
	Revision   int
	Budget     Budget
	Started    time.Time
	State      State
	Layers     []Layer
	Stalled    int
	Exit       Exit
}

// Record returns the run's state as last given to keep.
func (r *Run) Record() RunRecord {
	return RunRecord{ID: r.id, Previous: r.previous, Generation: r.generation, Revision: r.revision,
		Budget: r.budget, Started: r.started, State: r.state,
		Layers: slices.Clone(r.layers), Stalled: r.stalled, Exit: r.exit}
}

// fence makes the run an attempt of the given generation, its records
// counted from the first revision again.
func (r *Run) fence(generation int64) {
	r.generation = generation
	r.revision = 0
}

// toKeep returns the run's state to give to keep, as a new revision.
func (r *Run) toKeep() RunRecord {
	r.revision++
	return r.Record()
}

// Newer reports whether rec is newer than kept, a record of the same run:
// from a later attempt at it, or a later revision of the same attempt.
func (rec RunRecord) Newer(kept RunRecord) bool {
	if rec.Generation != kept.Generation {
		return rec.Generation > kept.Generation
	}
	return rec.Revision > kept.Revision
}

// RestoreRun takes up a run from its record.
func RestoreRun(rec RunRecord) (*Run, error) {
	switch {
	case rec.ID == "":
		return nil, errors.New("runner: the record has no run ID")
	case len(rec.Layers) == 0:
		return nil, errors.New("runner: the record has no layer")
	}
	if err := rec.Budget.validate(); err != nil {
		return nil, err
	}
	switch rec.State {
	case Running:
		if rec.Layers[len(rec.Layers)-1].Closed {
			return nil, errors.New("runner: a running run's last layer is closed")
		}
	case Completed, Waiting, Forced:
		if rec.Exit.State != rec.State {
			return nil, errors.New("runner: the record's state and exit disagree")
		}
	default:
		return nil, fmt.Errorf("runner: unknown state %q", rec.State)
	}
	r := &Run{id: rec.ID, previous: rec.Previous, generation: rec.Generation, revision: rec.Revision,
		budget: rec.Budget, started: rec.Started, state: rec.State,
		layers: slices.Clone(rec.Layers), stalled: rec.Stalled, exit: rec.Exit,
		given: map[task]map[string]bool{}, seenChanges: map[string]bool{}}
	for _, l := range r.layers {
		r.remember(l.Scope)
		for _, c := range l.Outcome.Changes {
			r.seenChanges[changeKey(c)] = true
		}
	}
	return r, nil
}
