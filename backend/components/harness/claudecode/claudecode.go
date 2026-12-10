// Package claudecode is a harness that runs each request as one
// non-interactive Claude Code session (`claude -p`) against an
// Anthropic-compatible endpoint.
package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"harness"
	"harness/internal/excerpt"
)

// Harness runs Claude Code. The request Input is the prompt; the response
// Output is the final reply text.
type Harness struct {
	Bin     string // executable; default "claude"
	BaseURL string // ANTHROPIC_BASE_URL
	Model   string
	APIKey  string // ANTHROPIC_API_KEY
}

var _ harness.Harness = Harness{}

// result is the part of `claude -p --output-format json` this harness reads.
type result struct {
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

// Run implements harness.Harness.
func (h Harness) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	if req.Env == nil {
		return harness.Response{}, harness.ErrNoEnv
	}
	bin := h.Bin
	if bin == "" {
		bin = "claude"
	}
	args := []string{
		"-p",
		"--bare",
		"--no-session-persistence",
		"--output-format", "json",
		"--model", h.Model,
	}
	if req.SystemPrompt != "" {
		// Passed as a file: multi-line text does not survive the Windows .cmd
		// shim as an argument.
		if err := req.Env.WriteFile("system-prompt.md", []byte(req.SystemPrompt)); err != nil {
			return harness.Response{}, err
		}
		args = append(args, "--append-system-prompt-file", req.Env.Path("system-prompt.md"))
	}
	stdout, err := req.Env.Run(ctx, bin, args, map[string]string{
		"ANTHROPIC_BASE_URL": h.BaseURL,
		"ANTHROPIC_API_KEY":  h.APIKey,
	}, req.Input)
	req.Emit("stdout", stdout)
	if err != nil {
		return harness.Response{}, err
	}

	var res result
	if err := json.Unmarshal(stdout, &res); err != nil {
		return harness.Response{}, fmt.Errorf("claudecode: decode result: %w: %s", err, excerpt.Tail(stdout, 500))
	}
	if res.IsError {
		return harness.Response{}, errors.New("claudecode: " + res.Result)
	}
	return harness.Response{Output: []byte(res.Result)}, nil
}
