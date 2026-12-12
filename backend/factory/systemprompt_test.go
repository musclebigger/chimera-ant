package factory_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"factory"
	"harness"
	"prompt"
)

func library(t *testing.T, files map[string]string) *prompt.Library {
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

// showPrompt replies with the system prompt it was given.
var showPrompt = fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
	return harness.Response{Output: []byte(req.SystemPrompt)}, nil
})

func TestSystemPromptBoundToInstance(t *testing.T) {
	reg := harness.NewRegistry()
	for _, name := range []string{"writer", "checker", "plain"} {
		register(t, reg, name, showPrompt)
	}
	u := build(t, factory.Assembly{
		Harnesses: reg,
		Prompts: library(t, map[string]string{
			"roles/writer.md": "You write.",
			"rules/short.md":  "Be brief.",
		}),
		Bind: map[string][]string{
			"writer":  {"roles/writer", "rules/short"},
			"checker": {"rules/short"},
		},
	})
	// The bound prompt comes first, then the collaboration guide.
	for name, want := range map[string]string{
		"writer":  "You write.\n\nBe brief.\n\n# Collaboration\n",
		"checker": "Be brief.\n\n# Collaboration\n",
		"plain":   "# Collaboration\n",
	} {
		if got := output(t, u, name); !strings.HasPrefix(got, want) {
			t.Errorf("%s got system prompt %q, want it to start with %q", name, got, want)
		}
	}
}

func TestBindingToMissingFragmentFailsBuild(t *testing.T) {
	_, err := factory.Build(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Prompts:   library(t, map[string]string{"a.md": "A"}),
		Bind:      map[string][]string{"x": {"a", "missing"}},
	})
	if !errors.Is(err, prompt.ErrNotFound) {
		t.Fatalf("err %v, want prompt.ErrNotFound", err)
	}
}

func TestBindingWithoutLibraryFailsBuild(t *testing.T) {
	_, err := factory.Build(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Bind:      map[string][]string{"x": {"a"}},
	})
	if err == nil {
		t.Fatal("bindings without a prompt library accepted")
	}
}
