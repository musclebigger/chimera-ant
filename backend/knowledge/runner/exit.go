package runner

// Reason is why a run was forced to stop.
type Reason string

const (
	// NoProgress: layer after layer made no change not made before.
	NoProgress Reason = "no_progress"
	// OutOfLayers, OutOfRounds, OutOfTime and OutOfTokens: a limit of the
	// budget was reached.
	OutOfLayers Reason = "layers"
	OutOfRounds Reason = "rounds"
	OutOfTime   Reason = "time"
	OutOfTokens Reason = "tokens"
	// Cancelled: whoever started the run stopped it.
	Cancelled Reason = "cancelled"
	// Failed: the space or Knowledge Runtime failed.
	Failed Reason = "failed"
	// Abandoned: the run was left running, as by a restart, and was found so.
	Abandoned Reason = "abandoned"
)

// Exit is how a run ended, kept so that it can be understood and taken up
// again: nothing unverified is marked done to make a run end.
type Exit struct {
	// State is Completed, Waiting or Forced.
	State State
	// Reason and Detail say why a run was forced to stop.
	Reason Reason
	Detail string
	// Version is the semantic version the run left.
	Version string
	// Unresolved are the items still open.
	Unresolved []Unresolved
	// Remaining is what a later run should take up: what the run had yet to
	// organize when it was forced to stop.
	Remaining Scope
	// Used is what the run used in all.
	Used Usage
}
