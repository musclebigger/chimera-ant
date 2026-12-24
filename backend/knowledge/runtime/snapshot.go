package runtime

import (
	"context"
	"errors"

	"knowledge/production"
	"knowledge/semantic"
)

// Semantic versions read consistently (#11). Every committed version stays
// readable as it was: the Semantic Change Log keeps each object as every
// commit left it, so the semantic layer at a version is, for each object, what
// the last commit of it at that version or before left; nothing is copied.
// Reads at a version give the same whatever is committed meanwhile, so the
// reads of one logical query, made at its version, never see a half-made
// change. A correction is a later version and leaves the earlier ones as they
// were.

// Latest names the latest committed version, as it is when a snapshot is
// opened.
const Latest Version = -1

// ErrNoVersion is wrapped by the error of reading a version that was never
// committed.
var ErrNoVersion = errors.New("runtime: no such semantic version")

// Snapshot is the semantic layer as it was at a committed version. Each
// getter fails with an error that wraps semantic.ErrNotFound for an object
// that did not exist at the version.
type Snapshot interface {
	// Version is the semantic version the snapshot is of.
	Version() Version
	// Ontology is the ontology version the semantic version is bound to: the
	// last version at it or before that changed a concept or a relation
	// type, InitialVersion if none did.
	Ontology() (Version, error)
	// IDs returns the IDs of the objects of the kind, invalidated and merged
	// ones included, in order.
	IDs(kind semantic.ObjectKind) ([]string, error)
	Domain(id string) (*semantic.Domain, error)
	Concept(id string) (*semantic.Concept, error)
	RelationType(id string) (*semantic.RelationType, error)
	Node(id string) (*semantic.Node, error)
	Relation(id string) (*semantic.Relation, error)
	Evidence(id string) (*semantic.Evidence, error)
	Index(id string) (*semantic.Index, error)
	Unresolved(id string) (*semantic.Unresolved, error)
	Rule(id string) (*semantic.Rule, error)
	EvidenceLink(id string) (*semantic.EvidenceLink, error)
	DataSource(id string) (*semantic.DataSource, error)
	Recheck(id string) (*semantic.Recheck, error)
	// MergedInto returns the nodes merged into the node.
	MergedInto(node string) ([]*semantic.Node, error)
	// OpenUnresolved returns the items open at the version, in order.
	OpenUnresolved() ([]*semantic.Unresolved, error)
	// LinksOf returns the evidence links to the node or the relation, and
	// LinksFrom those of the evidence: invalidated ones included, in order.
	LinksOf(kind semantic.ObjectKind, id string) ([]*semantic.EvidenceLink, error)
	LinksFrom(evidence string) ([]*semantic.EvidenceLink, error)
}

// At runs f on the semantic layer as it was at version v: a committed version,
// or Latest. Reading a version never committed fails with an error that wraps
// ErrNoVersion.
func (rt *Runtime) At(ctx context.Context, v Version, f func(Snapshot) error) error {
	return rt.store.Snapshot(ctx, v, f)
}

// TraceRelationAt traces the relation with the given ID back to the knowledge
// production layer, as the semantic layer was at version v.
func (rt *Runtime) TraceRelationAt(ctx context.Context, v Version, id string) (RelationTrace, error) {
	var t RelationTrace
	err := rt.store.Snapshot(ctx, v, func(s Snapshot) error {
		var err error
		t, err = traceRelation(tracedAt{Snapshot: s, rt: rt, ctx: ctx}, id)
		return err
	})
	return t, err
}

// TraceAt traces the node with the given ID back to the knowledge production
// layer, as the semantic layer was at version v.
func (rt *Runtime) TraceAt(ctx context.Context, v Version, node string) (Trace, error) {
	var t Trace
	err := rt.store.Snapshot(ctx, v, func(s Snapshot) error {
		var err error
		t, err = trace(tracedAt{Snapshot: s, rt: rt, ctx: ctx}, node, newTracing())
		return err
	})
	return t, err
}

// tracedAt is what tracing at a version reads: the snapshot, and the work its
// nodes come from. Work is not of a version; the work a node at a version
// comes from was written before it, and is never changed.
type tracedAt struct {
	Snapshot
	rt  *Runtime
	ctx context.Context
}

func (t tracedAt) Work(id string) (*production.Work, error) {
	var w *production.Work
	err := t.rt.store.View(t.ctx, func(r Reader) (err error) {
		w, err = r.Work(id)
		return err
	})
	return w, err
}
