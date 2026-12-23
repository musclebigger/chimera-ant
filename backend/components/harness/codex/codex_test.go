package codex

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"harness"
	"harness/internal/envtest"
)

func TestWritableDirsAreWritableRoots(t *testing.T) {
	env := &envtest.Env{Files: map[string][]byte{"codex/last-message.txt": []byte("ok")}}
	_, err := Harness{Model: "m", Sandbox: "workspace-write"}.Run(context.Background(), harness.Request{
		Env:  env,
		Dirs: []harness.Dir{{Path: `C:\wh\mine`, Write: true}, {Path: `C:\wh\theirs`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	config := string(env.Files["codex/config.toml"])
	// Codex reads anywhere; only the writable directory needs adding.
	for _, want := range []string{
		`sandbox_mode = "workspace-write"`,
		"[sandbox_workspace_write]\nwritable_roots = [\"C:\\\\wh\\\\mine\"]\n",
	} {
		if !strings.Contains(config, want) {
			t.Errorf("config lacks %q:\n%s", want, config)
		}
	}
	if strings.Contains(config, "theirs") {
		t.Errorf("a read-only directory became writable:\n%s", config)
	}
}

func TestConversation(t *testing.T) {
	for _, tc := range []struct {
		conv harness.Conversation
		want []string // the arguments before the shared ones
	}{
		{harness.Discard, []string{"exec", "--ephemeral", "--color", "never"}},
		{harness.Keep, []string{"exec", "--color", "never"}},
		{harness.Continue, []string{"exec", "resume", "--last"}},
	} {
		env := &envtest.Env{Files: map[string][]byte{"codex/last-message.txt": []byte("ok")}}
		if _, err := (Harness{Model: "m"}).Run(context.Background(), harness.Request{Env: env, Conversation: tc.conv}); err != nil {
			t.Fatal(err)
		}
		call := env.Calls[0]
		want := slices.Concat(tc.want, []string{"--skip-git-repo-check", "-m", "m", "-o", env.Path("codex/last-message.txt"), "-"})
		if !slices.Equal(call.Args, want) {
			t.Errorf("conversation %d: args %q, want %q", tc.conv, call.Args, want)
		}
		if call.Vars["CODEX_HOME"] != env.Path("codex") {
			t.Errorf("conversation %d: CODEX_HOME = %q", tc.conv, call.Vars["CODEX_HOME"])
		}
	}
}

func TestTOMLString(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:           `"plain"`,
		`say "hi"`:        `"say \"hi\""`,
		`C:\path`:         `"C:\\path"`,
		"line1\nline2\tx": `"line1\nline2\tx"`,
		"bell\x07del\x7f": `"bell\u0007del\u007F"`,
		"中文 ok":           `"中文 ok"`,
	} {
		if got := tomlString(in); got != want {
			t.Errorf("tomlString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestConfigOmitsEmptySystemPrompt(t *testing.T) {
	h := Harness{BaseURL: "https://example.test/v1"}
	if strings.Contains(string(h.config("read-only", nil, "")), "developer_instructions") {
		t.Fatal("empty system prompt must not set developer_instructions")
	}
	if !strings.Contains(string(h.config("read-only", nil, "be brief")), `developer_instructions = "be brief"`) {
		t.Fatal("system prompt missing from config")
	}
}

func TestDirectBypassesTheProxy(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	for _, direct := range []bool{false, true} {
		env := &envtest.Env{Files: map[string][]byte{"codex/last-message.txt": []byte("ok")}}
		if _, err := (Harness{Model: "m", BaseURL: "https://ark.example.com/api", Direct: direct}).Run(context.Background(), harness.Request{Env: env}); err != nil {
			t.Fatal(err)
		}
		got, set := env.Calls[0].Vars["NO_PROXY"]
		if direct != set || direct && got != "ark.example.com" {
			t.Errorf("direct %v: NO_PROXY %q (set: %v)", direct, got, set)
		}
	}
}

func TestToolsAreRefused(t *testing.T) {
	env := &envtest.Env{}
	_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{Env: env, Tools: []harness.Tool{{Name: "taskenv", Command: "x"}}})
	if !errors.Is(err, harness.ErrToolsUnsupported) || !errors.Is(err, harness.ErrPermanent) || len(env.Calls) != 0 {
		t.Fatalf("%v after %d calls: want ErrToolsUnsupported, permanent, before running", err, len(env.Calls))
	}
}

// TestExclusiveToolsAreRefused: the agent's own tools cannot be taken away, so
// a run asking for that fails before running rather than keep them.
func TestExclusiveToolsAreRefused(t *testing.T) {
	env := &envtest.Env{}
	_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{Env: env, ExclusiveTools: true})
	if !errors.Is(err, harness.ErrToolsUnsupported) || !errors.Is(err, harness.ErrPermanent) || len(env.Calls) != 0 {
		t.Fatalf("%v after %d calls: want ErrToolsUnsupported, permanent, before running", err, len(env.Calls))
	}
}
