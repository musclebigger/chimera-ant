package taskpack

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestADatabaseIsBuiltFromTheDataChecked: a data source changed after the
// package was checked, its rows as many, is refused as it is loaded, and no
// database is made of it.
func TestADatabaseIsBuiltFromTheDataChecked(t *testing.T) {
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
	defer root.Close()
	p, err := load(root, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.verify(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.csv"), []byte("x\n7\n8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := build(root, dir, p, []string{"a"}); err == nil || !strings.Contains(err.Error(), "changed since it was checked") {
		t.Errorf("building from data changed since it was checked: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, databases)); len(left) > 0 {
		t.Errorf("made of it: %v", left)
	}
}
