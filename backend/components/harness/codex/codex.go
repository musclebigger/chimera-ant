// Package codex is a harness that runs each request as one non-interactive
// Codex session (`codex exec`) against an OpenAI-compatible endpoint. Each run
// gets a private CODEX_HOME in its environment's scratch space, so the user's
// own Codex configuration is never read or written.
package codex

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"harness"
)

// Harness runs Codex. The request Input is the prompt; the response Output is
// the agent's last message.
type Harness struct {
	Bin     string // executable; default "codex"
	BaseURL string
	Model   string
	APIKey  string
	WireAPI string // "responses" (default) or "chat"
	// Sandbox is Codex's own sandbox mode: "read-only" (default),
	// "workspace-write" or "danger-full-access".
	Sandbox string
}

var _ harness.Harness = Harness{}

const (
	provider = "harness_codex"
	keyEnv   = "HARNESS_CODEX_API_KEY"
)

// Run implements harness.Harness.
func (h Harness) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	if req.Env == nil {
		return harness.Response{}, harness.ErrNoEnv
	}
	bin, sandbox := h.Bin, h.Sandbox
	if bin == "" {
		bin = "codex"
	}
	if sandbox == "" {
		sandbox = "read-only"
	}
	if err := req.Env.WriteFile("codex/config.toml", h.config(req.SystemPrompt)); err != nil {
		return harness.Response{}, err
	}

	args := []string{
		"exec",
		"--skip-git-repo-check",
		"--ephemeral",
		"--sandbox", sandbox,
		"--color", "never",
		"-m", h.Model,
		"-o", req.Env.Path("codex/last-message.txt"),
	}
	for _, d := range req.Dirs {
		// Codex's sandbox lets the agent read anywhere but write only in the
		// working directory and the directories added here.
		if d.Write {
			args = append(args, "--add-dir", d.Path)
		}
	}
	_, err := req.Env.Run(ctx, bin, append(args, "-"), map[string]string{
		"CODEX_HOME": req.Env.Path("codex"),
		keyEnv:       h.APIKey,
	}, req.Input, func(line []byte) {
		// codex exec writes the agent's messages to stdout and its progress
		// log to stderr.
		if len(bytes.TrimSpace(line)) > 0 {
			req.Emit(harness.EventText, line)
		}
	})
	if err != nil {
		return harness.Response{}, err
	}

	msg, err := req.Env.ReadFile("codex/last-message.txt")
	if err != nil {
		return harness.Response{}, err
	}
	return harness.Response{Output: bytes.TrimSpace(msg)}, nil
}

// config renders the run's config.toml: the endpoint as a custom provider, and
// the system prompt as developer instructions, which Codex adds on top of its
// built-in instructions. The key is referenced by environment variable name,
// so it never touches the disk.
func (h Harness) config(systemPrompt string) []byte {
	wire := h.WireAPI
	if wire == "" {
		wire = "responses"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "model_provider = %s\n", tomlString(provider))
	if systemPrompt != "" {
		fmt.Fprintf(&b, "developer_instructions = %s\n", tomlString(systemPrompt))
	}
	fmt.Fprintf(&b, "\n[model_providers.%s]\n", provider)
	fmt.Fprintf(&b, "name = %s\n", tomlString(provider))
	fmt.Fprintf(&b, "base_url = %s\n", tomlString(h.BaseURL))
	fmt.Fprintf(&b, "env_key = %s\n", tomlString(keyEnv))
	fmt.Fprintf(&b, "wire_api = %s\n", tomlString(wire))
	return []byte(b.String())
}

// tomlString quotes s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
