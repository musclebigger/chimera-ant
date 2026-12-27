package taskagents

import "time"

// Fact is something Task Agents did in their work on a task, told as it
// happens: a round's decision, the first build, and each task's dispatch,
// reports and their review. It is apart from the events of their
// collaborations (Space.Emit), which are what their agents said and did.
type Fact struct {
	Kind FactKind
	// Round is the round it is of.
	Round int
	// Task is the task it is of, "" for a fact of the round's.
	Task string
	// Worker is the Worker group that reported, for a task's fact once one
	// has.
	Worker string
	// Collaboration is the ID of the collaboration the fact came of: the
	// space's that decided, for FactDecided; the Worker group's that
	// reported, for FactReported, as the group says; the space's that
	// reviewed the report, for FactReturned, FactAccepted and FactDropped,
	// "" when the code returned or dropped it without the space.
	Collaboration string
	// Detail is what the decision was, for FactDecided; the semantic version
	// released, for FactBuilt; the report's summary, for FactReported; why,
	// for FactReturned, FactAccepted, FactDropped and FactFailed.
	Detail string
	Time   time.Time
}

// FactKind is what kind of fact a Fact is.
type FactKind string

const (
	// FactDecided: the space decided the round, to answer or to dispatch.
	FactDecided FactKind = "decided"
	// FactBuilding: the first build is waited for, before the second round
	// decides.
	FactBuilding FactKind = "building"
	// FactBuilt: the first build was released.
	FactBuilt FactKind = "built"
	// FactDispatched: a task was dispatched to a Worker group.
	FactDispatched FactKind = "dispatched"
	// FactReported: a Worker group reported on its task, which is reviewed.
	FactReported FactKind = "reported"
	// FactReturned: the report was returned; the group works on the task
	// again.
	FactReturned FactKind = "returned"
	// FactAccepted: the task's work was accepted and written.
	FactAccepted FactKind = "accepted"
	// FactDropped: the task was ended without its work accepted.
	FactDropped FactKind = "dropped"
	// FactFailed: the task failed, and the Evaluation stopped with it.
	FactFailed FactKind = "failed"
)

// tell tells f, of the current round, to the Evaluation's Facts, if set.
// Facts are told one at a time, in the order they happen.
func (r *run) tell(f Fact) {
	if r.e.Facts == nil {
		return
	}
	r.facts.Lock()
	defer r.facts.Unlock()
	if f.Round == 0 {
		f.Round = r.round
	}
	f.Time = time.Now().UTC()
	r.e.Facts(f)
}
