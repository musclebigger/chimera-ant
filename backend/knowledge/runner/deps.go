package runner

import (
	"context"
	"errors"
)

// What Knowledge Runner needs of the others, declared here so that it depends
// on none of them: Knowledge Runtime implements Knowledge, and the agents' side
// implements Space.

// ObjectID names an object of the semantic layer: a node, a relation, a
// concept, an index and so on.
type ObjectID string

// Change is a change that took effect in the semantic layer.
type Change struct {
	// ID is the change's stable identifier, which Knowledge Runtime assigns.
	ID     string
	Object ObjectID
	// Kind is what happened to the object, such as classified, merged,
	// concept activated or corrected.
	Kind string
	// Digest identifies what the object became: making the same change again
	// gives the same digest, which is how going round in circles shows.
	Digest string
}

// Item is an organization task for a layer: an object, what to do with it
// when that is known, and where the task comes from. An object and a task
// make one task, however many sources call for it.
type Item struct {
	Object ObjectID
	// Task is classify, consolidate, relate or abstract, or verify: verify
	// again an object a change affected (#14); empty leaves it to the space.
	Task string
	// Causes are the changes, signals and proposals the task comes from.
	// Knowledge Runtime tells each with one cause; Knowledge Runner merges
	// the causes of one task.
	Causes []string
}

// task identifies an organization task: its object and what to do with it.
type task struct {
	object ObjectID
	task   string
}

func taskOf(i Item) task { return task{i.Object, i.Task} }

// Unresolved is something the run's organization could not settle and that is
// still open: it waits for evidence, for outside input or for a later run.
type Unresolved struct {
	ID   string
	Note string
}

// Scope is what a layer organizes: its items, or, when Whole is set, all of
// the semantic layer, as when a check must be global.
type Scope struct {
	Whole bool
	Items []Item
}

func (s Scope) empty() bool { return !s.Whole && len(s.Items) == 0 }

// Outcome is what took effect during a layer and what it calls for, as
// Knowledge Runtime saw it.
type Outcome struct {
	// Version is the semantic version once the layer's changes took effect.
	Version string
	// Changes are the changes the run's commits made since the layer began,
	// corrections people made meanwhile included: a correction made while a
	// run goes on reaches the agents through the latest semantic version, and
	// what it affects is organized in the next layer.
	Changes []Change
	// Impacts are the objects those changes affect.
	Impacts []Item
	// Signals are what the state of the semantic indexes calls for: nodes
	// left unclassified piling up, duplicate candidates growing, a new
	// concept, an index changing much, an evidence source updated, a relation
	// across domains found.
	Signals []Item
	// Proposals are what the Semantic Agents judged is to be organized next.
	Proposals []Item
	// Unresolved are the still open unresolved items of what the run has
	// organized.
	Unresolved []Unresolved
	// Widen asks for the next layer to cover all of the semantic layer.
	Widen bool
}

// Knowledge is what Knowledge Runner needs of Knowledge Runtime.
type Knowledge interface {
	// Version returns the current semantic version.
	Version(ctx context.Context) (string, error)
	// Outcome returns what the commits of the given run made take effect
	// since the semantic version since, and what that calls for.
	Outcome(ctx context.Context, run, since string) (Outcome, error)
	// Begin assigns the next generation of the run with the given ID,
	// atomically: greater than every generation assigned to the run before,
	// whatever the clocks say. Each attempt at a run begins with it, and
	// stamps every record it gives to keep with its generation.
	Begin(ctx context.Context, run string) (int64, error)
	// SaveRun keeps the run's record only if it is newer than the one kept
	// (RunRecord.Newer); otherwise it keeps the one kept and fails with an
	// error that wraps ErrStaleRecord.
	//
	// That is all the ordering a run's records need. A write that lands late
	// comes from an attempt that had its generation; a retry begins only
	// after that attempt gave up, so its generation is greater, and its
	// records win whether the late write lands before or after them. An
	// attempt that gave up on Begin writes nothing, so a late Begin, whatever
	// generation it takes, keeps no one out: SaveRun must not refuse a record
	// for a generation assigned after it.
	SaveRun(ctx context.Context, r RunRecord) error
	// LoadRun returns the record kept for the run with the given ID, and
	// whether there is one.
	LoadRun(ctx context.Context, id string) (RunRecord, bool, error)
}

// Usage is what a run has used so far: the rounds the agents of the space
// took, and the tokens they processed, as their harnesses told them.
type Usage struct {
	Rounds int
	Tokens int64
}

// Limits are what the space may use in one run; a zero Tokens sets no limit
// on tokens.
type Limits struct {
	Rounds int
	Tokens int64
}

// Space is what Knowledge Runner needs of the space of Semantic Agents.
type Space interface {
	// Organize puts the first scope to the space and lets it work. Each time
	// the space goes quiet it calls idle with what the run has used so far:
	// a scope returned is the next layer to put to it; nil means the run is
	// over and the space is to conclude. It returns, with what the run used
	// in all, once the space has concluded, failing with an error that wraps
	// ErrRoundsExhausted or ErrTokensExhausted if the space went beyond its
	// limits, and with ctx's cause if ctx ends first.
	Organize(ctx context.Context, run string, first Scope, limits Limits, idle func(context.Context, Usage) (*Scope, error)) (Usage, error)
}

// ErrStaleRecord is wrapped by the error of Knowledge.SaveRun given a record
// not newer than the one kept.
var ErrStaleRecord = errors.New("runner: a newer record of the run is kept")

// ErrRoundsExhausted and ErrTokensExhausted are wrapped by the error of a
// Space that used up the rounds, or the tokens, it was given.
var (
	ErrRoundsExhausted = errors.New("runner: the space used up its rounds")
	ErrTokensExhausted = errors.New("runner: the space used up its tokens")
)
