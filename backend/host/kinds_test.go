package main

import (
	"path/filepath"
	"testing"

	"harness/claudecode"
	"harness/codex"
	"harness/pi"
)

func TestKindsTakeTheCredential(t *testing.T) {
	c := credential{BaseURL: "https://ark.example.com", APIKey: "k", Direct: true}
	kinds := builtinKinds()
	if h := kinds["claude-code"].build(c, "m", nil).(claudecode.Harness); h.BaseURL != c.BaseURL || h.APIKey != "k" || !h.Direct {
		t.Errorf("claude-code: %+v", h)
	}
	if h := kinds["codex"].build(c, "m", nil).(codex.Harness); h.BaseURL != c.BaseURL || h.APIKey != "k" || !h.Direct {
		t.Errorf("codex: %+v", h)
	}
	if h := kinds["pi"].build(c, "m", nil).(pi.Harness); h.BaseURL != c.BaseURL || h.APIKey != "k" || !h.Direct {
		t.Errorf("pi: %+v", h)
	}
}

func TestCredentialsReadDirect(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"credentials.json": `{"ark": {"base_url": "https://ark.example.com", "api_key": "k", "direct": true}, "other": {"base_url": "x", "api_key": "y"}}`,
	})
	creds, err := loadCredentials(filepath.Join(dir, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !creds["ark"].Direct || creds["other"].Direct {
		t.Fatalf("credentials %+v", creds)
	}
}
