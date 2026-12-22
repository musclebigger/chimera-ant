package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"knowledge/runtime"
	"knowledge/semantic"
)

// tables are the tables of the objects of the semantic layer, by kind, in
// the order a baseline records them.
var tables = []struct {
	kind  semantic.ObjectKind
	table string
}{
	{semantic.KindDomain, "domains"},
	{semantic.KindConcept, "concepts"},
	{semantic.KindRelationType, "relation_types"},
	{semantic.KindNode, "nodes"},
	{semantic.KindRelation, "relations"},
	{semantic.KindEvidence, "evidence"},
	{semantic.KindEvidenceLink, "evidence_links"},
	{semantic.KindDataSource, "data_sources"},
	{semantic.KindRecheck, "rechecks"},
	{semantic.KindIndex, "indexes"},
	{semantic.KindUnresolved, "unresolved"},
	{semantic.KindRule, "rules"},
}

// adopt records, as a baseline version, the objects of the semantic layer
// that the change log does not hold as they are: written before the log
// began, or past it. Snapshots read the log only; without the baseline they
// would miss those objects, or have them out of date. With nothing to adopt,
// it records nothing.
func (s *Store) adopt(ctx context.Context) error {
	// Held for writing from the start: another opening the database at
	// once adopts nothing this one does.
	return immediately(ctx, s.db, adopt)
}

func adopt(t *txn) error {
	var changes []runtime.Change
	for _, k := range tables {
		found, err := t.unlogged(k.kind, k.table)
		if err != nil {
			return err
		}
		changes = append(changes, found...)
	}
	if len(changes) == 0 {
		return nil
	}
	v, err := t.Version()
	if err != nil {
		return err
	}
	v++
	// No one submits a baseline: it has no key, and takes none of a request.
	req := &runtime.Request{ID: fmt.Sprintf("CR-baseline-%d", v), Kind: runtime.Baseline,
		Reason: "objects written without the change log, adopted as they are", Submitted: time.Now().UTC(),
		Status: runtime.Committed, Version: v}
	for i := range changes {
		changes[i].Version, changes[i].Request = v, req.ID
	}
	return t.Record(req, changes)
}

// unlogged returns, as changes, the objects of kind in table that the log
// does not hold as they are: created, if it does not hold them at all;
// modified, from the last it holds, otherwise.
func (t *txn) unlogged(kind semantic.ObjectKind, table string) ([]runtime.Change, error) {
	// Objects are kept as JSON bytes, the log as JSON text: they are compared
	// as text.
	rows, err := t.q.QueryContext(t.ctx, `SELECT o.id, CAST(o.body AS TEXT), l.after FROM `+table+` o
		LEFT JOIN (`+latest+`) l ON l.object = o.id
		WHERE l.after IS NULL OR l.after <> CAST(o.body AS TEXT) ORDER BY o.id`, kind, int64(1)<<62)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changes []runtime.Change
	for rows.Next() {
		var id, body string
		var logged sql.NullString
		if err := rows.Scan(&id, &body, &logged); err != nil {
			return nil, err
		}
		c := runtime.Change{Kind: kind, Object: id, Type: runtime.Created, After: []byte(body)}
		if logged.Valid {
			c.Type, c.Before = runtime.Modified, []byte(logged.String)
		}
		changes = append(changes, c)
	}
	return changes, rows.Err()
}
