package codex

import (
	"context"
	"slices"
	"strings"
	"testing"

	"harness"
	"harness/internal/envtest"
)

func TestWritableDirsAreAdded(t *testing.T) {
	env := &envtest.Env{Files: map[string][]byte{"codex/last-message.txt": []byte("ok")}}
	_, err := Harness{Model: "m", Sandbox: "workspace-write"}.Run(context.Background(), harness.Request{
		Env:  env,
		Dirs: []harness.Dir{{Path: "/wh/mine", Write: true}, {Path: "/wh/theirs"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	args := env.Calls[0].Args
	// Codex reads anywhere; only the writable directory needs adding.
	if got, want := envtest.Values(args, "--add-dir"), []string{"/wh/mine"}; !slices.Equal(got, want) {
		t.Fatalf("--add-dir %q, want %q", got, want)
	}
	if args[len(args)-1] != "-" {
		t.Fatalf("args %q: the prompt must still come from stdin", args)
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
	if strings.Contains(string(h.config("")), "developer_instructions") {
		t.Fatal("empty system prompt must not set developer_instructions")
	}
	if !strings.Contains(string(h.config("be brief")), `developer_instructions = "be brief"`) {
		t.Fatal("system prompt missing from config")
	}
}
