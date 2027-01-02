// Package sqlite keeps Knowledge Runtime in a SQLite database: it implements
// the runtime's Store. It uses the pure Go driver modernc.org/sqlite, so the
// backend builds without cgo.
//
// Each kind of object has a table: the object itself as JSON, and its
// references as columns that foreign keys hold to what they refer to. The
// Semantic Change Log has two: change requests, and the changes they
// committed. Beside Knowledge Runtime's checks, the database refuses on its
// own what must never happen: deleting an object, changing work once written,
// moving evidence, its links or a node's sources, changing the log, and two
// requests committing one version.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"knowledge/production"
	"knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// Store is Knowledge Runtime's store in a SQLite database.
type Store struct{ db *sql.DB }

var _ runtime.Store = (*Store)(nil)

// Open opens the database at path, creating it and its tables if need be.
func Open(path string) (*Store, error) {
	// The path as a file URI: a # or a % in it is part of the path.
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path),
		RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: writes are serialized, and every transaction sees
	// the foreign keys on.
	db.SetMaxOpenConns(1)
	if err := migrateEvidence(context.Background(), db); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite: move evidence to its links: %w", err)
	}
	if err := createTables(context.Background(), db); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite: create the tables: %w", err)
	}
	s := &Store{db: db}
	// What was rechecked creating them is adopted with the rest written
	// without the log.
	if err := s.adopt(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite: adopt the objects written without the change log: %w", err)
	}
	return s, nil
}

