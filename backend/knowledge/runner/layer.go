package runner

import "time"

// Layer is one layer of a Semantic Run: from putting a scope to the space
// until the space goes quiet. Within it, the Semantic Agents hand the work on
// among themselves; between layers, Knowledge Runner decides.
type Layer struct {
	Number int
	Scope  Scope
	// Since is the semantic version the layer began at.
	Since   string
	Started time.Time
	// The rest is set once the layer is over.
	Closed   bool
	Ended    time.Time
	Outcome  Outcome
	Decision Decision
	// Used is what the run had used when the layer was over.
	Used Usage
}

// Decision is what Knowledge Runner made of a layer's outcome, and why, kept
// so that whether a run went on, and with what, can be checked.
type Decision struct {
	// Continue says whether a next layer followed.
	Continue bool
	// NewChanges and RepeatedChanges count the layer's changes not made
	// before in the run, and those made before.
	NewChanges, RepeatedChanges int
	// Items counts what the layer called for, impacts, signals and
	// proposals; AlreadyOrganized how many of them a layer was given before,
	// and so were left out.
	Items, AlreadyOrganized int
	// Note says why in words.
	Note string
}

func (l *Layer) close(out Outcome, used Usage, now time.Time) {
	l.Closed = true
	l.Ended = now
	l.Outcome = out
	l.Used = used
}
