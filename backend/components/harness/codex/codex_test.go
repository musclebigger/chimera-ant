package codex

import (
	"strings"
	"testing"
)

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
