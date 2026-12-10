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
	"harness/internal/cli"
)

// Harness runs Claude Code. The request Input is the prompt; the response
// Output is the final reply text.
type Harness struct {
	Bin     string // executable; default "claude"
	BaseURL string // ANTHROPIC_BASE_URL
	Model   string
	APIKey  string // ANTHROPIC_API_KEY
	Dir     string // working directory of the session
}

var _ harness.Harness = Harness{}

// result is the part of `claude -p --output-format json` this harness reads.
type result struct {
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

// Run implements harness.Harness.
func (h Harness) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	bin := h.Bin
	if bin == "" {
		bin = "claude"
	}
	stdout, err := cli.Command{
		Bin: bin,
		Args: []string{
			"-p",
			"--bare",
			"--no-session-persistence",
			"--output-format", "json",
			"--model", h.Model,
		},
		Env: map[string]string{
			"ANTHROPIC_BASE_URL": h.BaseURL,
			"ANTHROPIC_API_KEY":  h.APIKey,
		},
		Stdin: req.Input,
		Dir:   h.Dir,
	}.Run(ctx)
	req.Emit("stdout", stdout)
	if err != nil {
		return harness.Response{}, err
	}

	var res result
	if err := json.Unmarshal(stdout, &res); err != nil {
		return harness.Response{}, fmt.Errorf("claudecode: decode result: %w: %s", err, cli.Tail(stdout, 500))
	}
	if res.IsError {
		return harness.Response{}, errors.New("claudecode: " + res.Result)
	}
	return harness.Response{Output: []byte(res.Result)}, nil
}
