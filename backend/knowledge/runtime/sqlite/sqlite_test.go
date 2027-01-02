package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"knowledge/production"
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
		`INSERT INTO evidence (id, work, candidate, source, state, body) VALUES ('E1', 'W1', 'c1', 'payments', 'active', '{}')`,
		`INSERT INTO evidence_links (id, evidence, node, state, body) VALUES ('L1', 'E1', 'N1', 'active', '{}')`,
		`INSERT INTO indexes (id, domain, state, body) VALUES ('X1', 'D1', 'active', '{}')`,
		`INSERT INTO indexes (id, domain, state, body) VALUES ('X2', 'D1', 'active', '{}')`,
		`INSERT INTO unresolved (id, idx, state, body) VALUES ('U1', 'X1', 'open', '{}')`,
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
		"moving evidence":             {`UPDATE evidence SET candidate = 'c9'`, "never moved"},
		"evidence of another source":  {`UPDATE evidence SET source = 'merchants'`, "never moved"},
		"deleting a link":             {`DELETE FROM evidence_links`, "never deleted"},
		"moving a link":               {`UPDATE evidence_links SET node = 'N2'`, "never moved"},
		"a link to other evidence":    {`UPDATE evidence_links SET evidence = 'E9'`, "never moved"},
		"a link to no evidence":       {`INSERT INTO evidence_links (id, evidence, node, state, body) VALUES ('L9', 'E9', 'N1', 'active', '{}')`, "FOREIGN KEY"},
		"a link to two subjects":      {`INSERT INTO evidence_links (id, evidence, node, relation, state, body) VALUES ('L9', 'E1', 'N1', 'R1', 'active', '{}')`, "CHECK"},
		"a link to nothing":           {`INSERT INTO evidence_links (id, evidence, state, body) VALUES ('L9', 'E1', 'active', '{}')`, "CHECK"},
		"moving a relation's end":     {`UPDATE relations SET to_node = 'N1'`, "never changed"},
		"a node of no domain":         {`INSERT INTO nodes (id, domain, state, body) VALUES ('N9', 'D9', 'unclassified', '{}')`, "FOREIGN KEY"},
		"a source of no candidate":    {`INSERT INTO node_sources (node, work, candidate) VALUES ('N2', 'W1', 'c9')`, "FOREIGN KEY"},
		"a relation to nothing":       {`INSERT INTO relations (id, type, from_node, to_node, state, body) VALUES ('R9', 'RT1', 'N1', 'N9', 'active', '{}')`, "FOREIGN KEY"},
		"evidence of no candidate":    {`INSERT INTO evidence (id, work, candidate, source, state, body) VALUES ('E9', 'W1', 'c9', 'payments', 'active', '{}')`, "FOREIGN KEY"},
		"a concept of no domain":      {`INSERT INTO concepts (id, domain, state, body) VALUES ('C9', 'D9', 'active', '{}')`, "FOREIGN KEY"},
		"a relation of no type":       {`INSERT INTO relations (id, type, from_node, to_node, state, body) VALUES ('R9', 'RT9', 'N1', 'N2', 'active', '{}')`, "FOREIGN KEY"},
		"merged into no node":         {`UPDATE nodes SET merged_into = 'N9' WHERE id = 'N2'`, "FOREIGN KEY"},
		"an index of no parent":       {`INSERT INTO indexes (id, domain, parent, state, body) VALUES ('X9', 'D1', 'X8', 'active', '{}')`, "FOREIGN KEY"},
		"an index covering nothing":   {`INSERT INTO index_concepts (idx, concept) VALUES ('X1', 'C9')`, "FOREIGN KEY"},
		"an open item of no index":    {`INSERT INTO unresolved (id, idx, state, body) VALUES ('U9', 'X9', 'open', '{}')`, "FOREIGN KEY"},
		"moving an open item":         {`UPDATE unresolved SET idx = 'X2'`, "never moved"},
		"deleting an open item":       {`DELETE FROM unresolved`, "never deleted"},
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
	c, _ := semantic.NewConcept("C1", d, semantic.ConceptTerms{Name: "merchant", Definition: "who is paid"}, nil, at)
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