// OpenReadOnly opens the database at path, which Open made, to read alone:
// it creates, migrates and adopts nothing, and refuses every write, so that
// what only reads it, such as a tool server, needs no right to write and
// changes nothing.
func OpenReadOnly(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path),
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Made reports whether the database has its tables. One OpenReadOnly opens
// while Open first makes it is there before they are.
func (s *Store) Made(ctx context.Context) (bool, error) {
	var tables int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'change_requests'").Scan(&tables)
	return tables > 0, err
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

var schema = `
CREATE TABLE IF NOT EXISTS works (
	id TEXT PRIMARY KEY, worker TEXT NOT NULL, task TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS candidates (
	work TEXT NOT NULL REFERENCES works(id), id TEXT NOT NULL, PRIMARY KEY (work, id));
CREATE TABLE IF NOT EXISTS domains (
	id TEXT PRIMARY KEY, state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS concepts (
	id TEXT PRIMARY KEY, domain TEXT NOT NULL REFERENCES domains(id), state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS relation_types (
	id TEXT PRIMARY KEY, state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS nodes (
	id TEXT PRIMARY KEY, domain TEXT NOT NULL REFERENCES domains(id),
	concept TEXT REFERENCES concepts(id), merged_into TEXT REFERENCES nodes(id),
	state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS node_sources (
	node TEXT NOT NULL REFERENCES nodes(id), work TEXT NOT NULL, candidate TEXT NOT NULL,
	PRIMARY KEY (node, work, candidate), FOREIGN KEY (work, candidate) REFERENCES candidates(work, id));
CREATE INDEX IF NOT EXISTS node_sources_by_candidate ON node_sources (work, candidate);
CREATE TABLE IF NOT EXISTS node_derivations (
	node TEXT NOT NULL REFERENCES nodes(id), source TEXT NOT NULL REFERENCES nodes(id), PRIMARY KEY (node, source));
CREATE TABLE IF NOT EXISTS relations (
	id TEXT PRIMARY KEY, type TEXT NOT NULL REFERENCES relation_types(id),
	from_node TEXT NOT NULL REFERENCES nodes(id), to_node TEXT NOT NULL REFERENCES nodes(id),
	state TEXT NOT NULL, body TEXT NOT NULL);
` + evidenceTable("evidence") + `
` + linksTable + `
CREATE TABLE IF NOT EXISTS data_sources (id TEXT PRIMARY KEY, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS rechecks (id TEXT PRIMARY KEY, kind TEXT NOT NULL, object TEXT NOT NULL, state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS indexes (
	id TEXT PRIMARY KEY, domain TEXT NOT NULL REFERENCES domains(id), parent TEXT REFERENCES indexes(id),
	state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS index_nodes (
	idx TEXT NOT NULL REFERENCES indexes(id), node TEXT NOT NULL REFERENCES nodes(id), PRIMARY KEY (idx, node));
CREATE TABLE IF NOT EXISTS index_concepts (
	idx TEXT NOT NULL REFERENCES indexes(id), concept TEXT NOT NULL REFERENCES concepts(id), PRIMARY KEY (idx, concept));
CREATE TABLE IF NOT EXISTS rules (id TEXT PRIMARY KEY, state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS run_generations (id TEXT PRIMARY KEY, generation INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS backlog (
	kind TEXT NOT NULL, ref TEXT NOT NULL, work TEXT NOT NULL, candidate TEXT NOT NULL, causes TEXT NOT NULL, state TEXT NOT NULL,
	run TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (kind, ref));
CREATE INDEX IF NOT EXISTS backlog_by_candidate ON backlog (work, candidate);
CREATE INDEX IF NOT EXISTS backlog_by_run ON backlog (run, state);
CREATE TABLE IF NOT EXISTS bypassing (
	id INTEGER PRIMARY KEY CHECK (id = 1), running TEXT NOT NULL, runs INTEGER NOT NULL, last INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS builds (evaluation TEXT PRIMARY KEY, state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS runs (id TEXT PRIMARY KEY, state TEXT NOT NULL, started INTEGER NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS unresolved (
	id TEXT PRIMARY KEY, idx TEXT NOT NULL REFERENCES indexes(id), state TEXT NOT NULL, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS change_requests (
	seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, key TEXT NOT NULL, run TEXT,
	status TEXT NOT NULL CHECK (status IN ('committed', 'no_op', 'rejected', 'failed')),
	version INTEGER NOT NULL, body TEXT NOT NULL);
DROP INDEX IF EXISTS change_requests_by_key;
CREATE UNIQUE INDEX IF NOT EXISTS change_requests_by_submitted_key ON change_requests (key) WHERE status <> 'failed' AND key <> '';
CREATE UNIQUE INDEX IF NOT EXISTS change_requests_by_version ON change_requests (version) WHERE status = 'committed';
CREATE TABLE IF NOT EXISTS changes (
	id INTEGER PRIMARY KEY AUTOINCREMENT, request TEXT NOT NULL REFERENCES change_requests(id),
	version INTEGER NOT NULL, kind TEXT NOT NULL, object TEXT NOT NULL, type TEXT NOT NULL, before TEXT, after TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS changes_by_object ON changes (kind, object);
CREATE INDEX IF NOT EXISTS changes_by_request ON changes (request);
CREATE INDEX IF NOT EXISTS changes_by_version ON changes (version);
` + guards

// guards are the triggers by which the database refuses on its own what
// must never happen. The nodes an index organizes and the concepts it covers
// are its current state, and may be replaced; nothing else is ever deleted.
var guards = func() string {
	var b strings.Builder
	for _, t := range []string{"works", "candidates", "domains", "concepts", "relation_types", "nodes",
		"node_sources", "node_derivations", "relations", "evidence", "evidence_links", "data_sources", "rechecks", "indexes", "unresolved", "rules", "run_generations", "runs", "builds", "backlog", "bypassing", "change_requests", "changes"} {
		fmt.Fprintf(&b, "CREATE TRIGGER IF NOT EXISTS %s_never_deleted BEFORE DELETE ON %s BEGIN SELECT RAISE(ABORT, '%s are never deleted'); END;\n", t, t, t)
	}
	for _, t := range []string{"works", "candidates", "node_sources", "node_derivations", "change_requests", "changes"} {
		fmt.Fprintf(&b, "CREATE TRIGGER IF NOT EXISTS %s_never_changed BEFORE UPDATE ON %s BEGIN SELECT RAISE(ABORT, '%s are never changed'); END;\n", t, t, t)
	}
	b.WriteString(`CREATE TRIGGER IF NOT EXISTS evidence_is_never_moved BEFORE UPDATE ON evidence
	WHEN NEW.work IS NOT OLD.work OR NEW.candidate IS NOT OLD.candidate OR NEW.source IS NOT OLD.source
	BEGIN SELECT RAISE(ABORT, 'evidence is never moved'); END;
CREATE TRIGGER IF NOT EXISTS rechecks_are_never_moved BEFORE UPDATE ON rechecks
	WHEN NEW.kind IS NOT OLD.kind OR NEW.object IS NOT OLD.object
	BEGIN SELECT RAISE(ABORT, 'a recheck is never moved'); END;
CREATE TRIGGER IF NOT EXISTS unresolved_is_never_moved BEFORE UPDATE ON unresolved
	WHEN NEW.idx IS NOT OLD.idx
	BEGIN SELECT RAISE(ABORT, 'an open item is never moved'); END;
CREATE TRIGGER IF NOT EXISTS links_are_never_moved BEFORE UPDATE ON evidence_links
	WHEN NEW.evidence IS NOT OLD.evidence OR NEW.node IS NOT OLD.node OR NEW.relation IS NOT OLD.relation
	BEGIN SELECT RAISE(ABORT, 'an evidence link is never moved'); END;
CREATE TRIGGER IF NOT EXISTS relation_ends_stay BEFORE UPDATE ON relations
	WHEN NEW.type IS NOT OLD.type OR NEW.from_node IS NOT OLD.from_node OR NEW.to_node IS NOT OLD.to_node
	BEGIN SELECT RAISE(ABORT, 'a relation''s type and ends are never changed'); END;
CREATE TRIGGER IF NOT EXISTS changes_are_committed BEFORE INSERT ON changes
	WHEN NOT EXISTS (SELECT 1 FROM change_requests WHERE id = NEW.request AND status = 'committed' AND version = NEW.version)
	BEGIN SELECT RAISE(ABORT, 'a change is of the version its request committed'); END;
`)
	return b.String()
}()

// Update implements runtime.Store.
func (s *Store) Update(ctx context.Context, f func(runtime.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := f(&txn{ctx: ctx, q: tx}); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// View implements runtime.Store.
func (s *Store) View(ctx context.Context, f func(runtime.Reader) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return f(&txn{ctx: ctx, q: tx})
}

// txn reads and writes in a transaction, or, for a snapshot, reads the
// database on its own.
type txn struct {
	ctx context.Context
	q   querier
}

// querier is a transaction or the database.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// get reads the object with id from table: what names its kind in errors.
func get[T any](t *txn, table, what, id string) (*T, error) {
	var body string
	err := t.q.QueryRowContext(t.ctx, "SELECT body FROM "+table+" WHERE id = ?", id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s %s", semantic.ErrNotFound, what, id)
	}
	if err != nil {
		return nil, err
	}
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return nil, fmt.Errorf("sqlite: %s %s: %w", what, id, err)
	}
	return &v, nil
}

func (t *txn) Work(id string) (*production.Work, error) {
	return get[production.Work](t, "works", "work", id)
}

func (t *txn) Domain(id string) (*semantic.Domain, error) {
	return get[semantic.Domain](t, "domains", "domain", id)
}

func (t *txn) Concept(id string) (*semantic.Concept, error) {
	return get[semantic.Concept](t, "concepts", "concept", id)
}

func (t *txn) RelationType(id string) (*semantic.RelationType, error) {
	return get[semantic.RelationType](t, "relation_types", "relation type", id)
}

func (t *txn) Node(id string) (*semantic.Node, error) {
	return get[semantic.Node](t, "nodes", "node", id)
}

func (t *txn) Relation(id string) (*semantic.Relation, error) {
	return get[semantic.Relation](t, "relations", "relation", id)
}

func (t *txn) Evidence(id string) (*semantic.Evidence, error) {
	return get[semantic.Evidence](t, "evidence", "evidence", id)
}

func (t *txn) Index(id string) (*semantic.Index, error) {
	return get[semantic.Index](t, "indexes", "index", id)
}

// referrers are, for each kind, the queries for the live objects that refer
// to one of it.
type referrer struct {
	kind  semantic.ObjectKind
	query string
}

// about is what refers to an object of kind as what an open item is about.
func about(kind semantic.ObjectKind) referrer {
	return referrer{semantic.KindUnresolved, `SELECT u.id FROM unresolved u, json_each(CAST(u.body AS TEXT), '$.Subjects') s
		WHERE u.state = 'open' AND json_extract(s.value, '$.Kind') = '` + string(kind) + `' AND json_extract(s.value, '$.ID') = ?`}
}

// aboutMerged is what refers to a node as what an open item is about: a node
// merged into it, or into one merged into it, which is in effect through it.
var aboutMerged = referrer{semantic.KindUnresolved, `WITH RECURSIVE merged(id) AS (
		SELECT id FROM nodes WHERE merged_into = ?1 UNION SELECT n.id FROM nodes n JOIN merged m ON n.merged_into = m.id)
	SELECT u.id FROM unresolved u, json_each(CAST(u.body AS TEXT), '$.Subjects') s
		WHERE u.state = 'open' AND json_extract(s.value, '$.Kind') = 'node' AND json_extract(s.value, '$.ID') IN (SELECT id FROM merged)`}

var referrers = map[semantic.ObjectKind][]referrer{
	semantic.KindDomain: {
		{semantic.KindConcept, "SELECT id FROM concepts WHERE domain = ? AND state = 'active'"},
		{semantic.KindNode, "SELECT id FROM nodes WHERE domain = ? AND state IN ('unclassified', 'classified')"},
		{semantic.KindIndex, "SELECT id FROM indexes WHERE domain = ? AND state = 'active'"},
	},
	semantic.KindConcept: {
		{semantic.KindNode, "SELECT id FROM nodes WHERE concept = ? AND state = 'classified'"},
		{semantic.KindIndex, "SELECT i.id FROM indexes i JOIN index_concepts c ON c.idx = i.id WHERE c.concept = ? AND i.state = 'active'"},
		about(semantic.KindConcept),
		{semantic.KindConcept, "SELECT id FROM concepts WHERE json_extract(CAST(body AS TEXT), '$.Deprecated.ReplacedBy') = ? AND state = 'active'"},
	},
	semantic.KindRelationType: {
		{semantic.KindRelation, "SELECT id FROM relations WHERE type = ? AND state = 'active'"},
		{semantic.KindConcept, "SELECT c.id FROM concepts c, json_each(CAST(c.body AS TEXT), '$.Relations') r WHERE r.value = ? AND c.state = 'active'"},
		{semantic.KindRelationType, "SELECT id FROM relation_types WHERE json_extract(CAST(body AS TEXT), '$.Deprecated.ReplacedBy') = ? AND state = 'active'"},
	},
	semantic.KindNode: {
		{semantic.KindRelation, "SELECT id FROM relations WHERE ? IN (from_node, to_node) AND state = 'active'"},
		{semantic.KindIndex, "SELECT i.id FROM indexes i JOIN index_nodes n ON n.idx = i.id WHERE n.node = ? AND i.state = 'active'"},
		{semantic.KindNode, "SELECT d.id FROM nodes d JOIN node_derivations s ON s.node = d.id WHERE s.source = ? AND d.state IN ('unclassified', 'classified')"},
		{semantic.KindEvidenceLink, "SELECT id FROM evidence_links WHERE node = ? AND state = 'active'"},
		about(semantic.KindNode),
		aboutMerged,
	},
	semantic.KindRelation: {
		{semantic.KindEvidenceLink, "SELECT id FROM evidence_links WHERE relation = ? AND state = 'active'"},
		about(semantic.KindRelation),
	},
	semantic.KindEvidence: {
		{semantic.KindEvidenceLink, "SELECT id FROM evidence_links WHERE evidence = ? AND state = 'active'"},
		about(semantic.KindEvidence),
	},
	semantic.KindIndex: {
		{semantic.KindIndex, "SELECT id FROM indexes WHERE parent = ? AND state = 'active'"},
		{semantic.KindUnresolved, "SELECT id FROM unresolved WHERE idx = ? AND state = 'open'"},
		about(semantic.KindIndex),
	},
}

func (t *txn) Referrers(kind semantic.ObjectKind, id string) ([]runtime.Ref, error) {
	var refs []runtime.Ref
	for _, r := range referrers[kind] {
		ids, err := t.ids(r.query, id)
		if err != nil {
			return nil, err
		}
		for _, x := range ids {
			refs = append(refs, runtime.Ref{Kind: r.kind, ID: x})
		}
	}
	return refs, nil
}

func (t *txn) ids(query string, args ...any) ([]string, error) {
	rows, err := t.q.QueryContext(t.ctx, query+" ORDER BY 1", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (t *txn) Built(kind semantic.ObjectKind, id string) ([]runtime.Ref, error) {
	refs, err := t.Referrers(kind, id)
	if err != nil {
		return nil, err
	}
	var merged []string
	switch kind {
	case semantic.KindDomain:
		merged, err = t.ids("SELECT id FROM nodes WHERE domain = ? AND state = 'merged'", id)
	case semantic.KindConcept:
		merged, err = t.ids("SELECT id FROM nodes WHERE concept = ? AND state = 'merged'", id)
	}
	for _, m := range merged {
		refs = append(refs, runtime.Ref{Kind: semantic.KindNode, ID: m})
	}
	return refs, err
}

// createTables creates the tables there are not yet. A database of evidence
// from before rechecks were kept has none of what its evidence to be verified
// again affects, which are rechecked as the table for them is created: all
// or nothing, so that a database opened again after a failure does it again,
// and once, however many open it at once.
func createTables(ctx context.Context, db *sql.DB) error {
	return immediately(ctx, db, func(t *txn) error {
		var unkept int
		if err := t.q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'evidence'
			AND NOT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'rechecks')`).Scan(&unkept); err != nil {
			return err
		}
		if _, err := t.q.ExecContext(ctx, schema); err != nil {
			return err
		}
		if unkept > 0 {
			if err := recheckPending(t); err != nil {
				return fmt.Errorf("recheck what evidence to be verified again affects: %w", err)
			}
		}
		return nil
	})
}

// immediately does what do does in a transaction that holds the database for
// writing from its start: what it reads, no one writes before it commits.
// Others opening one wait for it, as long as the busy timeout says.
func immediately(ctx context.Context, db *sql.DB, do func(*txn) error) error {
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	err = do(&txn{ctx: ctx, q: c})
	if err == nil {
		_, err = c.ExecContext(ctx, "COMMIT")
	}
	if err != nil {
		// The context may be done: the transaction is rolled back anyway.
		c.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	}
	return err
}

// recheckPending rechecks what the live evidence to be verified again
// affects, as Knowledge Runtime does: no one asks for it.
func recheckPending(t *txn) error {
	ids, err := t.ids(`SELECT id FROM evidence WHERE state = 'active' AND json_extract(CAST(body AS TEXT), '$.Validity') = 'pending'`)
	if err != nil {
		return err
	}
	refs := make([]runtime.Ref, len(ids))
	for i, id := range ids {
		refs[i] = runtime.Ref{Kind: semantic.KindEvidence, ID: id}
	}
	return runtime.RecheckPending(t, refs, semantic.Stamp{At: time.Now().UTC()})
}

func (t *txn) Syntheses(node string) ([]string, error) {
	return t.ids("SELECT d.id FROM nodes d JOIN node_derivations s ON s.node = d.id WHERE s.source = ? AND d.state IN ('unclassified', 'classified', 'merged')", node)
}

func (t *txn) MergedInto(node string) ([]*semantic.Node, error) {
	ids, err := t.ids("SELECT id FROM nodes WHERE merged_into = ?", node)
	if err != nil {
		return nil, err
	}
	var nodes []*semantic.Node
	for _, id := range ids {
		n, err := t.Node(id)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, nil
}

func (t *txn) Recheck(id string) (*semantic.Recheck, error) {
	return get[semantic.Recheck](t, "rechecks", "recheck", id)
}

func (t *txn) OpenRechecks() ([]*semantic.Recheck, error) {
	return each(t, t.Recheck, "SELECT id FROM rechecks WHERE state = 'open'")
}

func (t *txn) Unresolved(id string) (*semantic.Unresolved, error) {
	return get[semantic.Unresolved](t, "unresolved", "open item", id)
}

func (t *txn) Rule(id string) (*semantic.Rule, error) {
	return get[semantic.Rule](t, "rules", "rule", id)
}

func (t *txn) Rules() ([]*semantic.Rule, error) {
	return each(t, t.Rule, "SELECT id FROM rules WHERE state = 'active'")
}

func (t *txn) UnresolvedOf(index string) ([]*semantic.Unresolved, error) {
	return each(t, t.Unresolved, "SELECT id FROM unresolved WHERE idx = ?", index)
}

func (t *txn) OpenUnresolved() ([]*semantic.Unresolved, error) {
	return each(t, t.Unresolved, "SELECT u.id FROM unresolved u JOIN indexes i ON i.id = u.idx WHERE u.state = 'open' AND i.state = 'active'")
}

func (t *txn) FindIndexes(scope, concept string) ([]*semantic.Index, error) {
	return each(t, t.Index, `SELECT id FROM indexes WHERE state = 'active'
		AND (?1 = '' OR instr(lower(json_extract(CAST(body AS TEXT), '$.Scope')), lower(?1)) > 0)
		AND (?2 = '' OR id IN (SELECT idx FROM index_concepts WHERE concept = ?2))`, scope, concept)
}

func (t *txn) DataSource(id string) (*semantic.DataSource, error) {
	return get[semantic.DataSource](t, "data_sources", "data source", id)
}

func (t *txn) EvidenceLink(id string) (*semantic.EvidenceLink, error) {
	return get[semantic.EvidenceLink](t, "evidence_links", "evidence link", id)
}

// linkColumn is the column of evidence_links naming what of kind a link is
// to.
func linkColumn(kind semantic.ObjectKind) (string, error) {
	column := map[semantic.ObjectKind]string{semantic.KindNode: "node", semantic.KindRelation: "relation"}[kind]
	if column == "" {
		return "", fmt.Errorf("%w: evidence is linked to nodes and relations, not to a %s", semantic.ErrInvalid, kind)
	}
	return column, nil
}

func (t *txn) LinksOf(kind semantic.ObjectKind, id string) ([]*semantic.EvidenceLink, error) {
	column, err := linkColumn(kind)
	if err != nil {
		return nil, err
	}
	return each(t, t.EvidenceLink, "SELECT id FROM evidence_links WHERE "+column+" = ?", id)
}

func (t *txn) LinksFrom(evidence string) ([]*semantic.EvidenceLink, error) {
	return each(t, t.EvidenceLink, "SELECT id FROM evidence_links WHERE evidence = ?", evidence)
}

func (t *txn) EvidenceFrom(source string) ([]*semantic.Evidence, error) {
	return each(t, t.Evidence, "SELECT id FROM evidence WHERE source = ? AND state = 'active'", source)
}

// each reads, with get, the objects whose IDs query selects, in order.
func each[T any](t *txn, get func(string) (*T, error), query string, args ...any) ([]*T, error) {
	ids, err := t.ids(query, args...)
	if err != nil {
		return nil, err
	}
	var all []*T
	for _, id := range ids {
		obj, err := get(id)
		if err != nil {
			return nil, err
		}
		all = append(all, obj)
	}
	return all, nil
}

func (t *txn) exec(query string, args ...any) error {
	_, err := t.q.ExecContext(t.ctx, query, args...)
	return err
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Insert implements runtime.Tx.
func (t *txn) Insert(obj any) error {
	body, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	exists := func(table, what, id string) error {
		var n int
		if err := t.q.QueryRowContext(t.ctx, "SELECT count(*) FROM "+table+" WHERE id = ?", id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w: %s %s", semantic.ErrExists, what, id)
		}
		return nil
	}
	switch o := obj.(type) {
	case *production.Work:
		if err := exists("works", "work", o.ID); err != nil {
			return err
		}
		if err := t.exec("INSERT INTO works (id, worker, task, body) VALUES (?, ?, ?, ?)", o.ID, o.Worker, o.Task, body); err != nil {
			return err
		}
		for _, c := range o.Candidates {
			if err := t.exec("INSERT INTO candidates (work, id) VALUES (?, ?)", o.ID, c.ID); err != nil {
				return err
			}
		}
		return nil
	case *semantic.Domain:
		if err := exists("domains", "domain", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO domains (id, state, body) VALUES (?, ?, ?)", o.ID, o.State, body)
	case *semantic.Concept:
		if err := exists("concepts", "concept", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO concepts (id, domain, state, body) VALUES (?, ?, ?, ?)", o.ID, o.Domain, o.State, body)
	case *semantic.RelationType:
		if err := exists("relation_types", "relation type", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO relation_types (id, state, body) VALUES (?, ?, ?)", o.ID, o.State, body)
	case *semantic.Node:
		if err := exists("nodes", "node", o.ID); err != nil {
			return err
		}
		if err := t.exec("INSERT INTO nodes (id, domain, concept, merged_into, state, body) VALUES (?, ?, ?, ?, ?, ?)",
			o.ID, o.Domain, null(o.Concept), null(o.MergedInto), o.State, body); err != nil {
			return err
		}
		for _, s := range o.Sources {
			if err := t.exec("INSERT INTO node_sources (node, work, candidate) VALUES (?, ?, ?)", o.ID, s.Work, s.Candidate); err != nil {
				return err
			}
		}
		for _, d := range o.DerivedFrom {
			if err := t.exec("INSERT INTO node_derivations (node, source) VALUES (?, ?)", o.ID, d); err != nil {
				return err
			}
		}
		return nil
	case *semantic.Relation:
		if err := exists("relations", "relation", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO relations (id, type, from_node, to_node, state, body) VALUES (?, ?, ?, ?, ?, ?)",
			o.ID, o.Type, o.From, o.To, o.State, body)
	case *semantic.Evidence:
		if err := exists("evidence", "evidence", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO evidence (id, work, candidate, source, state, body) VALUES (?, ?, ?, ?, ?, ?)",
			o.ID, o.Source.Work, o.Source.Candidate, o.Field.Source, o.State, body)
	case *semantic.Recheck:
		if err := exists("rechecks", "recheck", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO rechecks (id, kind, object, state, body) VALUES (?, ?, ?, ?, ?)", o.ID, o.Kind, o.Object, o.State, body)
	case *semantic.DataSource:
		if err := exists("data_sources", "data source", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO data_sources (id, body) VALUES (?, ?)", o.ID, body)
	case *semantic.EvidenceLink:
		if err := exists("evidence_links", "evidence link", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO evidence_links (id, evidence, node, relation, state, body) VALUES (?, ?, ?, ?, ?, ?)",
			o.ID, o.Evidence, null(o.Node), null(o.Relation), o.State, body)
	case *semantic.Index:
		if err := exists("indexes", "index", o.ID); err != nil {
			return err
		}
		if err := t.exec("INSERT INTO indexes (id, domain, parent, state, body) VALUES (?, ?, ?, ?, ?)",
			o.ID, o.Domain, null(o.Parent), o.State, body); err != nil {
			return err
		}
		return t.indexRows(o)
	case *semantic.Unresolved:
		if err := exists("unresolved", "open item", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO unresolved (id, idx, state, body) VALUES (?, ?, ?, ?)", o.ID, o.Index, o.State, body)
	case *semantic.Rule:
		if err := exists("rules", "rule", o.ID); err != nil {
			return err
		}
		return t.exec("INSERT INTO rules (id, state, body) VALUES (?, ?, ?)", o.ID, o.State, body)
	}
	return fmt.Errorf("sqlite: cannot insert a %T", obj)
}

// Save implements runtime.Tx. It writes an object as it now is: its state
// and body, and the columns of what it refers to, so that the database
// refuses on its own to move evidence, a link or a relation.
func (t *txn) Save(obj any) error {
	body, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	switch o := obj.(type) {
	case *semantic.Domain:
		return t.update("UPDATE domains SET state = ?, body = ? WHERE id = ?", "domain", o.ID, o.State, body, o.ID)
	case *semantic.Concept:
		return t.update("UPDATE concepts SET state = ?, body = ? WHERE id = ?", "concept", o.ID, o.State, body, o.ID)
	case *semantic.RelationType:
		return t.update("UPDATE relation_types SET state = ?, body = ? WHERE id = ?", "relation type", o.ID, o.State, body, o.ID)
	case *semantic.Node:
		return t.update("UPDATE nodes SET concept = ?, merged_into = ?, state = ?, body = ? WHERE id = ?", "node", o.ID,
			null(o.Concept), null(o.MergedInto), o.State, body, o.ID)
	case *semantic.Relation:
		return t.update("UPDATE relations SET type = ?, from_node = ?, to_node = ?, state = ?, body = ? WHERE id = ?", "relation", o.ID,
			o.Type, o.From, o.To, o.State, body, o.ID)
	case *semantic.Evidence:
		return t.update("UPDATE evidence SET work = ?, candidate = ?, source = ?, state = ?, body = ? WHERE id = ?", "evidence", o.ID,
			o.Source.Work, o.Source.Candidate, o.Field.Source, o.State, body, o.ID)
	case *semantic.EvidenceLink:
		return t.update("UPDATE evidence_links SET evidence = ?, node = ?, relation = ?, state = ?, body = ? WHERE id = ?", "evidence link", o.ID,
			o.Evidence, null(o.Node), null(o.Relation), o.State, body, o.ID)
	case *semantic.DataSource:
		return t.update("UPDATE data_sources SET body = ? WHERE id = ?", "data source", o.ID, body, o.ID)
	case *semantic.Recheck:
		return t.update("UPDATE rechecks SET kind = ?, object = ?, state = ?, body = ? WHERE id = ?", "recheck", o.ID,
			o.Kind, o.Object, o.State, body, o.ID)
	case *semantic.Index:
		if err := t.update("UPDATE indexes SET parent = ?, state = ?, body = ? WHERE id = ?", "index", o.ID, null(o.Parent), o.State, body, o.ID); err != nil {
			return err
		}
		return t.indexRows(o)
	case *semantic.Unresolved:
		return t.update("UPDATE unresolved SET idx = ?, state = ?, body = ? WHERE id = ?", "open item", o.ID, o.Index, o.State, body, o.ID)
	case *semantic.Rule:
		return t.update("UPDATE rules SET state = ?, body = ? WHERE id = ?", "rule", o.ID, o.State, body, o.ID)
	}
	return fmt.Errorf("sqlite: cannot save a %T", obj)
}

func (t *txn) update(query, what, id string, args ...any) error {
	res, err := t.q.ExecContext(t.ctx, query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, fmt.Errorf("%w: %s %s", semantic.ErrNotFound, what, id))
	}
	return nil
}

// indexRows makes the nodes the index organizes and the concepts it covers
// its rows.
func (t *txn) indexRows(x *semantic.Index) error {
	for _, rows := range []struct {
		table, column string
		ids           []string
	}{{"index_nodes", "node", x.Nodes}, {"index_concepts", "concept", x.Concepts}} {
		if err := t.exec("DELETE FROM "+rows.table+" WHERE idx = ?", x.ID); err != nil {
			return err
		}
		for _, id := range rows.ids {
			if err := t.exec("INSERT INTO "+rows.table+" (idx, "+rows.column+") VALUES (?, ?)", x.ID, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// requests returns the change requests where selects, in the order they were
// recorded.
func (t *txn) requests(where string, args ...any) ([]*runtime.Request, error) {
	rows, err := t.q.QueryContext(t.ctx, "SELECT body FROM change_requests"+where+" ORDER BY seq", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []*runtime.Request
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var r runtime.Request
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			return nil, fmt.Errorf("sqlite: change request: %w", err)
		}
		all = append(all, &r)
	}
	return all, rows.Err()
}

// Version implements runtime.Reader.
func (t *txn) Version() (runtime.Version, error) {
	var v sql.NullInt64
	if err := t.q.QueryRowContext(t.ctx, "SELECT max(version) FROM change_requests WHERE status = 'committed'").Scan(&v); err != nil {
		return 0, err
	}
	if !v.Valid {
		return runtime.InitialVersion, nil
	}
	return runtime.Version(v.Int64), nil
}

// Run implements runtime.Reader.
func (t *txn) Run(id string) (*runner.RunRecord, error) {
	return get[runner.RunRecord](t, "runs", "run", id)
}

// Runs implements runtime.Reader.
func (t *txn) Runs(state runner.State) ([]*runner.RunRecord, error) {
	rows, err := t.q.QueryContext(t.ctx, "SELECT id, body FROM runs WHERE ?1 = '' OR state = ?1 ORDER BY started, id", state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*runner.RunRecord
	for rows.Next() {
		var id, body string
		if err := rows.Scan(&id, &body); err != nil {
			return nil, err
		}
		rec := new(runner.RunRecord)
		if err := json.Unmarshal([]byte(body), rec); err != nil {
			return nil, fmt.Errorf("sqlite: run %s: %w", id, err)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// Build implements runtime.Reader.
func (t *txn) Build(evaluation string) (*runner.Build, error) {
	var body string
	err := t.q.QueryRowContext(t.ctx, "SELECT body FROM builds WHERE evaluation = ?", evaluation).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: first build of %s", semantic.ErrNotFound, evaluation)
	}
	if err != nil {
		return nil, err
	}
	b := new(runner.Build)
	if err := json.Unmarshal([]byte(body), b); err != nil {
		return nil, fmt.Errorf("sqlite: first build of %s: %w", evaluation, err)
	}
	return b, nil
}

// BuildFor implements runtime.Reader.
func (t *txn) BuildFor(task string) (string, error) {
	var evaluation string
	// A task dropped is still of the first round that dispatched it.
	err := t.q.QueryRowContext(t.ctx, `SELECT evaluation FROM builds, json_each(CAST(builds.body AS TEXT), '$.Tasks')
		WHERE json_each.value = ?1
		UNION SELECT evaluation FROM builds, json_each(CAST(builds.body AS TEXT), '$.Dropped')
		WHERE json_each.value = ?1`, task).Scan(&evaluation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: first build waiting for task %s", semantic.ErrNotFound, task)
	}
	return evaluation, err
}

// KeepBuild implements runtime.Tx.
func (t *txn) KeepBuild(b runner.Build) error {
	body, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return t.exec(`INSERT INTO builds (evaluation, state, body) VALUES (?, ?, ?)
		ON CONFLICT (evaluation) DO UPDATE SET state = excluded.state, body = excluded.body`, b.Evaluation, b.State, body)
}

// WorksFor implements runtime.Reader.
func (t *txn) WorksFor(task string) ([]*production.Work, error) {
	return each(t, t.Work, "SELECT id FROM works WHERE task = ?", task)
}

// WaitingCandidates implements runtime.Reader.
func (t *txn) WaitingCandidates(limit int) ([]semantic.Source, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := t.q.QueryContext(t.ctx, `SELECT c.work, c.id FROM candidates c JOIN works w ON w.id = c.work
		WHERE (NOT EXISTS (SELECT 1 FROM node_sources s WHERE s.work = c.work AND s.candidate = c.id)
			AND NOT EXISTS (SELECT 1 FROM backlog b WHERE b.kind = 'candidate' AND b.work = c.work AND b.candidate = c.id AND b.state != 'waiting')
			OR EXISTS (SELECT 1 FROM backlog b WHERE b.kind = 'candidate' AND b.work = c.work AND b.candidate = c.id AND b.state = 'waiting'))
		AND NOT EXISTS (SELECT 1 FROM builds f, json_each(CAST(f.body AS TEXT), '$.Tasks') t WHERE t.value = w.task AND f.state NOT IN ('ready', 'ended'))
		ORDER BY c.rowid LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []semantic.Source
	for rows.Next() {
		var s semantic.Source
		if err := rows.Scan(&s.Work, &s.Candidate); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// WaitingRechecks implements runtime.Reader.
func (t *txn) WaitingRechecks(limit int) ([]runtime.BacklogEntry, error) {
	if limit <= 0 {
		limit = -1
	}
	// A recheck waits if it is open and no run took it up since it last
	// changed, or if a run took it and put it back, whatever came of it.
	rows, err := t.q.QueryContext(t.ctx, `WITH put AS (
		SELECT r.rowid AS n, r.id, r.state, EXISTS (SELECT 1 FROM backlog b WHERE b.kind = 'recheck' AND b.ref = r.id AND b.state = 'waiting') AS back
		FROM rechecks r), waiting AS (
		SELECT n, id, state, back, COALESCE((SELECT MAX(c.version) FROM changes c WHERE c.kind = 'recheck' AND c.object = p.id), 0) AS at
		FROM put p WHERE p.state = 'open' OR p.back)
		SELECT id, at FROM waiting w WHERE w.back OR NOT EXISTS (SELECT 1 FROM backlog b WHERE b.kind = 'recheck' AND b.ref = w.id
			AND (b.state = 'processing' OR b.state = 'processed' AND b.at >= w.at))
		ORDER BY w.n LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.BacklogEntry
	for rows.Next() {
		e := runtime.BacklogEntry{Kind: runtime.BacklogRecheck}
		if err := rows.Scan(&e.Ref, &e.At); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Claimed implements runtime.Reader.
func (t *txn) Claimed(run string) ([]runtime.BacklogEntry, error) {
	return t.backlog("WHERE run = ? AND state = 'processing' ORDER BY rowid", run)
}

// BacklogEntry implements runtime.Reader.
func (t *txn) BacklogEntry(kind, ref string) (runtime.BacklogEntry, bool, error) {
	found, err := t.backlog("WHERE kind = ? AND ref = ?", kind, ref)
	if err != nil || len(found) == 0 {
		return runtime.BacklogEntry{}, false, err
	}
	return found[0], true, nil
}

// WaitingLeft implements runtime.Reader.
func (t *txn) WaitingLeft(limit int) ([]runtime.BacklogEntry, error) {
	if limit <= 0 {
		limit = -1
	}
	return t.backlog("WHERE kind IN ('left', 'whole') AND state = 'waiting' ORDER BY rowid LIMIT ?", limit)
}

// backlog returns the entries of the backlog where says.
func (t *txn) backlog(where string, args ...any) ([]runtime.BacklogEntry, error) {
	rows, err := t.q.QueryContext(t.ctx, "SELECT kind, ref, work, candidate, causes, state, run, at FROM backlog "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.BacklogEntry
	for rows.Next() {
		var e runtime.BacklogEntry
		var causes string
		if err := rows.Scan(&e.Kind, &e.Ref, &e.Candidate.Work, &e.Candidate.Candidate, &causes, &e.State, &e.Run, &e.At); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(causes), &e.Causes); err != nil {
			return nil, fmt.Errorf("sqlite: backlog %s %s: %w", e.Kind, e.Ref, err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Bypassing implements runtime.Reader.
func (t *txn) Bypassing() (runtime.Bypassing, error) {
	var b runtime.Bypassing
	var last int64
	err := t.q.QueryRowContext(t.ctx, "SELECT running, runs, last FROM bypassing WHERE id = 1").Scan(&b.Running, &b.Runs, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	if last != 0 {
		b.Last = time.Unix(0, last).UTC()
	}
	return b, err
}

// KeepBacklog implements runtime.Tx.
func (t *txn) KeepBacklog(e runtime.BacklogEntry) error {
	causes, err := json.Marshal(e.Causes)
	if err != nil {
		return err
	}
	// Left again, a task is to be done for the causes it is left with now.
	return t.exec(`INSERT INTO backlog (kind, ref, work, candidate, causes, state, run, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, ref) DO UPDATE SET causes = excluded.causes, state = excluded.state, run = excluded.run, at = excluded.at`,
		e.Kind, e.Ref, e.Candidate.Work, e.Candidate.Candidate, causes, e.State, e.Run, e.At)
}

// SetBypassing implements runtime.Tx.
func (t *txn) SetBypassing(b runtime.Bypassing) error {
	var last int64
	if !b.Last.IsZero() {
		last = b.Last.UnixNano()
	}
	return t.exec(`INSERT INTO bypassing (id, running, runs, last) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET running = excluded.running, runs = excluded.runs, last = excluded.last`, b.Running, b.Runs, last)
}

// NextGeneration implements runtime.Tx.
func (t *txn) NextGeneration(run string) (int64, error) {
	var generation int64
	err := t.q.QueryRowContext(t.ctx, `INSERT INTO run_generations (id, generation) VALUES (?, 1)
		ON CONFLICT (id) DO UPDATE SET generation = generation + 1 RETURNING generation`, run).Scan(&generation)
	return generation, err
}

// KeepRun implements runtime.Tx.
func (t *txn) KeepRun(rec runner.RunRecord) error {
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return t.exec(`INSERT INTO runs (id, state, started, body) VALUES (?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET state = excluded.state, started = excluded.started, body = excluded.body`,
		rec.ID, rec.State, rec.Started.UnixNano(), body)
}

// RequestByKey implements runtime.Reader.
func (t *txn) RequestByKey(key string) (*runtime.Request, error) {
	found, err := t.requests(" WHERE key = ?", key)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w: change request under key %s", semantic.ErrNotFound, key)
	}
	return found[len(found)-1], nil
}

// Requests implements runtime.Reader.
func (t *txn) Requests(f runtime.RequestFilter) ([]*runtime.Request, error) {
	var where []string
	var args []any
	if f.ID != "" {
		where, args = append(where, "id = ?"), append(args, f.ID)
	}
	if f.Run != "" {
		where, args = append(where, "run = ?"), append(args, f.Run)
	}
	if f.Status != "" {
		where, args = append(where, "status = ?"), append(args, f.Status)
	}
	return t.requests(clause(where), args...)
}

// Changes implements runtime.Reader.
func (t *txn) Changes(f runtime.ChangeFilter) ([]runtime.Change, error) {
	where, args := []string{"c.version > ?"}, []any{f.Since}
	if f.Request != "" {
		where, args = append(where, "c.request = ?"), append(args, f.Request)
	}
	if f.Run != "" {
		where, args = append(where, "r.run = ?"), append(args, f.Run)
	}
	if f.Kind != "" {
		where, args = append(where, "c.kind = ?"), append(args, f.Kind)
	}
	if f.Object != "" {
		where, args = append(where, "c.object = ?"), append(args, f.Object)
	}
	rows, err := t.q.QueryContext(t.ctx, `SELECT c.id, c.request, c.version, c.kind, c.object, c.type, c.before, c.after
		FROM changes c JOIN change_requests r ON r.id = c.request`+clause(where)+" ORDER BY c.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []runtime.Change
	for rows.Next() {
		var c runtime.Change
		var before sql.NullString
		var after string
		if err := rows.Scan(&c.ID, &c.Request, &c.Version, &c.Kind, &c.Object, &c.Type, &before, &after); err != nil {
			return nil, err
		}
		if before.Valid {
			c.Before = json.RawMessage(before.String)
		}
		c.After = json.RawMessage(after)
		all = append(all, c)
	}
	return all, rows.Err()
}

func clause(where []string) string {
	if len(where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(where, " AND ")
}

// Record implements runtime.Tx.
func (t *txn) Record(req *runtime.Request, changes []runtime.Change) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := t.exec("INSERT INTO change_requests (id, key, run, status, version, body) VALUES (?, ?, ?, ?, ?, ?)",
		req.ID, req.Key, null(req.Run), req.Status, req.Version, body); err != nil {
		return err
	}
	for i := range changes {
		c := &changes[i]
		var before any
		if c.Before != nil {
			before = string(c.Before)
		}
		res, err := t.q.ExecContext(t.ctx, "INSERT INTO changes (request, version, kind, object, type, before, after) VALUES (?, ?, ?, ?, ?, ?, ?)",
			c.Request, c.Version, c.Kind, c.Object, c.Type, before, string(c.After))
		if err != nil {
			return err
		}
		if c.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	}
	return nil
}
