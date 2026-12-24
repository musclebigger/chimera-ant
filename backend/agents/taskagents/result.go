package taskagents

import "knowledge/runtime"

// TrackState is where a task stands.
type TrackState string

const (
	// Dispatched: a Worker group works on it.
	Dispatched TrackState = "dispatched"
	// Returned: its report was returned, and the group works on it again.
	Returned TrackState = "returned"
	// Accepted: its work was accepted and written. It is over.
	Accepted TrackState = "accepted"
	// Dropped: Task Agents ended it without accepting its work. It is over.
	Dropped TrackState = "dropped"
	// Failed: its Worker group, its review or the writing of its work
	// failed, and the Evaluation stopped with it; Reason says how. It is
	// over: no one works on it any more.
	Failed TrackState = "failed"
)

// Track is Task Agents' record of a task: the round it was dispatched in,
// what it is about (its subject, its range, its measure) and what was asked,
// the data sources it reads, the items handed back by the semantic layer it
// is to settle, the Worker group doing it, where it stands, why
// it was returned each time, the latest report's summary, and why it was
// accepted or dropped, or how it failed.
type Track struct {
	Task    string
	Round   int
	Subject string
	Scope   string
	Measure string
	Brief   string
	Sources []string
	Covers  []string   `json:",omitempty"`
	Worker  string     `json:",omitempty"`
	State   TrackState `json:"State"`
	Returns []string   `json:",omitempty"`
	Summary string     `json:",omitempty"`
	Reason  string     `json:",omitempty"`
}

// Result is what an Evaluation came to: the answer and what it rests on, the
// semantic version the answer read (InitialVersion if none), the rounds it
// took, and the record of every task dispatched.
type Result struct {
	Answer  string
	Basis   string
	Version runtime.Version
	Rounds  int
	Tracks  []Track
}

// Memory is what a later Evaluation inherits of one: the question, how it
// was answered, and what was done for it.
type Memory struct {
	Question string
	Answer   string
	Basis    string
	Tracks   []Track
}

// Memory is what a later Evaluation of task inherits of r.
func (r Result) Memory(task Task) Memory {
	return Memory{Question: task.Package.Instruction, Answer: r.Answer, Basis: r.Basis, Tracks: r.Tracks}
}