// old opens the database at path as the code of #3 and #18 left it: a work, a
// domain and node N1 at version 1, and evidence E1 attached to N1 at version
// 2, in the evidence table of then.
func old(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	defer rt.Close()
	worker := semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}
	if err := rt.WriteWork(ctx, worker, "W1", "T1", []production.Candidate{{ID: "c1", Kind: semantic.Entity, Statement: "Crossfit_Hanna",
		Fields: []production.Field{{Source: "payments", Type: semantic.Database, Name: "merchant", Version: "v1"}}}},
		production.Acceptance{Task: "T1", Worker: "worker-1", By: "task-lead"}); err != nil {
		t.Fatal(err)
	}
	agents := semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}
	if _, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "k1", Ops: []semantic.Op{
		semantic.CreateDomain{ID: "D1", Name: "payments"},
		semantic.AddNode{ID: "N1", Domain: "D1", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
	}}); err != nil {
		t.Fatal(err)
	}
	e1 := `{"ID":"E1","Node":"N1","Source":{"Work":"W1","Candidate":"c1"},"Field":{"Source":"payments","Name":"merchant"},` +
		`"Quote":"Crossfit_Hanna","SourceVersion":"v1","State":"active","Created":{"By":{"Role":"semantic_agents","Name":"classifier"},"At":"2026-12-20T00:00:00Z"}}`
	for _, q := range []string{
		`PRAGMA foreign_keys = OFF`,
		`DROP TABLE evidence_links`, `DROP TABLE evidence`,
		`CREATE TABLE evidence (id TEXT PRIMARY KEY, node TEXT REFERENCES nodes(id), relation TEXT REFERENCES relations(id),
			work TEXT NOT NULL, candidate TEXT NOT NULL, state TEXT NOT NULL, body TEXT NOT NULL,
			FOREIGN KEY (work, candidate) REFERENCES candidates(work, id), CHECK ((node IS NULL) <> (relation IS NULL)))`,
		`INSERT INTO evidence (id, node, work, candidate, state, body) VALUES ('E1', 'N1', 'W1', 'c1', 'active', '` + e1 + `')`,
		`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR2', 'k2', 'committed', 2, '{"ID":"CR2","Key":"k2","Status":"committed","Version":2}')`,
		`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR2', 2, 'evidence', 'E1', 'created', '` + e1 + `')`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// TestASourceToldOfBeforeItsChangesWereRememberedKnowsItsLast: a data source
// stored before its notifications were remembered was last told of a whole
// update to what it is: told that again, nothing changes.
func TestASourceToldOfBeforeItsChangesWereRememberedKnowsItsLast(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	person := semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}
	current := func(rt *runtime.Runtime) runtime.Version {
		t.Helper()
		var v runtime.Version
		if err := rt.View(ctx, func(r runtime.Reader) (err error) { v, err = r.Version(); return err }); err != nil {
			t.Fatal(err)
		}
		return v
	}
	notify := func(rt *runtime.Runtime, key, version string) runtime.Version {
		t.Helper()
		if _, err := rt.Submit(ctx, person, runtime.ChangeRequest{Key: key, Base: current(rt),
			Ops: []semantic.Op{semantic.UpdateSource{Source: "payments", Version: version}}}); err != nil {
			t.Fatal(err)
		}
		return current(rt)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	notify(rt, "n1", "v2")
	rt.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE data_sources SET body = json_remove(body, '$.Changes')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	rt = runtime.New(s)
	defer rt.Close()
	before := current(rt)
	if again := notify(rt, "n2", "v2"); again != before {
		t.Errorf("told again what it was last told: version %d, was %d", again, before)
	}
}

// TestWhatEvidenceToBeVerifiedRestsUnderIsRecheckedOnceRechecksAreKept:
// a database of before rechecks were kept, with evidence to be verified
// again, rechecks, once opened, what rests on it, as a baseline.
func TestWhatEvidenceToBeVerifiedRestsUnderIsRecheckedOnceRechecksAreKept(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	person := semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}
	var v runtime.Version
	if err := rt.View(ctx, func(r runtime.Reader) (err error) { v, err = r.Version(); return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Submit(ctx, person, runtime.ChangeRequest{Key: "v2", Base: v,
		Ops: []semantic.Op{semantic.UpdateSource{Source: "payments", Version: "v2"}}}); err != nil {
		t.Fatal(err)
	}
	rt.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP TABLE rechecks`, `DROP TRIGGER changes_never_deleted`, `DELETE FROM changes WHERE kind = 'recheck'`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	// Opening it fails the first time, N1 unreadable, and keeps nothing of
	// it: opened again, N1 readable, it rechecks.
	var n1 string
	if err := db.QueryRow(`SELECT body FROM nodes WHERE id = 'N1'`).Scan(&n1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE nodes SET body = '{' WHERE id = 'N1'`); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("opened with N1 unreadable")
	}
	if _, err := db.Exec(`UPDATE nodes SET body = ? WHERE id = 'N1'`, n1); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	rt = runtime.New(s)
	defer rt.Close()
	if err := rt.View(ctx, func(r runtime.Reader) error {
		open, err := r.OpenRechecks()
		if err == nil && (len(open) != 1 || open[0].ID != "node:N1" || !open[0].Direct) {
			t.Errorf("rechecks once kept: %+v", open)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.At(ctx, runtime.Latest, func(snap runtime.Snapshot) error {
		_, err := snap.Recheck("node:N1")
		return err
	}); err != nil {
		t.Errorf("N1's recheck at the latest version: %v", err)
	}
}

// TestADatabaseOpenedAtOnceRechecksOnce: a database of before rechecks were
// kept, opened by several at once, rechecks what its evidence to be verified
// again affects once.
func TestADatabaseOpenedAtOnceRechecksOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	person := semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}
	var v runtime.Version
	if err := rt.View(ctx, func(r runtime.Reader) (err error) { v, err = r.Version(); return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Submit(ctx, person, runtime.ChangeRequest{Key: "v2", Base: v,
		Ops: []semantic.Op{semantic.UpdateSource{Source: "payments", Version: "v2"}}}); err != nil {
		t.Fatal(err)
	}
	rt.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP TABLE rechecks`, `DROP TRIGGER changes_never_deleted`, `DELETE FROM changes WHERE kind = 'recheck'`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()
	const n = 8
	errs := make(chan error, n)
	for range n {
		go func() {
			s, err := Open(path)
			if err == nil {
				err = s.Close()
			}
			errs <- err
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	rt = runtime.New(s)
	defer rt.Close()
	if err := rt.View(ctx, func(r runtime.Reader) error {
		n1, err := r.Recheck("node:N1")
		if err == nil && (n1.Impacts != 1 || len(n1.Causes) != 1) {
			t.Errorf("N1's recheck, its database opened %d times at once: %+v", n, n1)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestEvidenceAttachedBeforeLinksBecomesItsLink: evidence that #3 attached to
// a node is, opened by the code of #5, the same evidence and a link
// supporting the node, recorded as a baseline; versions before read it as
// that link too.
func TestEvidenceAttachedBeforeLinksBecomesItsLink(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	links := func(v runtime.Version) []string {
		var out []string
		if err := rt.At(ctx, v, func(snap runtime.Snapshot) error {
			got, err := snap.LinksOf(semantic.KindNode, "N1")
			for _, l := range got {
				out = append(out, l.ID+" "+l.Evidence+" "+string(l.Stance))
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := links(runtime.Latest); len(got) != 1 || got[0] != "L-E1 E1 supports" {
		t.Errorf("N1's links at the latest version: %v", got)
	}
	if got := links(2); len(got) != 1 || got[0] != "L-E1 E1 supports" {
		t.Errorf("N1's links at version 2, before the move: %v", got)
	}
	if got := links(1); len(got) != 0 {
		t.Errorf("N1's links at version 1: %v", got)
	}
	if err := rt.At(ctx, 2, func(snap runtime.Snapshot) error {
		ids, err := snap.IDs(semantic.KindEvidenceLink)
		if err == nil && (len(ids) != 1 || ids[0] != "L-E1") {
			t.Errorf("the evidence links at version 2: %v", ids)
		}
		// Read as it was then, it is what the move made of it.
		e, err := snap.Evidence("E1")
		if err == nil && (e.Validity != semantic.Valid || e.Type != semantic.Database || !e.Verifiable()) {
			t.Errorf("E1 at version 2 %+v", e)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if tr, err := rt.TraceAt(ctx, 2, "N1"); err != nil || len(tr.Evidence) != 1 || tr.Evidence[0].Field.Version != "v1" {
		t.Errorf("N1 traced at version 2: %+v, %v", tr, err)
	}
	var e *semantic.Evidence
	var requests []*runtime.Request
	var changes []runtime.Change
	if err := rt.View(ctx, func(r runtime.Reader) (err error) {
		if e, err = r.Evidence("E1"); err != nil {
			return err
		}
		if requests, err = r.Requests(runtime.RequestFilter{}); err != nil {
			return err
		}
		changes, err = r.Changes(runtime.ChangeFilter{Since: 2})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if e.Validity != semantic.Valid || e.Access != semantic.Available || e.Type != semantic.Database {
		t.Errorf("E1 moved %+v", e)
	}
	last := requests[len(requests)-1]
	if last.Kind != runtime.Baseline || last.Version != 3 || len(changes) != 2 ||
		changes[0].Object != "E1" || changes[0].Type != runtime.Modified || changes[1].Object != "L-E1" || changes[1].Type != runtime.Created {
		t.Errorf("the baseline %+v, changes %+v", last, changes)
	}
	// Opened again, there is nothing more to move or adopt.
	rt.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	rt = runtime.New(s)
	defer rt.Close()
	if err := rt.At(ctx, runtime.Latest, func(snap runtime.Snapshot) error {
		if snap.Version() != 3 {
			t.Errorf("version %d opened again, want 3", snap.Version())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestNothingRestsOnNothingOrOnItself: a relation's ends and a synthesis's
// nodes rest on work; nodes that rest on nothing, or on each other, as only
// a damaged database could hold, are no ground.
func TestNothingRestsOnNothingOrOnItself(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	node := func(id, derived string) string {
		from := ""
		if derived != "" {
			from = `,"DerivedFrom":["` + derived + `"]`
		}
		return `INSERT INTO nodes (id, domain, state, body) VALUES ('` + id + `', 'D1', 'unclassified', '{"ID":"` + id +
			`","Domain":"D1","Kind":"synthesis","Statement":"x","State":"unclassified"` + from + `}')`
	}
	for _, q := range []string{node("N9", ""), node("S1", "S2"), node("S2", "S1"),
		`INSERT INTO relation_types (id, state, body) VALUES ('RT1', 'active', '{"ID":"RT1","Name":"about","Definition":"x","State":"active"}')`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	defer rt.Close()
	agents := semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "relater"}
	for name, c := range map[string]struct {
		op   semantic.Op
		says string
	}{
		"a relation to a node on nothing": {semantic.Relate{ID: "R1", Type: "RT1", From: "N1", To: "N9"}, "rests on nothing"},
		"a synthesis of a node on itself": {semantic.AddNode{ID: "S3", Domain: "D1", Kind: semantic.Synthesis, Statement: "x", DerivedFrom: []string{"N1", "S1"}}, "rests on itself"},
		"a relation to a node on itself":  {semantic.Relate{ID: "R1", Type: "RT1", From: "S2", To: "N1"}, "rests on itself"},
	} {
		_, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: name, Base: 4, Ops: []semantic.Op{c.op}})
		if !errors.Is(err, semantic.ErrInvalid) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want refused: %s", name, err, c.says)
		}
	}
}

