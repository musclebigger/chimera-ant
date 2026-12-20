package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/semantic"
)

// A snapshot reads the change log: an object at a version is what the last
// change of it at that version or before left. What the log holds of a
// committed version never changes, so a snapshot holds no transaction: each
// read is a query of its own, and commits go on while a snapshot is read.

// Snapshot implements runtime.Store.
func (s *Store) Snapshot(ctx context.Context, v runtime.Version, f func(runtime.Snapshot) error) error {
	t := &txn{ctx: ctx, q: s.db}
	current, err := t.Version()
	if err != nil {
		return err
	}
	if v == runtime.Latest {
		v = current
	}
	if v < runtime.InitialVersion || v > current {
		return fmt.Errorf("%w: version %d, the latest is %d", runtime.ErrNoVersion, v, current)
	}
	return f(&snapshot{t: t, v: v})
}

type snapshot struct {
	t *txn
	v runtime.Version
}

// latest is the query for the objects of a kind as they were at a version,
// each its last change at the version or before; ?1 is the kind, ?2 the
// version.
const latest = `SELECT c.object, c.after FROM changes c WHERE c.kind = ?1 AND c.version <= ?2
	AND c.id = (SELECT max(d.id) FROM changes d WHERE d.kind = ?1 AND d.object = c.object AND d.version <= ?2)`

func (s *snapshot) Version() runtime.Version { return s.v }

func (s *snapshot) Ontology() (runtime.Version, error) {
	var v sql.NullInt64
	err := s.t.q.QueryRowContext(s.t.ctx, "SELECT max(version) FROM changes WHERE kind IN (?, ?) AND version <= ?",
		semantic.KindConcept, semantic.KindRelationType, s.v).Scan(&v)
	if err != nil || !v.Valid {
		return runtime.InitialVersion, err
	}
	return runtime.Version(v.Int64), nil
}

func (s *snapshot) IDs(kind semantic.ObjectKind) ([]string, error) {
	return s.t.ids("SELECT DISTINCT object FROM changes WHERE kind = ? AND version <= ?", kind, s.v)
}

// at reads the object of kind with id as it was at the snapshot's version.
func at[T any](s *snapshot, kind semantic.ObjectKind, id string) (*T, error) {
	var after string
	err := s.t.q.QueryRowContext(s.t.ctx, "SELECT after FROM changes WHERE kind = ? AND object = ? AND version <= ? ORDER BY id DESC LIMIT 1",
		kind, id, s.v).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s %s at version %d", semantic.ErrNotFound, kind, id, s.v)
	}
	if err != nil {
		return nil, err
	}
	var obj T
	if err := json.Unmarshal([]byte(after), &obj); err != nil {
		return nil, fmt.Errorf("sqlite: %s %s at version %d: %w", kind, id, s.v, err)
	}
	return &obj, nil
}

// where reads the objects of kind as they were at the snapshot's version
// whose JSON field is value, in order of their IDs.
func where[T any](s *snapshot, kind semantic.ObjectKind, field, value string) ([]*T, error) {
	rows, err := s.t.q.QueryContext(s.t.ctx, "SELECT after FROM ("+latest+") WHERE json_extract(after, ?3) = ?4 ORDER BY object",
		kind, s.v, "$."+field, value)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []*T
	for rows.Next() {
		var after string
		if err := rows.Scan(&after); err != nil {
			return nil, err
		}
		var obj T
		if err := json.Unmarshal([]byte(after), &obj); err != nil {
			return nil, fmt.Errorf("sqlite: %s at version %d: %w", kind, s.v, err)
		}
		all = append(all, &obj)
	}
	return all, rows.Err()
}

func (s *snapshot) Domain(id string) (*semantic.Domain, error) {
	return at[semantic.Domain](s, semantic.KindDomain, id)
}

func (s *snapshot) Concept(id string) (*semantic.Concept, error) {
	return at[semantic.Concept](s, semantic.KindConcept, id)
}

func (s *snapshot) RelationType(id string) (*semantic.RelationType, error) {
	return at[semantic.RelationType](s, semantic.KindRelationType, id)
}

func (s *snapshot) Node(id string) (*semantic.Node, error) {
	return at[semantic.Node](s, semantic.KindNode, id)
}

func (s *snapshot) Relation(id string) (*semantic.Relation, error) {
	return at[semantic.Relation](s, semantic.KindRelation, id)
}

func (s *snapshot) Evidence(id string) (*semantic.Evidence, error) {
	return at[semantic.Evidence](s, semantic.KindEvidence, id)
}

func (s *snapshot) Index(id string) (*semantic.Index, error) {
	return at[semantic.Index](s, semantic.KindIndex, id)
}

func (s *snapshot) MergedInto(node string) ([]*semantic.Node, error) {
	return where[semantic.Node](s, semantic.KindNode, "MergedInto", node)
}

func (s *snapshot) EvidenceOf(kind semantic.ObjectKind, id string) ([]*semantic.Evidence, error) {
	field := map[semantic.ObjectKind]string{semantic.KindNode: "Node", semantic.KindRelation: "Relation"}[kind]
	if field == "" {
		return nil, fmt.Errorf("%w: evidence is attached to nodes and relations, not to a %s", semantic.ErrInvalid, kind)
	}
	return where[semantic.Evidence](s, semantic.KindEvidence, field, id)
}

func (s *snapshot) Work(id string) (*production.Work, error) { return s.t.Work(id) }
