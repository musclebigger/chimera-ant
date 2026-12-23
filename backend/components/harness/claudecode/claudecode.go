// Package claudecode is a harness that runs each request as one
// non-interactive Claude Code session (`claude -p`) against an
// Anthropic-compatible endpoint. A kept conversation lives in a Claude Code
// configuration directory of its own in the run's scratch space, so the
// user's own configuration and sessions are never read or written.
package claudecode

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

// Harness runs Claude Code. The request Input is the prompt; the response
// Output is the final reply text.
type Harness struct {
	Bin     string // executable; default "claude"
	BaseURL string // ANTHROPIC_BASE_URL
	Model   string
	APIKey  string // ANTHROPIC_API_KEY
	// Direct reaches BaseURL without the HTTP(S) proxy of the environment
	// (see harness.BypassProxy).
	Direct bool
}

var _ harness.Harness = Harness{}

// result is the part of a `claude -p --output-format stream-json` event this
// harness reads. The run emits one event per line; the final reply is the event
// whose type is "result".
type result struct {
	Type    string `json:"type"`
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
		// stream-json emits one JSON event per line as the session runs, so the
		// run is observable live; --verbose is required with it under --print.
		"--output-format", "stream-json",
		"--verbose",
		"--model", h.Model,
	}
	vars := map[string]string{
		"ANTHROPIC_BASE_URL": h.BaseURL,
		"ANTHROPIC_API_KEY":  h.APIKey,
	}
	if req.Conversation == harness.Discard {
		args = append(args, "--no-session-persistence")
	} else {
		// The directory holds this conversation alone, so the most recent
		// conversation in it is the one --continue picks up.
		vars["CLAUDE_CONFIG_DIR"] = req.Env.Path("claude")
		if req.Conversation == harness.Continue {
			args = append(args, "--continue")
		}
	}
	if len(req.Tools) > 0 {
		config, allowed, err := mcpConfig(req.Tools)
		if err != nil {
			return harness.Response{}, err
		}
		if err := req.Env.WriteFile("mcp.json", config); err != nil {
			return harness.Response{}, err
		}
		// Only these servers, and every tool of each; the agent's own tools
		// keep their usual permissions.
		args = append(args, "--mcp-config", req.Env.Path("mcp.json"), "--strict-mcp-config", "--allowedTools", strings.Join(allowed, ","))
	}
	if req.ExclusiveTools {
		// No built-in tool at all: only the servers above.
		args = append(args, "--tools", "")
	}
	for _, d := range req.Dirs {
		// Claude Code's file tools stay inside the working directory and the
		// directories added here.
		args = append(args, "--add-dir", d.Path)
	}
	if req.SystemPrompt != "" {
		// Passed as a file: multi-line text does not survive the Windows .cmd
		// shim as an argument.
		if err := req.Env.WriteFile("system-prompt.md", []byte(req.SystemPrompt)); err != nil {
			return harness.Response{}, err
		}
		args = append(args, "--append-system-prompt-file", req.Env.Path("system-prompt.md"))
	}
	if h.Direct {
		if err := harness.BypassProxy(vars, h.BaseURL); err != nil {
			return harness.Response{}, err
		}
		// Besides BaseURL, Claude Code reaches api.anthropic.com, through the
		// proxy, for what a run does not need (telemetry, update checks).
		vars["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = "1"
	}
	stdout, err := req.Env.Run(ctx, bin, args, vars, req.Input, reporter(req))
	if err != nil {
		return harness.Response{}, err
	}
	return finalResult(stdout)
}

// mcpConfig returns the --mcp-config file that starts tools, and the names
// that allow every tool of each server.
func mcpConfig(tools []harness.Tool) ([]byte, []string, error) {
	type server struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env,omitempty"`
	}
	servers := map[string]server{}
	var allowed []string
	for _, t := range tools {
		if !harness.ValidToolName(t.Name) {
			return nil, nil, fmt.Errorf("claudecode: %w: tool server name %q", harness.ErrPermanent, t.Name)
		}
		if _, ok := servers[t.Name]; ok {
			return nil, nil, fmt.Errorf("claudecode: %w: two tool servers named %q", harness.ErrPermanent, t.Name)
		}
		servers[t.Name] = server{Type: "stdio", Command: t.Command, Args: append([]string{}, t.Args...), Env: t.Env}
		allowed = append(allowed, "mcp__"+t.Name)
	}
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	return data, allowed, err
}

// reporter returns what reports each line of the stream-json output as it
// comes: the text and the tool calls of each "assistant" event, the tool
// results a "user" event brings back, named after their calls, and the tokens
// the "result" event tells the run used.
func reporter(req harness.Request) func(line []byte) {
	names := map[string]string{} // tool call ID -> tool name
	return func(line []byte) {
		var ev struct {
			Type string `json:"type"`
			// A result event tells the tokens the whole run used.
			Usage *struct {
				InputTokens         int64 `json:"input_tokens"`
				OutputTokens        int64 `json:"output_tokens"`
				CacheReadTokens     int64 `json:"cache_read_input_tokens"`
				CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
			Message struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
					// A tool_use part names the call and holds its input.
					ID    string          `json:"id"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
					// A tool_result part answers the call it names.
					ToolUseID string          `json:"tool_use_id"`
					Content   json.RawMessage `json:"content"`
					IsError   bool            `json:"is_error"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		switch ev.Type {
		case "assistant":
			var text strings.Builder
			for _, c := range ev.Message.Content {
				if c.Type == "text" {
					text.WriteString(c.Text)
				}
			}
			if t := strings.TrimSpace(text.String()); t != "" {
				req.Emit(harness.EventText, []byte(t))
			}
			for _, c := range ev.Message.Content {
				if c.Type == "tool_use" {
					names[c.ID] = c.Name
					req.EmitToolCall(harness.ToolCall{ID: c.ID, Name: c.Name, Input: c.Input})
				}
			}
		case "result":
			if u := ev.Usage; u != nil {
				req.EmitUsage(harness.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
					CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheCreationTokens})
			}
		case "user":
			for _, c := range ev.Message.Content {
				if c.Type == "tool_result" {
					req.EmitToolResult(harness.ToolResult{
						ID: c.ToolUseID, Name: names[c.ToolUseID], Output: resultText(c.Content), Error: c.IsError,
					})
				}
			}
		}
	}
}

// resultText returns the text of a tool_result's content: a string, or a list
// of parts whose text parts are joined.
func resultText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(content, &parts)
	var text strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			text.WriteString(p.Text)
		}
	}
	return text.String()
}

// finalResult extracts the reply from the last "result" event in the
// stream-json output, or the error that event reports.
func finalResult(stream []byte) (harness.Response, error) {
	var res *result
	sc := bufio.NewScanner(bytes.NewReader(stream))
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var ev result
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "result" {
			continue
		}
		r := ev
		res = &r
	}
	if err := sc.Err(); err != nil {
		return harness.Response{}, fmt.Errorf("claudecode: read events: %w", err)
	}
	if res == nil {
		return harness.Response{}, fmt.Errorf("claudecode: no result event: %s", excerpt.Tail(stream, 500))
	}
	if res.IsError {
		return harness.Response{}, errors.New("claudecode: " + res.Result)
	}
	return harness.Response{Output: []byte(res.Result)}, nil
}