// TestSavingNeverMovesWhatEvidenceAndRelationsReferTo: saving evidence, a
// link or a relation with what it refers to changed is refused by the
// database, as writing it there directly is.
func TestSavingNeverMovesWhatEvidenceAndRelationsReferTo(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	agents := semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}
	rt := runtime.New(s)
	if _, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "more", Base: 3, Ops: []semantic.Op{
		semantic.AddNode{ID: "N2", Domain: "D1", Kind: semantic.Entity, Statement: "x", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.DefineRelationType{ID: "RT1", Name: "about", Definition: "x"},
		semantic.Relate{ID: "R1", Type: "RT1", From: "N1", To: "N2"},
	}}); err != nil {
		t.Fatal(err)
	}
	for name, move := range map[string]func(runtime.Tx) error{
		"a link to another node": func(tx runtime.Tx) error {
			l, err := tx.EvidenceLink("L-E1")
			if err != nil {
				return err
			}
			l.Node = "N2"
			return tx.Save(l)
		},
		"evidence of another candidate": func(tx runtime.Tx) error {
			e, err := tx.Evidence("E1")
			if err != nil {
				return err
			}
			e.Field.Source = "merchants"
			return tx.Save(e)
		},
		"a relation to another node": func(tx runtime.Tx) error {
			r, err := tx.Relation("R1")
			if err != nil {
				return err
			}
			r.To = "N1"
			return tx.Save(r)
		},
	} {
		if err := s.Update(ctx, move); err == nil || !strings.Contains(err.Error(), "never") {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
}

// TestANodeFromBeforeVerificationVerifiedAndBackIsAsItWas: a node written
// before verification was kept, verified and back to unverified in one
// request, changed nothing.
func TestANodeFromBeforeVerificationVerifiedAndBackIsAsItWas(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE nodes SET body = json_remove(body, '$.Verification') WHERE id = 'N1'`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	defer rt.Close()
	agents := semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}
	var v runtime.Version
	if err := rt.View(ctx, func(r runtime.Reader) (err error) {
		v, err = r.Version()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	rc, err := rt.Submit(ctx, agents, runtime.ChangeRequest{Key: "back", Base: v, Ops: []semantic.Op{
		semantic.VerifyNode{Node: "N1", Verification: semantic.Verified},
		semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified},
	}})
	if err != nil || rc.Request.Status != runtime.NoOp {
		t.Errorf("a node from before verification verified and back: %+v, %+v, %v", rc.Request, rc.Changes, err)
	}
}

// TestEvidenceAttachedToWhatEndedMovesToAnEndedLink: evidence of #3 that was
// invalidated, or attached to a node that was, becomes a link that is
// invalidated too, as of when that was; before, it is live.
func TestEvidenceAttachedToWhatEndedMovesToAnEndedLink(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	// In the database of #3, as it is, before it is moved: at version 3, E2,
	// attached to N1, invalidated; at version 4, N1 invalidated.
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	gone := `"State":"invalidated","Invalidated":{"By":{"Role":"human","Name":"auditor"},"At":"2026-12-20T01:00:00Z","Reason":"wrong"}`
	e2 := `{"ID":"E2","Node":"N1","Source":{"Work":"W1","Candidate":"c1"},"Field":{"Source":"payments","Name":"merchant"},` +
		`"Quote":"x","SourceVersion":"v1",` + gone + `,"Created":{"By":{"Role":"semantic_agents","Name":"classifier"},"At":"2026-12-20T00:00:00Z"}}`
	var n1 string
	if err := db.QueryRow(`SELECT body FROM nodes WHERE id = 'N1'`).Scan(&n1); err != nil {
		t.Fatal(err)
	}
	n1 = strings.Replace(n1, `"State":"unclassified"`, gone, 1)
	for _, q := range []string{
		`INSERT INTO evidence (id, node, work, candidate, state, body) VALUES ('E2', 'N1', 'W1', 'c1', 'invalidated', '` + e2 + `')`,
		`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR3', 'k3', 'committed', 3, '{}'), ('CR4', 'k4', 'committed', 4, '{}')`,
		`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR3', 3, 'evidence', 'E2', 'created', '` + e2 + `')`,
		`UPDATE nodes SET state = 'invalidated', body = '` + n1 + `' WHERE id = 'N1'`,
		`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR4', 4, 'node', 'N1', 'invalidated', '` + n1 + `')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	defer rt.Close()
	states := func(v runtime.Version) map[string]semantic.State {
		got := map[string]semantic.State{}
		if err := rt.At(ctx, v, func(snap runtime.Snapshot) error {
			links, err := snap.LinksOf(semantic.KindNode, "N1")
			for _, l := range links {
				got[l.ID] = l.State
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for v, want := range map[runtime.Version]map[string]semantic.State{
		2:              {"L-E1": semantic.Active},
		3:              {"L-E1": semantic.Active, "L-E2": semantic.Invalidated},
		4:              {"L-E1": semantic.Invalidated, "L-E2": semantic.Invalidated},
		runtime.Latest: {"L-E1": semantic.Invalidated, "L-E2": semantic.Invalidated},
	} {
		got := states(v)
		if len(got) != len(want) {
			t.Errorf("links of N1 at version %d: %v, want %v", v, got, want)
		}
		for id, state := range want {
			if got[id] != state {
				t.Errorf("link %s at version %d is %s, want %s", id, v, got[id], state)
			}
		}
	}
}

// TestALinkEndsWhenWhatItJoinedFirstEnded: evidence of #3 attached to a node
// that was invalidated before it was becomes a link invalidated as the node
// was, at every version after.
func TestALinkEndsWhenWhatItJoinedFirstEnded(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	// At version 3, N1 invalidated; at version 4, E1 attached to it.
	ended := func(reason string) string {
		return `"State":"invalidated","Invalidated":{"By":{"Role":"human","Name":"auditor"},"At":"2026-12-20T01:00:00Z","Reason":"` + reason + `"}`
	}
	var n1, e1 string
	if err := db.QueryRow(`SELECT body FROM nodes WHERE id = 'N1'`).Scan(&n1); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT body FROM evidence WHERE id = 'E1'`).Scan(&e1); err != nil {
		t.Fatal(err)
	}
	n1 = strings.Replace(n1, `"State":"unclassified"`, ended("node first"), 1)
	e1 = strings.Replace(e1, `"State":"active"`, ended("evidence after"), 1)
	for _, q := range []string{
		`INSERT INTO change_requests (id, key, status, version, body) VALUES ('CR3', 'k3', 'committed', 3, '{}'), ('CR4', 'k4', 'committed', 4, '{}')`,
		`UPDATE nodes SET state = 'invalidated', body = '` + n1 + `' WHERE id = 'N1'`,
		`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR3', 3, 'node', 'N1', 'invalidated', '` + n1 + `')`,
		`UPDATE evidence SET state = 'invalidated', body = '` + e1 + `' WHERE id = 'E1'`,
		`INSERT INTO changes (request, version, kind, object, type, after) VALUES ('CR4', 4, 'evidence', 'E1', 'invalidated', '` + e1 + `')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(s)
	defer rt.Close()
	for _, v := range []runtime.Version{3, 4, runtime.Latest} {
		if err := rt.At(ctx, v, func(snap runtime.Snapshot) error {
			l, err := snap.EvidenceLink("L-E1")
			if err == nil && (l.State != semantic.Invalidated || l.Invalidated == nil || l.Invalidated.Reason != "node first") {
				t.Errorf("L-E1 at version %d %+v: want it ended as the node did", v, l)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestADatabaseFromBeforeTheLogIsMoved: a database of #3, which had no change
// log, with evidence attached to a node that ended, opens: the link ends as
// the evidence did, there being no log to tell which ended first.
func TestADatabaseFromBeforeTheLogIsMoved(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	old(t, path)
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	ended := `"State":"invalidated","Invalidated":{"By":{"Role":"human","Name":"auditor"},"At":"2026-12-20T01:00:00Z","Reason":"wrong"}`
	for _, q := range []string{
		`DROP TABLE changes`, `DROP TABLE change_requests`,
		`UPDATE nodes SET state = 'invalidated', body = replace(body, '"State":"unclassified"', '` + ended + `') WHERE id = 'N1'`,
		`UPDATE evidence SET state = 'invalidated', body = replace(body, '"State":"active"', '` + strings.Replace(ended, "wrong", "evidence", 1) + `') WHERE id = 'E1'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open a database of #3: %v", err)
	}
	rt := runtime.New(s)
	defer rt.Close()
	if err := rt.At(ctx, runtime.Latest, func(snap runtime.Snapshot) error {
		l, err := snap.EvidenceLink("L-E1")
		if err == nil && (l.State != semantic.Invalidated || l.Invalidated == nil || l.Invalidated.Reason != "evidence") {
			t.Errorf("L-E1 %+v: want it ended as the evidence did", l)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestAPathIsAPath: a database at a path that reads as URI syntax, a # or a
// %, or that is not ASCII, is opened there.
func TestAPathIsAPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "工具 a#b %41")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "knowledge.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("no database at %s: %v", path, err)
	}
}

// TestWhatWaitsIsFoundByIndex: whether a node was made of a candidate is
// found by an index on the candidate, not by reading every node's sources.
func TestWhatWaitsIsFoundByIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var id, parent, unused int
	var plan string
	if err := db.QueryRow(`EXPLAIN QUERY PLAN SELECT 1 FROM node_sources WHERE work = 'W1' AND candidate = 'c1'`).Scan(&id, &parent, &unused, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "node_sources_by_candidate") {
		t.Errorf("found by %q; want the index on the candidate", plan)
	}
}

