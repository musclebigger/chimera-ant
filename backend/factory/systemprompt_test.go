package factory_test

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"factory"
	"harness"
	"orchestrator"
	"permission"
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
	e := assemble(t, factory.Assembly{
		Workspace: fakeWorkspace{},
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
	for name, want := range map[string]string{
		"writer":  "You write.\n\nBe brief.",
		"checker": "Be brief.",
		"plain":   "",
	} {
		if got := string(runOn(t, e, name, orchestrator.Task{}).Output); got != want {
			t.Errorf("%s got system prompt %q, want %q", name, got, want)
		}
	}
}

func TestDelegatedWorkGetsItsInstancePrompt(t *testing.T) {
	reg := harness.NewRegistry()
	register(t, reg, "worker", showPrompt)
	register(t, reg, "boss", supervisor("worker"))
	e := assemble(t, factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: reg,
		Policies:  map[string]permission.Policy{"boss": {DelegateTo: []string{"worker"}}},
		Prompts: library(t, map[string]string{
			"boss.md":   "You delegate.",
			"worker.md": "You do the work.",
		}),
		Bind: map[string][]string{"boss": {"boss"}, "worker": {"worker"}},
	})
	if got := string(runOn(t, e, "boss", orchestrator.Task{}).Output); got != "You do the work." {
		t.Fatalf("delegated work saw system prompt %q, want the worker's", got)
	}
}

func TestBindingToMissingFragmentFailsNew(t *testing.T) {
	_, err := factory.New(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Prompts:   library(t, map[string]string{"a.md": "A"}),
		Bind:      map[string][]string{"x": {"a", "missing"}},
	})
	if !errors.Is(err, prompt.ErrNotFound) {
		t.Fatalf("err %v, want prompt.ErrNotFound", err)
	}
}

func TestBindingWithoutLibraryFailsNew(t *testing.T) {
	_, err := factory.New(factory.Assembly{
		Workspace: fakeWorkspace{},
		Harnesses: harness.NewRegistry(),
		Bind:      map[string][]string{"x": {"a"}},
	})
	if err == nil {
		t.Fatal("bindings without a prompt library accepted")
	}
}
