// Package sqlite keeps Human Behavior Trace's events in a SQLite database.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite"

	"oversight/trace"
)

// Store is a trace.Store in a SQLite database.
type Store struct{ db *sql.DB }

var _ trace.Store = (*Store)(nil)

const schema = `
CREATE TABLE IF NOT EXISTS events (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	id TEXT NOT NULL UNIQUE,
	actor TEXT NOT NULL, run TEXT NOT NULL, plane TEXT NOT NULL, kind TEXT NOT NULL,
	target TEXT NOT NULL, result TEXT NOT NULL,
	at INTEGER NOT NULL,
	body TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS events_at ON events (at, seq);
CREATE INDEX IF NOT EXISTS events_result ON events (result);`

// Open opens the database at path, creating it and its table if need be.
func Open(path string) (*Store, error) {
	// The path as a file URI: a # or a % in it is part of the path.
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: "_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite: create the table: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Add keeps e, once.
func (s *Store) Add(ctx context.Context, e trace.Event) (bool, error) {
	e.At = e.At.UTC().Round(0)
	body, err := json.Marshal(e)
	if err != nil {
		return false, err
	}
	var result string
	if e.Result != nil {
		result = e.Result.ID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO events (id, actor, run, plane, kind, target, result, at, body)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		e.ID, e.Actor, e.Run, e.Plane, e.Kind, e.Target.ID, result, e.At.UnixNano(), string(body))
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return n == 1, firstOf(err, tx.Commit())
	}
	var kept string
	if err := tx.QueryRowContext(ctx, "SELECT body FROM events WHERE id = ?", e.ID).Scan(&kept); err != nil {
		return false, err
	}
	if kept != string(body) {
		return false, fmt.Errorf("%w: %s", trace.ErrConflict, e.ID)
	}
	return false, nil
}

// Events returns the events the filter selects, in order.
func (s *Store) Events(ctx context.Context, f trace.Filter) ([]trace.Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT body FROM events
		WHERE (?1 = '' OR actor = ?1) AND (?2 = '' OR run = ?2) AND (?3 = '' OR plane = ?3) AND (?4 = '' OR kind = ?4)
		AND (?5 = '' OR target = ?5) AND (?6 = '' OR result = ?6)
		ORDER BY at, seq`, f.Actor, f.Run, f.Plane, f.Kind, f.Target, f.Result)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []trace.Event
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var e trace.Event
		if err := json.Unmarshal([]byte(body), &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func firstOf(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
