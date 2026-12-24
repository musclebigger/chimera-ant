package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	ids, err := s.t.ids("SELECT DISTINCT object FROM changes WHERE kind = ? AND version <= ?", kind, s.v)
	if err != nil || kind != semantic.KindEvidenceLink {
		return ids, err
	}
	// And the links that evidence attached before #5 became.
	for _, field := range []string{"Node", "Relation"} {
		old, err := s.t.ids("SELECT 'L-' || object FROM ("+latest+") WHERE json_extract(after, ?3) IS NOT NULL",
			semantic.KindEvidence, s.v, "$."+field)
		if err != nil {
			return nil, err
		}
		ids = append(ids, old...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// object reads, as JSON, the object of kind with id as it was at the
// snapshot's version.
func (s *snapshot) object(kind semantic.ObjectKind, id string) (string, error) {
	var after string
	err := s.t.q.QueryRowContext(s.t.ctx, "SELECT after FROM changes WHERE kind = ? AND object = ? AND version <= ? ORDER BY id DESC LIMIT 1",
		kind, id, s.v).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %s %s at version %d", semantic.ErrNotFound, kind, id, s.v)
	}
	return after, err
}

// at reads the object of kind with id as it was at the snapshot's version.
func at[T any](s *snapshot, kind semantic.ObjectKind, id string) (*T, error) {
	after, err := s.object(kind, id)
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
	raw, err := s.raw(kind, field, value)
	if err != nil {
		return nil, err
	}
	all := make([]*T, len(raw))
	for i, r := range raw {
		all[i] = new(T)
		if err := json.Unmarshal([]byte(r), all[i]); err != nil {
			return nil, fmt.Errorf("sqlite: %s at version %d: %w", kind, s.v, err)
		}
	}
	return all, nil
}

// raw reads, as JSON, the objects of kind as they were at the snapshot's
// version whose JSON field is value, in order of their IDs.
func (s *snapshot) raw(kind semantic.ObjectKind, field, value string) ([]string, error) {
	rows, err := s.t.q.QueryContext(s.t.ctx, "SELECT after FROM ("+latest+") WHERE json_extract(after, ?3) = ?4 ORDER BY object",
		kind, s.v, "$."+field, value)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var after string
		if err := rows.Scan(&after); err != nil {
			return nil, err
		}
		all = append(all, after)
	}
	return all, rows.Err()
}

// attachedLinks are the links that evidence attached before #5, as it was at
// the snapshot's version, became: of the evidence whose JSON field is value.
func (s *snapshot) attachedLinks(field, value string) ([]*semantic.EvidenceLink, error) {
	raw, err := s.raw(semantic.KindEvidence, field, value)
	if err != nil {
		return nil, err
	}
	var links []*semantic.EvidenceLink
	for _, r := range raw {
		var a attached
		if err := json.Unmarshal([]byte(r), &a); err != nil {
			return nil, err
		}
		if a.Node == "" && a.Relation == "" {
			continue
		}
		var to ending
		kind, id := a.target()
		switch body, err := s.object(kind, id); {
		case err == nil:
			if to, err = ended(body); err != nil {
				return nil, err
			}
		case !errors.Is(err, semantic.ErrNotFound):
			return nil, err
		}
		data, err := a.link(to, s.t, s.v)
		if err != nil {
			return nil, err
		}
		l := new(semantic.EvidenceLink)
		if err := json.Unmarshal(data, l); err != nil {
			return nil, err
		}
		links = append(links, l)
	}
	return links, nil
}

// links are the links of the snapshot's version whose JSON field is value,
// and those that evidence attached before #5 became, whose field of the
// evidence is attachedField: in order of their IDs.
func (s *snapshot) links(field, value, attachedField string) ([]*semantic.EvidenceLink, error) {
	links, err := where[semantic.EvidenceLink](s, semantic.KindEvidenceLink, field, value)
	if err != nil {
		return nil, err
	}
	old, err := s.attachedLinks(attachedField, value)
	if err != nil {
		return nil, err
	}
	links = append(links, old...)
	slices.SortFunc(links, func(a, b *semantic.EvidenceLink) int { return strings.Compare(a.ID, b.ID) })
	return links, nil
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
	e, err := at[semantic.Evidence](s, semantic.KindEvidence, id)
	if err != nil {
		return nil, err
	}
	return attachedEvidence(e), nil
}

func (s *snapshot) Index(id string) (*semantic.Index, error) {
	return at[semantic.Index](s, semantic.KindIndex, id)
}

func (s *snapshot) Rule(id string) (*semantic.Rule, error) {
	return at[semantic.Rule](s, semantic.KindRule, id)
}

func (s *snapshot) Unresolved(id string) (*semantic.Unresolved, error) {
	return at[semantic.Unresolved](s, semantic.KindUnresolved, id)
}

func (s *snapshot) Recheck(id string) (*semantic.Recheck, error) {
	return at[semantic.Recheck](s, semantic.KindRecheck, id)
}

func (s *snapshot) DataSource(id string) (*semantic.DataSource, error) {
	return at[semantic.DataSource](s, semantic.KindDataSource, id)
}

func (s *snapshot) EvidenceLink(id string) (*semantic.EvidenceLink, error) {
	l, err := at[semantic.EvidenceLink](s, semantic.KindEvidenceLink, id)
	if !errors.Is(err, semantic.ErrNotFound) || !strings.HasPrefix(id, "L-") {
		return l, err
	}
	old, oldErr := s.attachedLinks("ID", strings.TrimPrefix(id, "L-"))
	if oldErr != nil || len(old) == 0 {
		return nil, errors.Join(err, oldErr)
	}
	return old[0], nil
}

func (s *snapshot) MergedInto(node string) ([]*semantic.Node, error) {
	return where[semantic.Node](s, semantic.KindNode, "MergedInto", node)
}

func (s *snapshot) OpenUnresolved() ([]*semantic.Unresolved, error) {
	return where[semantic.Unresolved](s, semantic.KindUnresolved, "State", string(semantic.ItemOpen))
}

func (s *snapshot) LinksOf(kind semantic.ObjectKind, id string) ([]*semantic.EvidenceLink, error) {
	field := map[semantic.ObjectKind]string{semantic.KindNode: "Node", semantic.KindRelation: "Relation"}[kind]
	if field == "" {
		return nil, fmt.Errorf("%w: evidence is linked to nodes and relations, not to a %s", semantic.ErrInvalid, kind)
	}
	return s.links(field, id, field)
}

func (s *snapshot) LinksFrom(evidence string) ([]*semantic.EvidenceLink, error) {
	return s.links("Evidence", evidence, "ID")
}
