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

func TestPiMaxTokens(t *testing.T) {
	pk := builtinKinds()["pi"]
	if h := pk.build(credential{}, "m", map[string]string{"max_tokens": "65536"}).(pi.Harness); h.MaxTokens != 65536 {
		t.Errorf("max_tokens 65536 built %+v", h)
	}
	for value, ok := range map[string]bool{"65536": true, "0": false, "-1": false, "lots": false} {
		if err := pk.check("max_tokens", value); (err == nil) != ok {
			t.Errorf("max_tokens %q: %v", value, err)
		}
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
