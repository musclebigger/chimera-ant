// Package pi is a harness that runs each request as one non-interactive pi
// coding-agent session (`pi -p --mode json`). Each run gets a fresh, private
// config directory, so the user's own pi configuration is never read or
// written.
package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"harness"
	"harness/internal/cli"
)

// Harness runs pi. The request Input is the prompt; the response Output is the
// text of the agent's final reply.
type Harness struct {
	Bin     string // executable; default "pi"
	BaseURL string
	Model   string
	APIKey  string
	// API is the wire protocol of the endpoint: "openai-completions"
	// (default), "openai-responses", "anthropic-messages" or
	// "google-generative-ai".
	API string
	Dir string // working directory of the session
}

var _ harness.Harness = Harness{}

const (
	provider = "harness_pi"
	keyEnv   = "HARNESS_PI_API_KEY"
)

// Run implements harness.Harness.
func (h Harness) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	bin := h.Bin
	if bin == "" {
		bin = "pi"
	}
	configDir, err := os.MkdirTemp("", "pi-")
	if err != nil {
		return harness.Response{}, err
	}
	defer os.RemoveAll(configDir)
	if err := h.writeModels(configDir); err != nil {
		return harness.Response{}, err
	}

	stdout, err := cli.Command{
		Bin: bin,
		Args: []string{
			"-p",
			"--mode", "json",
			"--provider", provider,
			"--model", h.Model,
			"--no-session",
			"--offline",
			"--no-extensions",
			"--no-skills",
			"--no-prompt-templates",
			"--no-themes",
			"--no-context-files",
		},
		Env: map[string]string{
			"PI_CODING_AGENT_DIR": configDir,
			"PI_TELEMETRY":        "0",
			keyEnv:                h.APIKey,
		},
		Stdin: req.Input,
		Dir:   h.Dir,
	}.Run(ctx)
	req.Emit("stdout", stdout)
	if err != nil {
		return harness.Response{}, err
	}
	return finalReply(stdout)
}

// writeModels declares the endpoint as a custom provider. The key is referenced
// by environment variable name, so it never touches the disk.
func (h Harness) writeModels(dir string) error {
	api := h.API
	if api == "" {
		api = "openai-completions"
	}
	models, err := json.Marshal(map[string]any{
		"providers": map[string]any{
			provider: map[string]any{
				"baseUrl": h.BaseURL,
				"api":     api,
				"apiKey":  keyEnv,
				"models":  []map[string]string{{"id": h.Model}},
			},
		},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "models.json"), models, 0o600)
}

// event is the part of a `--mode json` line this harness reads.
type event struct {
	Type    string `json:"type"`
	Message struct {
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
	} `json:"message"`
}

// finalReply extracts the text of the last assistant message from the event
// stream, or the error that message ended with.
func finalReply(stream []byte) (harness.Response, error) {
	var last *event
	sc := bufio.NewScanner(bytes.NewReader(stream))
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var ev event
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.Type == "message_end" && ev.Message.Role == "assistant" {
			last = &ev
		}
	}
	if err := sc.Err(); err != nil {
		return harness.Response{}, fmt.Errorf("pi: read events: %w", err)
	}
	if last == nil {
		return harness.Response{}, fmt.Errorf("pi: no assistant reply: %s", cli.Tail(stream, 500))
	}
	switch last.Message.StopReason {
	case "error", "aborted":
		return harness.Response{}, errors.New("pi: " + last.Message.StopReason + ": " + last.Message.ErrorMessage)
	}
	var text strings.Builder
	for _, c := range last.Message.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return harness.Response{Output: []byte(strings.TrimSpace(text.String()))}, nil
}
