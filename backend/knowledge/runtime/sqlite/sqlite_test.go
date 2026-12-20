package sqlite

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"knowledge/runtime"
	"knowledge/semantic"
)

// TestTheDatabaseRefusesOnItsOwn writes past Knowledge Runtime, straight to
// the database: what must never happen is refused there too.
func TestTheDatabaseRefusesOnItsOwn(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, q := range []string{
		`INSERT INTO works (id, worker, task, body) VALUES ('W1', 'worker-1', 'T1', '{}')`,
		`INSERT INTO candidates (work, id) VALUES ('W1', 'c1')`,
		`INSERT INTO domains (id, state, body) VALUES ('D1', 'active', '{}')`,
		`INSERT INTO relation_types (id, state, body) VALUES ('RT1', 'active', '{}')`,
		`INSERT INTO nodes (id, domain, state, body) VALUES ('N1', 'D1', 'unclassified', '{}')`,
		`INSERT INTO nodes (id, domain, state, body) VALUES ('N2', 'D1', 'unclassified', '{}')`,
		`INSERT INTO node_sources (node, work, candidate) VALUES ('N1', 'W1', 'c1')`,
		`INSERT INTO relations (id, type, from_node, to_node, state, body) VALUES ('R1', 'RT1', 'N1', 'N2', 'active', '{}')`,
		`INSERT INTO evidence (id, node, work, candidate, state, body) VALUES ('E1', 'N1', 'W1', 'c1', 'active', '{}')`,
		`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR1', 'k1', 'committed', 1, '{}')`,
		`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR2', 'k2', 'failed', 1, '{}')`,
		`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR3', 'k2', 'failed', 1, '{}')`,
		`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR4', 'k4', 'no_op', 1, '{}')`,
		`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR1', 1, 'node', 'N1', 'created', '{}')`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for name, c := range map[string]struct{ query, says string }{
		"deleting a node":             {`DELETE FROM nodes WHERE id = 'N2'`, "never deleted"},
		"deleting evidence":           {`DELETE FROM evidence`, "never deleted"},
		"deleting work":               {`DELETE FROM works`, "never deleted"},
		"changing work":               {`UPDATE works SET task = 'T2'`, "never changed"},
		"changing a candidate":        {`UPDATE candidates SET id = 'c9'`, "never changed"},
		"moving a node's source":      {`UPDATE node_sources SET node = 'N2'`, "never changed"},
		"moving evidence":             {`UPDATE evidence SET node = 'N2'`, "never moved"},
		"moving a relation's end":     {`UPDATE relations SET to_node = 'N1'`, "never changed"},
		"a node of no domain":         {`INSERT INTO nodes (id, domain, state, body) VALUES ('N9', 'D9', 'unclassified', '{}')`, "FOREIGN KEY"},
		"a source of no candidate":    {`INSERT INTO node_sources (node, work, candidate) VALUES ('N2', 'W1', 'c9')`, "FOREIGN KEY"},
		"a relation to nothing":       {`INSERT INTO relations (id, type, from_node, to_node, state, body) VALUES ('R9', 'RT1', 'N1', 'N9', 'active', '{}')`, "FOREIGN KEY"},
		"evidence on nothing":         {`INSERT INTO evidence (id, work, candidate, state, body) VALUES ('E9', 'W1', 'c1', 'active', '{}')`, "CHECK"},
		"evidence on two subjects":    {`INSERT INTO evidence (id, node, relation, work, candidate, state, body) VALUES ('E9', 'N1', 'R1', 'W1', 'c1', 'active', '{}')`, "CHECK"},
		"evidence of no candidate":    {`INSERT INTO evidence (id, node, work, candidate, state, body) VALUES ('E9', 'N1', 'W1', 'c9', 'active', '{}')`, "FOREIGN KEY"},
		"a concept of no domain":      {`INSERT INTO concepts (id, domain, state, body) VALUES ('C9', 'D9', 'active', '{}')`, "FOREIGN KEY"},
		"a relation of no type":       {`INSERT INTO relations (id, type, from_node, to_node, state, body) VALUES ('R9', 'RT9', 'N1', 'N2', 'active', '{}')`, "FOREIGN KEY"},
		"merged into no node":         {`UPDATE nodes SET merged_into = 'N9' WHERE id = 'N2'`, "FOREIGN KEY"},
		"an index of no parent":       {`INSERT INTO indexes (id, domain, parent, state, body) VALUES ('X9', 'D1', 'X8', 'active', '{}')`, "FOREIGN KEY"},
		"deleting a request":          {`DELETE FROM change_requests WHERE id = 'CR4'`, "never deleted"},
		"deleting a change":           {`DELETE FROM changes`, "never deleted"},
		"rewriting a request":         {`UPDATE change_requests SET status = 'rejected' WHERE id = 'CR4'`, "never changed"},
		"rewriting a change":          {`UPDATE changes SET after = '{"State":"merged"}'`, "never changed"},
		"two commits of a version":    {`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR9', 'k9', 'committed', 1, '{}')`, "UNIQUE"},
		"a key reused":                {`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR9', 'k1', 'rejected', 1, '{}')`, "UNIQUE"},
		"a change of no commit":       {`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR4', 1, 'node', 'N1', 'modified', '{}')`, "of the version its request committed"},
		"a change of another version": {`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR1', 2, 'node', 'N1', 'modified', '{}')`, "of the version its request committed"},
		"an unknown status":           {`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR9', 'k9', 'pending_approval', 1, '{}')`, "CHECK"},
	} {
		_, err := s.db.Exec(c.query)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want refused (%s)", name, err, c.says)
		}
	}
}

