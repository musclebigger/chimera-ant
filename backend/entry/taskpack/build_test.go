package taskpack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestADatabaseIsBuiltFromTheDataChecked: a data source changed after the
// package was checked, its rows as many, is refused as it is loaded.
func TestADatabaseIsBuiltFromTheDataChecked(t *testing.T) {
	dir := t.TempDir()
	data := "x\n1\n2\n"
	if err := os.MkdirAll(filepath.Join(dir, "environment"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "environment", "a.csv"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(data))
	config := fmt.Sprintf(`artifacts = ["/app/answer.txt"]

[task]
name = "pack/a"

[metadata.fuwalls]
task_type = "测试"

[metadata.fuwalls.compute]
query_timeout_seconds = 5
max_rows = 10
max_result_bytes = 1000
max_queries = 10

[[metadata.fuwalls.data_sources]]
name = "a"
path = "a.csv"
rows = 2

[[metadata.fuwalls.files]]
path = "a.csv"
size = %d
sha256 = "%s"
`, len(data), hex.EncodeToString(sum[:]))
	for name, text := range map[string]string{"task.toml": config, "instruction.md": "How many?\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, p, err := openTask(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := p.verify(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "environment", "a.csv"), []byte("x\n7\n8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := build(context.Background(), root, p, []string{"a"}); err == nil || !strings.Contains(err.Error(), "changed since it was checked") {
		t.Errorf("building from data changed since it was checked: %v", err)
	}
}

// TestBuildingStopsWhenItsContextEnds: a task's databases are built no
// further once the context it opens the package in ends: the data is read no
// further, and nothing of it reaches a database.
func TestBuildingStopsWhenItsContextEnds(t *testing.T) {
	dir := t.TempDir()
	var data strings.Builder
	data.WriteString("x\n")
	for i := range 100000 {
		fmt.Fprintf(&data, "%d\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.csv"), []byte(data.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	sum := sha256.Sum256([]byte(data.String()))
	p := Package{
		Name:        "pack",
		DataSources: []Source{{Name: "a", Path: "a.csv", Rows: 100000}},
		Files:       []File{{Path: "a.csv", Size: int64(data.Len()), SHA256: hex.EncodeToString(sum[:])}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := build(ctx, root, p, []string{"a"}); !errors.Is(err, context.Canceled) {
		t.Errorf("building once its context ended: %v", err)
	}
	// No database at all: reading stops before one is needed, a JSON
	// source's too, and says why.
	if _, err := loadSource(ctx, nil, root, p.Files[0], "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("reading once its context ended: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(`[{"x": 1}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSource(ctx, nil, root, File{Path: "b.json"}, "b"); !errors.Is(err, context.Canceled) {
		t.Errorf("reading a JSON source once its context ended: %v", err)
	}
}

// TestConvertingStopsWhenItsContextEnds: a source read whole is converted no
// further once the context ends, CSV and JSON alike.
func TestConvertingStopsWhenItsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := readCSV(ctx, strings.NewReader("x,y\n1,2\n3,4\n")); !errors.Is(err, context.Canceled) {
		t.Errorf("CSV: %v", err)
	}
	if _, _, err := readJSON(ctx, strings.NewReader(`[{"x": 1}, {"x": 2}]`)); !errors.Is(err, context.Canceled) {
		t.Errorf("JSON: %v", err)
	}
}
