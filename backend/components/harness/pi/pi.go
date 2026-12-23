// Package pi is a harness that runs each request as one non-interactive pi
// coding-agent session (`pi -p --mode json`). Each run gets a private config
// directory in its environment's scratch space, so the user's own pi
// configuration is never read or written; a kept conversation lives there
// too.
package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"harness"
	"harness/internal/excerpt"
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
	// Direct reaches BaseURL without the HTTP(S) proxy of the environment
	// (see harness.BypassProxy).
	Direct bool
	// MaxTokens caps the tokens of one model reply, thinking and tool calls
	// included. 0 leaves pi's default, 16384, which a reply writing a long
	// file in one tool call can exceed.
	MaxTokens int
}

var _ harness.Harness = Harness{}

const (
	provider = "harness_pi"
	keyEnv   = "HARNESS_PI_API_KEY"
)

// Run implements harness.Harness.
func (h Harness) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	if req.Env == nil {
		return harness.Response{}, harness.ErrNoEnv
	}
	if len(req.Tools) > 0 || req.ExclusiveTools {
		return harness.Response{}, fmt.Errorf("pi: %w", harness.ErrToolsUnsupported)
	}
	bin := h.Bin
	if bin == "" {
		bin = "pi"
	}
	models, err := h.models()
	if err != nil {
		return harness.Response{}, err
	}
	if err := req.Env.WriteFile("pi/models.json", models); err != nil {
		return harness.Response{}, err
	}
	args := []string{
		"-p",
		"--mode", "json",
		"--provider", provider,
		"--model", h.Model,
		"--offline",
		"--no-extensions",
		"--no-skills",
		"--no-prompt-templates",
		"--no-themes",
		"--no-context-files",
	}
	switch req.Conversation {
	case harness.Discard:
		args = append(args, "--no-session")
	case harness.Keep:
		args = append(args, "--session-dir", req.Env.Path("pi/sessions"))
	case harness.Continue:
		// The directory holds this conversation alone, so the most recent
		// session in it is the one --continue picks up.
		args = append(args, "--session-dir", req.Env.Path("pi/sessions"), "--continue")
	}
	if req.SystemPrompt != "" {
		// pi reads the contents when the argument is a file path; a file keeps
		// multi-line text intact through the Windows .cmd shim.
		if err := req.Env.WriteFile("pi/system-prompt.md", []byte(req.SystemPrompt)); err != nil {
			return harness.Response{}, err
		}
		args = append(args, "--append-system-prompt", req.Env.Path("pi/system-prompt.md"))
	}

	vars := map[string]string{
		"PI_CODING_AGENT_DIR": req.Env.Path("pi"),
		"PI_TELEMETRY":        "0",
		keyEnv:                h.APIKey,
	}
	if h.Direct {
		if err := harness.BypassProxy(vars, h.BaseURL); err != nil {
			return harness.Response{}, err
		}
	}
	stdout, err := req.Env.Run(ctx, bin, args, vars, req.Input, func(line []byte) { report(req, line) })
	if err != nil {
		return harness.Response{}, err
	}
	return finalReply(stdout)
}

// models renders models.json, declaring the endpoint as a custom provider. The
// key is referenced by environment variable name, so it never touches the
// disk.
func (h Harness) models() ([]byte, error) {
	api := h.API
	if api == "" {
		api = "openai-completions"
	}
	model := map[string]any{"id": h.Model}
	if h.MaxTokens > 0 {
		model["maxTokens"] = h.MaxTokens
	}
	return json.Marshal(map[string]any{
		"providers": map[string]any{
			provider: map[string]any{
				"baseUrl": h.BaseURL,
				"api":     api,
				"apiKey":  keyEnv,
				"models":  []map[string]any{model},
			},
		},
	})
}

// report reports one line of the `--mode json` stream as it comes: the text
// and the tool calls of each assistant message, and the result of each tool
// call as its execution ends.
func report(req harness.Request, line []byte) {
	var ev event
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch {
	case ev.Type == "message_end" && ev.Message.Role == "assistant":
		if text := ev.text(); text != "" {
			req.Emit(harness.EventText, []byte(text))
		}
		for _, c := range ev.Message.Content {
			if c.Type == "toolCall" {
				req.EmitToolCall(harness.ToolCall{ID: c.ID, Name: c.Name, Input: c.Arguments})
			}
		}
	case ev.Type == "tool_execution_end":
		var output strings.Builder
		for _, c := range ev.Result.Content {
			if c.Type == "text" {
				output.WriteString(c.Text)
			}
		}
		req.EmitToolResult(harness.ToolResult{ID: ev.ToolCallID, Name: ev.ToolName, Output: output.String(), Error: ev.IsError})
	}
}

// event is the part of a `--mode json` line this harness reads.
type event struct {
	Type    string `json:"type"`
	Message struct {
		Role    string    `json:"role"`
		Content []content `json:"content"`
		// StopReason and ErrorMessage say how an assistant message ended.
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
	} `json:"message"`
	// A tool_execution_end event names the call and holds its result.
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Result     struct {
		Content []content `json:"content"`
	} `json:"result"`
	IsError bool `json:"isError"`
}

// content is a part of a message or of a tool's result: text, or in an
// assistant message also a tool call.
type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
	// A toolCall part names the call and holds its arguments.
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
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
		return harness.Response{}, fmt.Errorf("pi: no assistant reply: %s", excerpt.Tail(stream, 500))
	}
	switch last.Message.StopReason {
	case "error", "aborted":
		return harness.Response{}, errors.New("pi: " + last.Message.StopReason + ": " + last.Message.ErrorMessage)
	case "length":
		// A reply cut off at the model's output limit is not the agent's
		// answer, and asking the same again cuts it off the same way.
		return harness.Response{}, fmt.Errorf("pi: the reply was cut off at the model's output limit: %w", harness.ErrPermanent)
	}
	return harness.Response{Output: []byte(last.text())}, nil
}

// text returns the text parts of the event's message.
func (ev event) text() string {
	var text strings.Builder
	for _, c := range ev.Message.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return strings.TrimSpace(text.String())
}