// TestARequestsChangesAreFoundByIndex: the changes of one request are read
// by an index on the request, not by going through the whole log, as the
// control plane reads them proposal by proposal.
func TestARequestsChangesAreFoundByIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var id, parent, unused int
	var plan string
	if err := db.QueryRow(`EXPLAIN QUERY PLAN SELECT 1 FROM changes WHERE request = 'CR-1'`).Scan(&id, &parent, &unused, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "changes_by_request") {
		t.Errorf("found by %q; want the index on the request", plan)
	}
}

// TestADatabaseIsMadeOnceItHasItsTables: a file there before Open made its
// tables in it is not taken for a database made, and reading it makes none.
func TestADatabaseIsMadeOnceItHasItsTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	made := func() bool {
		t.Helper()
		s, err := OpenReadOnly(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		made, err := s.Made(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return made
	}
	if made() || made() {
		t.Error("an empty file is taken for a database made")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !made() {
		t.Error("a database Open made is not taken for one")
	}
}

// TestADatabaseOpenedToReadChangesNothing: a database opened read-only is
// read as Open left it, and refuses every write; one Open never made is not
// opened at all.
func TestADatabaseOpenedToReadChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	if _, err := OpenReadOnly(path); err == nil {
		t.Fatal("opened a database Open never made")
	}
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(w)
	ctx := context.Background()
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "merchant", Version: "v1"}
	if err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}, "W1", "T1",
		[]production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "s", Fields: []production.Field{field}}},
		production.Acceptance{Task: "T1", Worker: "worker-1", By: "lead"}); err != nil {
		t.Fatal(err)
	}
	rt.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	ro := runtime.New(r)
	defer ro.Close()
	if err := ro.View(ctx, func(rd runtime.Reader) error {
		_, err := rd.Work("W1")
		return err
	}); err != nil {
		t.Errorf("reading what Open left: %v", err)
	}
	err = ro.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}, "W2", "T2",
		[]production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "s", Fields: []production.Field{field}}},
		production.Acceptance{Task: "T2", Worker: "worker-1", By: "lead"})
	if err == nil {
		t.Error("a database opened to read took a write")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("opening the database to read changed it")
	}
}
