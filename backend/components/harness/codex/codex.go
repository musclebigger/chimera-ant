// Package codex is a harness that runs each request as one non-interactive
// Codex session (`codex exec`) against an OpenAI-compatible endpoint. Each run
// gets a private CODEX_HOME in its environment's scratch space, so the user's
// own Codex configuration is never read or written; a kept conversation lives
// there too.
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
	// Direct reaches BaseURL without the HTTP(S) proxy of the environment
	// (see harness.BypassProxy).
	Direct bool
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
	if len(req.Tools) > 0 || req.ExclusiveTools {
		return harness.Response{}, fmt.Errorf("codex: %w", harness.ErrToolsUnsupported)
	}
	bin, sandbox := h.Bin, h.Sandbox
	if bin == "" {
		bin = "codex"
	}
	if sandbox == "" {
		sandbox = "read-only"
	}
	// Codex's sandbox lets the agent read anywhere but write only in the
	// working directory and the writable roots.
	var writable []string
	for _, d := range req.Dirs {
		if d.Write {
			writable = append(writable, d.Path)
		}
	}
	if err := req.Env.WriteFile("codex/config.toml", h.config(sandbox, writable, req.SystemPrompt)); err != nil {
		return harness.Response{}, err
	}

	// `codex exec resume` takes neither the sandbox nor added directories as
	// flags, so both are in the config, which every run reads.
	args := []string{"exec"}
	switch req.Conversation {
	case harness.Discard:
		args = append(args, "--ephemeral", "--color", "never")
	case harness.Keep:
		args = append(args, "--color", "never")
	case harness.Continue:
		// CODEX_HOME holds this conversation alone, so the most recent
		// session in it is the one to resume.
		args = append(args, "resume", "--last")
	}
	args = append(args,
		"--skip-git-repo-check",
		"-m", h.Model,
		"-o", req.Env.Path("codex/last-message.txt"),
		"-",
	)
	vars := map[string]string{
		"CODEX_HOME": req.Env.Path("codex"),
		keyEnv:       h.APIKey,
	}
	if h.Direct {
		if err := harness.BypassProxy(vars, h.BaseURL); err != nil {
			return harness.Response{}, err
		}
	}
	_, err := req.Env.Run(ctx, bin, args, vars, req.Input, func(line []byte) {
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

// config renders the run's config.toml: the sandbox with the directories it
// may write besides the working directory, the endpoint as a custom provider,
// and the system prompt as developer instructions, which Codex adds on top of
// its built-in instructions. The key is referenced by environment variable
// name, so it never touches the disk.
func (h Harness) config(sandbox string, writable []string, systemPrompt string) []byte {
	wire := h.WireAPI
	if wire == "" {
		wire = "responses"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "model_provider = %s\n", tomlString(provider))
	fmt.Fprintf(&b, "sandbox_mode = %s\n", tomlString(sandbox))
	if systemPrompt != "" {
		fmt.Fprintf(&b, "developer_instructions = %s\n", tomlString(systemPrompt))
	}
	if len(writable) > 0 {
		quoted := make([]string, len(writable))
		for i, dir := range writable {
			quoted[i] = tomlString(dir)
		}
		fmt.Fprintf(&b, "\n[sandbox_workspace_write]\nwritable_roots = [%s]\n", strings.Join(quoted, ", "))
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
