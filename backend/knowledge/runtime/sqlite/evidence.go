package sqlite

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"knowledge/semantic"
)

// Evidence is an objective fact of where something is in a source; its links
// say what it supports or contradicts (#5). Until #5, evidence was attached
// to one node or relation, as supporting it: the database is moved to links
// once, and snapshots of the versions before the move read such evidence as
// the link it became.

// evidenceTable is the table of evidence, under name.
func evidenceTable(name string) string {
	return `CREATE TABLE IF NOT EXISTS ` + name + ` (
	id TEXT PRIMARY KEY, work TEXT NOT NULL, candidate TEXT NOT NULL, source TEXT NOT NULL,
	state TEXT NOT NULL, body TEXT NOT NULL,
	FOREIGN KEY (work, candidate) REFERENCES candidates(work, id));
CREATE INDEX IF NOT EXISTS ` + name + `_by_source ON ` + name + ` (source);`
}

// linksTable is the table of evidence links.
const linksTable = `CREATE TABLE IF NOT EXISTS evidence_links (
	id TEXT PRIMARY KEY, evidence TEXT NOT NULL REFERENCES evidence(id),
	node TEXT REFERENCES nodes(id), relation TEXT REFERENCES relations(id),
	state TEXT NOT NULL, body TEXT NOT NULL,
	CHECK ((node IS NULL) <> (relation IS NULL)));`

// attached is evidence as it was before #5: attached to a node or a relation.
type attached struct {
	ID       string
	Node     string
	Relation string
	Created  semantic.Stamp
	ending
}

// ending is whether an object ended: its state, and its invalidation.
type ending struct {
	State       semantic.State
	Invalidated *semantic.Invalidation
}

// target is the kind and the ID of what the evidence was attached to.
func (a attached) target() (semantic.ObjectKind, string) {
	if a.Node != "" {
		return semantic.KindNode, a.Node
	}
	return semantic.KindRelation, a.Relation
}

// link is the link evidence attached before #5 became, as JSON: it supports
// what the evidence was attached to, since the evidence was, and it ended
// when the evidence did, or else when what it was attached to did, as told
// by to. It is nil for evidence attached to nothing, as all evidence is
// since.
func (a attached) link(to ending) (json.RawMessage, error) {
	if a.Node == "" && a.Relation == "" {
		return nil, nil
	}
	l := map[string]any{"ID": "L-" + a.ID, "Evidence": a.ID, "Node": a.Node, "Relation": a.Relation,
		"Stance": semantic.Supports, "State": semantic.Active, "Created": a.Created}
	ended := a.ending
	if ended.State != semantic.Invalidated {
		ended = to
	}
	if ended.State == semantic.Invalidated && ended.Invalidated != nil {
		l["State"], l["Invalidated"] = semantic.Invalidated, ended.Invalidated
	}
	return json.Marshal(l)
}

// ended reads whether an object ended from its JSON.
func ended(body string) (ending, error) {
	var e ending
	err := json.Unmarshal([]byte(body), &e)
	return e, err
}

// attachedEvidence is evidence attached before #5, as it is since: of a
// database, which was all evidence then, valid and readable.
func attachedEvidence(e *semantic.Evidence) *semantic.Evidence {
	if e.Validity == "" {
		e.Type, e.Validity, e.Access = semantic.Database, semantic.Valid, semantic.Available
	}
	return e
}

// migrateEvidence moves a database of evidence attached to nodes and relations
// to evidence and its links: each piece of evidence becomes the same evidence,
// valid, and the link it was. It runs before the tables are created, once:
// with evidence of the new shape, it does nothing. What it writes is not in
// the change log, which adopting records afterwards, as a baseline.
func migrateEvidence(db *sql.DB) error {
	var old int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('evidence') WHERE name = 'node'`).Scan(&old); err != nil || old == 0 {
		return err
	}
	// The table is rebuilt, which foreign keys allow only when off; the
	// store has one connection, which the pragma is of.
	if _, err := db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer db.Exec(`PRAGMA foreign_keys = ON`)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(evidenceTable("evidence_moved") + linksTable); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT body FROM evidence ORDER BY id`)
	if err != nil {
		return err
	}
	var bodies []string
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			rows.Close()
			return err
		}
		bodies = append(bodies, body)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, body := range bodies {
		var a attached
		var e semantic.Evidence
		if err := json.Unmarshal([]byte(body), &a); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(body), &e); err != nil {
			return err
		}
		moved, err := json.Marshal(attachedEvidence(&e))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO evidence_moved (id, work, candidate, source, state, body) VALUES (?, ?, ?, ?, ?, ?)`,
			e.ID, e.Source.Work, e.Source.Candidate, e.Field.Source, e.State, moved); err != nil {
			return err
		}
		if a.Node == "" && a.Relation == "" {
			continue
		}
		kind, id := a.target()
		table := map[semantic.ObjectKind]string{semantic.KindNode: "nodes", semantic.KindRelation: "relations"}[kind]
		var to string
		if err := tx.QueryRow(`SELECT body FROM `+table+` WHERE id = ?`, id).Scan(&to); err != nil {
			return fmt.Errorf("evidence %s attached to %s %s: %w", a.ID, kind, id, err)
		}
		end, err := ended(to)
		if err != nil {
			return err
		}
		link, err := a.link(end)
		if err != nil {
			return err
		}
		var state struct{ State semantic.State }
		if err := json.Unmarshal(link, &state); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO evidence_links (id, evidence, node, relation, state, body) VALUES (?, ?, ?, ?, ?, ?)`,
			"L-"+a.ID, a.ID, null(a.Node), null(a.Relation), state.State, link); err != nil {
			return fmt.Errorf("evidence %s: %w", a.ID, err)
		}
	}
	for _, q := range []string{`DROP TABLE evidence`, `ALTER TABLE evidence_moved RENAME TO evidence`,
		`DROP INDEX evidence_moved_by_source`} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}