// TestObjectsWrittenWithoutTheLogAreAdopted: objects written before the
// change log began, or past it, are recorded as a baseline version when the
// database is opened, so that snapshots have them as they are.
func TestObjectsWrittenWithoutTheLogAreAdopted(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// As the code of #3 wrote them: the objects, and no change log.
	at := semantic.Stamp{By: semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}, At: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}
	d, _ := semantic.NewDomain("D1", "payments", "", at)
	c, _ := semantic.NewConcept("C1", d, "merchant", "who is paid", at)
	body := func(v any) []byte {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, q := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO domains (id, state, body) VALUES (?, ?, ?)`, []any{d.ID, d.State, body(d)}},
		{`INSERT INTO concepts (id, domain, state, body) VALUES (?, ?, ?, ?)`, []any{c.ID, d.ID, c.State, body(c)}},
	} {
		if _, err := s.db.Exec(q.query, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	defer rt.Close()
	concept := func(v runtime.Version) (*semantic.Concept, error) {
		var got *semantic.Concept
		err := rt.At(ctx, v, func(snap runtime.Snapshot) (err error) {
			got, err = snap.Concept("C1")
			return err
		})
		return got, err
	}
	if got, err := concept(runtime.Latest); err != nil || got.Definition != "who is paid" {
		t.Fatalf("C1 at the latest version: %+v, %v", got, err)
	}
	var baseline []*runtime.Request
	if err := rt.View(ctx, func(r runtime.Reader) (err error) {
		baseline, err = r.Requests(runtime.RequestFilter{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(baseline) != 1 || baseline[0].Kind != runtime.Baseline || baseline[0].Version != 1 || baseline[0].Status != runtime.Committed {
		t.Fatalf("requests %+v: want one baseline at version 1", baseline)
	}
	// Opened again, there is nothing more to adopt.
	rt.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	// An object changed past the log is adopted as it now is.
	if _, err := s.db.Exec(`UPDATE concepts SET body = ? WHERE id = 'C1'`, []byte(strings.Replace(string(body(c)), "who is paid", "who is paid by card", 1))); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	rt = runtime.New(s)
	defer rt.Close()
	if got, err := concept(runtime.Latest); err != nil || got.Definition != "who is paid by card" {
		t.Errorf("C1 at the latest version: %+v, %v", got, err)
	}
	if got, err := concept(1); err != nil || got.Definition != "who is paid" {
		t.Errorf("C1 at version 1: %+v, %v", got, err)
	}
	var v runtime.Version
	if err := rt.View(ctx, func(r runtime.Reader) (err error) {
		v, err = r.Version()
		return err
	}); err != nil || v != 2 {
		t.Errorf("version %d, %v: want the two baselines only", v, err)
	}
}

// TestABaselineTakesNoRequestsKey: a request submitted under whatever key a
// baseline might be named by keeps its key, and a database of the code of #18
// still opens and adopts what the log lacks.
func TestABaselineTakesNoRequestsKey(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// As the code of #18 made it: the key index over every key.
	if _, err := s.db.Exec(`DROP INDEX change_requests_by_submitted_key;
		CREATE UNIQUE INDEX change_requests_by_key ON change_requests (key) WHERE status <> 'failed'`); err != nil {
		t.Fatal(err)
	}
	agents := semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}
	req := runtime.ChangeRequest{Key: "baseline-1", Ops: []semantic.Op{semantic.ClassifyNode{Node: "N9", Concept: "C9"}}}
	rt := runtime.New(s)
	if _, err := rt.Submit(ctx, agents, req); !runtime.IsNotFound(err) {
		t.Fatalf("a request on nothing: %v", err)
	}
	d, _ := semantic.NewDomain("D1", "payments", "", semantic.Stamp{By: agents, At: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)})
	body, _ := json.Marshal(d)
	if _, err := s.db.Exec(`INSERT INTO domains (id, state, body) VALUES (?, ?, ?)`, d.ID, d.State, body); err != nil {
		t.Fatal(err)
	}
	rt.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatalf("open with a request under key baseline-1: %v", err)
	}
	rt = runtime.New(s)
	if err := rt.At(ctx, runtime.Latest, func(snap runtime.Snapshot) error {
		_, err := snap.Domain("D1")
		return err
	}); err != nil {
		t.Errorf("D1 at the latest version: %v", err)
	}
	rc, err := rt.Submit(ctx, agents, req)
	if err == nil || !rc.Replayed || rc.Request.Status != runtime.Rejected || rc.Request.Kind != runtime.Organization {
		t.Errorf("the request under key baseline-1 submitted again: %+v, %v", rc.Request, err)
	}
	// A second baseline takes no key of the first either.
	d.Description = "changed past the log"
	body, _ = json.Marshal(d)
	if _, err := s.db.Exec(`UPDATE domains SET body = ? WHERE id = ?`, body, d.ID); err != nil {
		t.Fatal(err)
	}
	rt.Close()
	if s, err = Open(path); err != nil {
		t.Fatalf("open for a second baseline: %v", err)
	}
	rt = runtime.New(s)
	defer rt.Close()
	if err := rt.At(ctx, runtime.Latest, func(snap runtime.Snapshot) error {
		got, err := snap.Domain("D1")
		if err == nil && (got.Description != d.Description || snap.Version() != 2) {
			t.Errorf("D1 %+v at version %d", got, snap.Version())
		}
		return err
	}); err != nil {
		t.Error(err)
	}
}
