package sqlite

import (
	"path/filepath"
	"strings"
	"testing"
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
