package prompt_test

import (
	"errors"
	"slices"
	"testing"
	"testing/fstest"

	"prompt"
)

func load(t *testing.T, files map[string]string) *prompt.Library {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, text := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(text)}
	}
	lib, err := prompt.Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func TestLoadNamesFragmentsByPath(t *testing.T) {
	lib := load(t, map[string]string{
		"roles/reviewer.md": "You review code.",
		"rules/safety.md":   "Never delete files.",
		"top.md":            "Top level.",
		"notes.txt":         "not a fragment",
	})
	want := []string{"roles/reviewer", "rules/safety", "top"}
	if got := lib.Names(); !slices.Equal(got, want) {
		t.Fatalf("names %v, want %v", got, want)
	}
}

func TestComposeJoinsInOrder(t *testing.T) {
	lib := load(t, map[string]string{
		"a.md": "\n  First.\n\n",
		"b.md": "Second\nline two.",
	})
	got, err := lib.Compose("b", "a")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Second\nline two.\n\nFirst."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got, err := lib.Compose(); err != nil || got != "" {
		t.Fatalf("empty compose: %q, %v", got, err)
	}
}

func TestComposeUnknownFragment(t *testing.T) {
	lib := load(t, map[string]string{"a.md": "A"})
	if _, err := lib.Compose("a", "missing"); !errors.Is(err, prompt.ErrNotFound) {
		t.Fatalf("err %v, want ErrNotFound", err)
	}
}

func TestLoadRejectsEmptyFragment(t *testing.T) {
	fsys := fstest.MapFS{"blank.md": &fstest.MapFile{Data: []byte(" \n\t")}}
	if _, err := prompt.Load(fsys); err == nil {
		t.Fatal("empty fragment accepted")
	}
}
