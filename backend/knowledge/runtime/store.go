package runtime

import (
	"context"

	"knowledge/production"
	"knowledge/runner"
	"knowledge/semantic"
)

// Store keeps the objects of Knowledge Runtime. It is the storage only: what
// may be written, by whom, is Runtime's to check.
type Store interface {
	// Update runs f in one transaction: everything f writes takes effect
	// together if f returns nil, and nothing does otherwise.
	Update(ctx context.Context, f func(Tx) error) error
	// View runs f on a consistent view of the objects.
	View(ctx context.Context, f func(Reader) error) error
	// Snapshot runs f on the semantic layer as it was at version v, a
	// committed version or Latest; any other fails with an error that wraps
	// ErrNoVersion.
	Snapshot(ctx context.Context, v Version, f func(Snapshot) error) error
	Close() error
}

// Reader reads the objects. Each getter fails with an error that wraps
// semantic.ErrNotFound for an ID it does not hold.
type Reader interface {
	Work(id string) (*production.Work, error)
	// WorksFor returns the work written for the task, in order.
	WorksFor(task string) ([]*production.Work, error)
	Domain(id string) (*semantic.Domain, error)
	Concept(id string) (*semantic.Concept, error)
	RelationType(id string) (*semantic.RelationType, error)
	Node(id string) (*semantic.Node, error)
	Relation(id string) (*semantic.Relation, error)
	Evidence(id string) (*semantic.Evidence, error)
	Index(id string) (*semantic.Index, error)
	// Referrers returns the live objects that refer to the object: what
	// would be left referring to something no longer in effect if it were
	// invalidated.
	Referrers(kind semantic.ObjectKind, id string) ([]Ref, error)
	// MergedInto returns the nodes merged into the node.
	MergedInto(node string) ([]*semantic.Node, error)
	// Built returns what is built on a domain, a concept or a relation type:
	// the live objects referring to it, and the nodes of it merged into
	// others.
	Built(kind semantic.ObjectKind, id string) ([]Ref, error)
	// Syntheses returns the syntheses drawn from the node that are in
	// effect, themselves or merged into another.
	Syntheses(node string) ([]string, error)
	EvidenceLink(id string) (*semantic.EvidenceLink, error)
	// LinksOf returns the evidence links to the node or the relation, and
	// LinksFrom those of the evidence: invalidated ones included, in order.
	LinksOf(kind semantic.ObjectKind, id string) ([]*semantic.EvidenceLink, error)
	LinksFrom(evidence string) ([]*semantic.EvidenceLink, error)
	DataSource(id string) (*semantic.DataSource, error)
	Recheck(id string) (*semantic.Recheck, error)
	// OpenRechecks returns the rechecks waiting for their objects to be
	// verified again, in order.
	OpenRechecks() ([]*semantic.Recheck, error)
	Unresolved(id string) (*semantic.Unresolved, error)
	// Rule returns the rule with id; Rules, the rules in effect, in order.
	Rule(id string) (*semantic.Rule, error)
	Rules() ([]*semantic.Rule, error)
	// UnresolvedOf returns what the index left to organize, settled or
	// not, and OpenUnresolved what the live indexes leave open: in order.
	UnresolvedOf(index string) ([]*semantic.Unresolved, error)
	OpenUnresolved() ([]*semantic.Unresolved, error)
	// FindIndexes returns the live indexes whose scope says scope, as
	// words in it, and that cover concept: either, if empty, any.
	FindIndexes(scope, concept string) ([]*semantic.Index, error)
	// EvidenceFrom returns the live evidence read from the data source.
	EvidenceFrom(source string) ([]*semantic.Evidence, error)

	// The Semantic Change Log.

	// Version returns the current semantic version: the latest a request
	// committed, InitialVersion before any did.
	Version() (Version, error)
	// RequestByKey returns the request last recorded under the idempotency
	// key, failed or not.
	RequestByKey(key string) (*Request, error)
	// Requests returns the requests the filter selects, in the order they
	// were recorded.
	Requests(f RequestFilter) ([]*Request, error)
	// Changes returns the changes the filter selects, in their order.
	Changes(f ChangeFilter) ([]Change, error)

	// Semantic Runs' records.

	// Run returns the record kept for the run with id.
	Run(id string) (*runner.RunRecord, error)
	// Runs returns the records of the runs in a state, or of all if state
	// is empty, in the order they started.
	Runs(state runner.State) ([]*runner.RunRecord, error)
	// Build returns the first build kept for the Evaluation.
	Build(evaluation string) (*runner.Build, error)
	// BuildFor returns the Evaluation whose first round dispatched the task:
	// whose first build waits for it, or did, until it was dropped.
	BuildFor(task string) (string, error)

	// The backlog.

	// WaitingCandidates returns up to limit, 0 for all, of the candidates
	// of the work kept that no node was made of and no bypass run took up,
	// and those a run took and put back, in the order they were written;
	// not those of the tasks a first build neither ready nor ended waits
	// for, which are its own to organize.
	WaitingCandidates(limit int) ([]semantic.Source, error)
	// WaitingRechecks returns up to limit, 0 for all, of the open rechecks
	// no bypass run took up since they last changed, and those a run took
	// and put back, whatever came of them, each at the version it last
	// changed at.
	WaitingRechecks(limit int) ([]BacklogEntry, error)
	// BacklogEntry returns what is kept of something of the backlog, and
	// whether anything is.
	BacklogEntry(kind, ref string) (BacklogEntry, bool, error)
	// WaitingLeft returns up to limit, 0 for all, of what runs left that
	// waits, tasks and the whole layer, in the order they were left.
	WaitingLeft(limit int) ([]BacklogEntry, error)
	// Claimed returns what the run took up and holds.
	Claimed(run string) ([]BacklogEntry, error)
	// Bypassing returns who holds the backlog.
	Bypassing() (Bypassing, error)
}

// Tx reads and writes the objects in a transaction.
type Tx interface {
	Reader
	// Insert writes a new object: a *production.Work or one of the
	// semantic layer's. It fails with an error that wraps
	// semantic.ErrExists if one of its kind has its ID.
	Insert(obj any) error
	// Save writes an object of the semantic layer that exists, as it now
	// is. Work is never saved again.
	Save(obj any) error
	// Record records a change request and the changes it committed, and
	// gives each change its ID. Nothing recorded is ever changed.
	Record(req *Request, changes []Change) error
	// NextGeneration assigns the run with id its next generation, greater
	// than every one assigned to it before.
	NextGeneration(run string) (int64, error)
	// KeepRun keeps a run's record, in place of the one kept.
	KeepRun(rec runner.RunRecord) error
	// KeepBuild keeps an Evaluation's first build, in place of the one kept.
	KeepBuild(b runner.Build) error
	// KeepBacklog keeps what a bypass run did with something of the
	// backlog, in place of what was kept.
	KeepBacklog(e BacklogEntry) error
	// SetBypassing keeps who holds the backlog.
	SetBypassing(b Bypassing) error
}

// Ref names an object.
type Ref struct {
	Kind semantic.ObjectKind
	ID   string
}
