package taskpack

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestADatabaseRemovedBeforeItIsAttachedIsBuiltAgain: when another task,
// opening the package after its data changed, removes the database this one
// built before it attaches it, attaching tells so, and Open builds it again.
func TestADatabaseRemovedBeforeItIsAttachedIsBuiltAgain(t *testing.T) {
	dir := t.TempDir()
	data := "x\n1\n2\n"
	if err := os.WriteFile(filepath.Join(dir, "a.csv"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(data))
	manifest, _ := json.Marshal(map[string]any{
		"name": "pack", "task_type": "测试",
		"data_sources": []any{map[string]any{"name": "a", "path": "a.csv", "rows": 2}},
		"compute":      map[string]any{"query_timeout_seconds": 5, "max_rows": 10, "max_result_bytes": 1000, "max_queries": 10},
		"files":        []any{map[string]any{"path": "a.csv", "url": "https://example.com/a.csv", "size": len(data), "sha256": hex.EncodeToString(sum[:])}},
	})
	if err := os.WriteFile(filepath.Join(dir, "package.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := load(root, dir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := build(root, dir, p, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(paths["a"]); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	e := &Env{root: root, pkg: p, grant: map[string]bool{"a": true}, db: db}
	err = e.open(context.Background(), paths)
	e.Close()
	if !errors.Is(err, errGone) {
		t.Fatalf("attaching a database removed meanwhile: %v, want errGone", err)
	}
	env, err := Open(context.Background(), dir, Task{Sources: []string{"a"}})
	if err != nil {
		t.Fatalf("opening again: %v", err)
	}
	defer env.Close()
	if out, err := env.Query(context.Background(), "SELECT sum(x) FROM a"); err != nil || out != "sum(x)\n3\n（共 1 行）\n" {
		t.Errorf("the data: %q, %v", out, err)
	}
}
