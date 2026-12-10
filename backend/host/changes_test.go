package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCopyAndDiffTrees(t *testing.T) {
	base, work := t.TempDir(), filepath.Join(t.TempDir(), "copy")
	big := strings.Repeat("x", maxTextSize+1)
	writeFiles(t, base, map[string]string{
		"same.txt":      "same",
		"src/edit.go":   "package a",
		"image.bin":     "\x00\x01",
		"big.log":       big,
		"gone/away.txt": "bye",
	})
	if err := copyTree(base, work); err != nil {
		t.Fatal(err)
	}
	if changes, err := diffTrees(base, work); err != nil || len(changes) != 0 {
		t.Fatalf("a fresh copy differs: %+v, %v", changes, err)
	}

	writeFiles(t, work, map[string]string{
		"src/edit.go": "package b",
		"image.bin":   "\x00\x02",
		"big.log":     big + "y",
		"new/file.md": "hi",
	})
	if err := os.RemoveAll(filepath.Join(work, "gone")); err != nil {
		t.Fatal(err)
	}
	changes, err := diffTrees(base, work)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]change{}
	for _, c := range changes {
		got[c.Path] = c
	}
	if len(got) != 5 {
		t.Fatalf("changes %+v", changes)
	}
	if c := got["src/edit.go"]; c.Kind != "modified" || !c.Text || *c.Before != "package a" || *c.After != "package b" {
		t.Errorf("text edit %+v", c)
	}
	if c := got["image.bin"]; c.Kind != "modified" || c.Text || c.Before != nil || c.After != nil {
		t.Errorf("binary edit %+v", c)
	}
	if c := got["big.log"]; c.Kind != "modified" || c.Text {
		t.Errorf("oversized edit %+v", c)
	}
	if c := got["new/file.md"]; c.Kind != "added" || *c.After != "hi" {
		t.Errorf("addition %+v", c)
	}
	if c := got["gone/away.txt"]; c.Kind != "deleted" || *c.Before != "bye" {
		t.Errorf("deletion %+v", c)
	}
}
