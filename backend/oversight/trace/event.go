// Package trace is Human Behavior Trace (blueprint object 57, #15): a probe
// that records how people observe, investigate and intervene on the two
// control planes, Agent Behavior Trace and Knowledge Control Plane, without
// getting in their way. It is what Producer learns reusable experience from.
//
// One event contract serves both planes. An event says who did what, on
// which plane, in which evaluation run, to which object at which version,
// with what in view, why if they said so, and which formal record came of
// it. It refers to the other formal records, an agent's runtime trace, a
// Semantic Diff, a correction, by their IDs, and copies none of them: what a
// correction changed and whether it holds is the correction's record, kept by
// Knowledge Runtime whether the probe works or not.
//
// A Recorder takes events in without ever blocking or failing the one who
// records them; it writes them to a Store in the background, each once, and
// counts what it could not record, so that a loss is seen, and found again
// against the formal records with Unrecorded.
//
// The store in a SQLite database is in package sqlite.
package trace

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// ErrInvalid is wrapped by the error of an event that breaks the contract.
var ErrInvalid = errors.New("trace: invalid event")

// Plane is the control plane an event happened on.
type Plane string

const (
	AgentTrace Plane = "agent-trace" // Agent Behavior Trace (object 36)
	KCP        Plane = "kcp"         // Knowledge Control Plane (object 32)
)

// Kind is what a person did.
type Kind string

const (
	// Observed: looked at an object. Looking says nothing of whether it is
	// right.
	Observed Kind = "observed"
	// Investigated: looked into one, its evidence unfolded or its versions
	// compared.
	Investigated Kind = "investigated"
	// Corrected: corrected a result.
	Corrected Kind = "corrected"
	// RuleAdded: set or revised a rule for later judgment.
	RuleAdded Kind = "rule-added"
	// Revoked: took back a correction or a rule.
	Revoked Kind = "revoked"
)

// Feedback reports whether a person doing what k is says something of what
// they saw: a correction, a rule or a revocation does; observing and
// investigating do not.
func (k Kind) Feedback() bool { return slices.Contains([]Kind{Corrected, RuleAdded, Revoked}, k) }

var kinds = []Kind{Observed, Investigated, Corrected, RuleAdded, Revoked}

// Ref refers to a record kept elsewhere: of a kind ("node", "diff",
// "correction", "run", "trace", "evidence"...), by ID, at a version where it
// has one.
type Ref struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int64  `json:"version,omitempty"`
}

func (r Ref) String() string {
	if r.Version != 0 {
		return fmt.Sprintf("%s %s@%d", r.Kind, r.ID, r.Version)
	}
	return r.Kind + " " + r.ID
}

// Reason is why a person did what they did: what they said, if they said
// anything; the probe never infers it.
type Reason struct {
	Stated bool   `json:"stated"`
	Text   string `json:"text,omitempty"`
}

// Said is the reason a person stated.
func Said(text string) Reason { return Reason{Stated: true, Text: text} }

// Unknown is the reason of what a person did without saying why.
var Unknown = Reason{}

// Event is what a person did on a control plane: who, in which evaluation
// run, what, to which object, with which records in view, why, and the
// formal record that came of it, a correction for one, at the time it
// happened.
type Event struct {
	// ID is the event's, given where it happened: recording it again
	// records nothing new.
	ID      string `json:"id"`
	Actor   string `json:"actor"`
	Run     string `json:"run,omitempty"`
	Plane   Plane  `json:"plane"`
	Kind    Kind   `json:"kind"`
	Target  Ref    `json:"target"`
	Context []Ref  `json:"context,omitempty"`
	Reason  Reason `json:"reason"`
	// Result is the formal record of a correction, a rule or a revocation:
	// Knowledge Runtime's correction, or a run's for a correction of a run.
	Result *Ref      `json:"result,omitempty"`
	At     time.Time `json:"at"`
}

// Check reports, as an error wrapping ErrInvalid, whether e breaks the
// contract.
func (e Event) Check() error {
	switch {
	case e.ID == "" || e.Actor == "":
		return fmt.Errorf("%w: an event names itself and who acted", ErrInvalid)
	case e.Plane != AgentTrace && e.Plane != KCP:
		return fmt.Errorf("%w: event %s on no control plane, %q", ErrInvalid, e.ID, e.Plane)
	case !slices.Contains(kinds, e.Kind):
		return fmt.Errorf("%w: event %s of no kind, %q", ErrInvalid, e.ID, e.Kind)
	case !e.Target.named():
		return fmt.Errorf("%w: event %s names no object it was done to", ErrInvalid, e.ID)
	case slices.ContainsFunc(e.Context, func(r Ref) bool { return !r.named() }):
		return fmt.Errorf("%w: event %s has in view a record it does not name", ErrInvalid, e.ID)
	case e.Reason.Stated != (e.Reason.Text != ""):
		return fmt.Errorf("%w: event %s: a reason stated says something, and one unknown nothing", ErrInvalid, e.ID)
	case e.Kind.Feedback() && (e.Result == nil || !e.Result.named()):
		return fmt.Errorf("%w: event %s: what was %s names the formal record it made", ErrInvalid, e.ID, e.Kind)
	case !e.Kind.Feedback() && e.Result != nil:
		return fmt.Errorf("%w: event %s: what was %s made no formal record", ErrInvalid, e.ID, e.Kind)
	case e.At.IsZero():
		return fmt.Errorf("%w: event %s says not when it happened", ErrInvalid, e.ID)
	}
	return nil
}

func (r Ref) named() bool { return r.Kind != "" && r.ID != "" }
