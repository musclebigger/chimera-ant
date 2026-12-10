// Package codex is a harness that runs each request as one non-interactive
// Codex session (`codex exec`) against an OpenAI-compatible endpoint,
// ignoring the user's own Codex configuration.
package codex

import (
	"bytes"
	"context"
	"os"
	"path/filepath"

	"harness"
	"harness/internal/cli"
)

// Harness runs Codex. The request Input is the prompt; the response Output is
// the agent's last message.
type Harness struct {
	Bin     string // executable; default "codex"
	BaseURL string
	Model   string
	APIKey  string
	WireAPI string // "responses" (default) or "chat"
	Dir     string // working directory of the session
}

var _ harness.Harness = Harness{}

const (
	provider = "harness_codex"
	keyEnv   = "HARNESS_CODEX_API_KEY"
)

// Run implements harness.Harness.
func (h Harness) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	bin, wire := h.Bin, h.WireAPI
	if bin == "" {
		bin = "codex"
	}
	if wire == "" {
		wire = "responses"
	}
	outDir, err := os.MkdirTemp("", "codex-")
	if err != nil {
		return harness.Response{}, err
	}
	defer os.RemoveAll(outDir)
	lastMessage := filepath.Join(outDir, "last-message.txt")

	// -c values stay unquoted: codex takes a value that is not valid TOML
	// literally, and bare values survive the Windows .cmd shim.
	p := "model_providers." + provider + "."
	stdout, err := cli.Command{
		Bin: bin,
		Args: []string{
			"exec",
			"--skip-git-repo-check",
			"--ephemeral",
			"--ignore-user-config",
			"--sandbox", "read-only",
			"--color", "never",
			"-m", h.Model,
			"-c", "model_provider=" + provider,
			"-c", p + "name=" + provider,
			"-c", p + "base_url=" + h.BaseURL,
			"-c", p + "env_key=" + keyEnv,
			"-c", p + "wire_api=" + wire,
			"-o", lastMessage,
			"-",
		},
		Env:   map[string]string{keyEnv: h.APIKey},
		Stdin: req.Input,
		Dir:   h.Dir,
	}.Run(ctx)
	req.Emit("stdout", stdout)
	if err != nil {
		return harness.Response{}, err
	}

	msg, err := os.ReadFile(lastMessage)
	if err != nil {
		return harness.Response{}, err
	}
	return harness.Response{Output: bytes.TrimSpace(msg)}, nil
}
