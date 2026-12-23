// Package harness defines the unified interface every agent harness
// implements, and a registry of ready-to-use harness instances.
//
// Concrete harnesses live in subpackages (claudecode, codex, ...), one per
// kind. This package knows nothing about how harnesses are scheduled, where
// their environment comes from, or how permissions are decided.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// Harness is the unified interface of an agent harness: it takes one request,
// does the work, and returns the result.
//
// Run must return promptly once ctx is done. An error means the run failed;
// wrapping ErrPermanent says retrying the same request cannot help.
type Harness interface {
	Run(ctx context.Context, req Request) (Response, error)
}

// Request is the input of one run.
type Request struct {
	// Input is the payload, for example a prompt.
	Input []byte
	// SystemPrompt is appended to the harness's built-in system prompt, which
	// is kept. Empty means nothing is appended.
	SystemPrompt string
	// Env is where the harness executes. Harnesses run their processes and
	// keep their files only through it. Required.
	Env Env
	// Dirs are directories outside the working directory that the run may
	// use, located as commands run by Env see them. A harness whose agent
	// confines itself to its working directory lets it reach them.
	Dirs []Dir
	// Tools are servers of tools the run may use besides the agent's own,
	// such as the query interface an external test task brings. A harness that
	// cannot give its agent tools fails a request that has some, permanently.
	Tools []Tool
	// ExclusiveTools gives the agent Tools alone, none of its own (running
	// commands, reading and writing files), for an agent meant to do only
	// what the tools let it. A harness that cannot take its agent's own
	// tools away fails such a request, permanently, rather than run with them.
	ExclusiveTools bool
	// Conversation says whether the run's conversation is kept for a later
	// run to continue. The zero value discards it.
	Conversation Conversation
	// Events receives progress events while the harness runs. Nil discards
	// them; harnesses report through Emit rather than calling it directly.
	Events func(Event)
}

// Conversation says what becomes of a run's conversation with the agent.
//
// A kept conversation lives in the run's scratch space. Continuing it takes
// an Env whose scratch space is the one the conversation was kept in, and the
// same working directory as the run that kept it.
type Conversation int

const (
	// Discard: the conversation ends with the run.
	Discard Conversation = iota
	// Keep: a new conversation, kept for a later run to continue.
	Keep
	// Continue: the kept conversation goes on with this run's input, and
	// stays kept.
	Continue
)

// ErrNoEnv is returned by a harness run without an Env. It is permanent.
var ErrNoEnv error = noEnv{}

type noEnv struct{}

func (noEnv) Error() string        { return "harness: request has no execution environment" }
func (noEnv) Is(target error) bool { return target == ErrPermanent }

// Env is the execution environment of one run.
type Env interface {
	// Run executes bin with args, with env added to the inherited environment
	// and stdin as its input, and returns its complete standard output. As the
	// command runs, each completed line of standard output is reported to
	// onLine with the trailing newline removed, letting a harness surface
	// progress before the command exits; onLine may be nil. Cancelling ctx
	// stops the command and everything it started.
	Run(ctx context.Context, bin string, args []string, env map[string]string, stdin []byte, onLine func(line []byte)) ([]byte, error)
	// Path returns the location of a private scratch file, named by a
	// slash-separated relative name, as commands run by Run see it.
	Path(name string) string
	// WriteFile writes a scratch file, creating parent directories.
	WriteFile(name string, data []byte) error
	// ReadFile reads a scratch file.
	ReadFile(name string) ([]byte, error)
}

// Dir is a directory outside the working directory that a run may use.
type Dir struct {
	Path  string
	Write bool // false: read only
}

// Tool is a server of tools speaking the Model Context Protocol over stdio,
// which the agent starts and may call every tool of. Command is located as
// commands run by Env see it; Env is added to the server's environment.
type Tool struct {
	Name    string // what the agent knows the server as; see ValidToolName
	Command string
	Args    []string
	Env     map[string]string
}

// ValidToolName reports whether name may name a Tool: one or more ASCII
// letters, digits, - and _, which every agent accepts in its tool names.
func ValidToolName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// ErrToolsUnsupported is wrapped by a harness that cannot give its agent the
// tools a request has. It is permanent.
var ErrToolsUnsupported error = toolsUnsupported{}

type toolsUnsupported struct{}

func (toolsUnsupported) Error() string        { return "harness: this agent cannot be given tools" }
func (toolsUnsupported) Is(target error) bool { return target == ErrPermanent }

// Kinds of the events harnesses report as a run goes on.
const (
	// EventText carries text the model wrote, such as one assistant
	// message.
	EventText = "text"
	// EventTool reports a tool the agent called, such as a shell command or
	// a file it wrote. Its data is the JSON of a ToolCall.
	EventTool = "tool"
	// EventToolResult reports what a tool call returned. Its data is the
	// JSON of a ToolResult.
	EventToolResult = "tool.result"
	// EventUsage reports the tokens a run used, once its agent tells them.
	// Its data is the JSON of a Usage.
	EventUsage = "usage"
)

// Usage is the tokens a run used.
type Usage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	// CacheReadTokens and CacheWriteTokens are input tokens read from and
	// written to the prompt cache, counted apart from InputTokens.
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
}

// Total is every token the run processed, input, cached input and output.
func (u Usage) Total() int64 {
	return u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

// ToolCall is a tool the agent called.
type ToolCall struct {
	// ID pairs the call with its result.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Input is the call's arguments as the agent gave them: JSON, as cut
	// from its output.
	Input json.RawMessage `json:"input,omitempty"`
}

// ToolResult is what a tool call returned.
type ToolResult struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Output string `json:"output"`
	// Error says the call failed; Output then says how.
	Error bool `json:"error,omitempty"`
	// Truncated is how many bytes of the output were left out, when it was
	// longer than MaxToolOutput.
	Truncated int `json:"truncated,omitempty"`
}

// MaxToolOutput caps how many bytes of a tool's output an EventToolResult
// carries: tools may return whole files.
const MaxToolOutput = 4000

// Emit reports a progress event, if anyone is listening.
func (r Request) Emit(kind string, data []byte) {
	if r.Events != nil {
		r.Events(Event{Kind: kind, Data: data})
	}
}

// EmitToolCall reports a tool call as an EventTool.
func (r Request) EmitToolCall(c ToolCall) {
	r.emitJSON(EventTool, c)
}

// EmitToolResult reports a tool call's result as an EventToolResult, its
// output cut to MaxToolOutput bytes.
func (r Request) EmitToolResult(res ToolResult) {
	if len(res.Output) > MaxToolOutput {
		cut := MaxToolOutput
		for cut > 0 && !utf8.RuneStart(res.Output[cut]) {
			cut--
		}
		res.Truncated, res.Output = len(res.Output)-cut, res.Output[:cut]
	}
	r.emitJSON(EventToolResult, res)
}

// EmitUsage reports the tokens the run used as an EventUsage.
func (r Request) EmitUsage(u Usage) {
	r.emitJSON(EventUsage, u)
}

func (r Request) emitJSON(kind string, v any) {
	if r.Events == nil {
		return
	}
	// Inputs are cut from the agent's own JSON output, so they marshal.
	data, _ := json.Marshal(v)
	r.Emit(kind, data)
}

// Event is a progress report from a running harness.
type Event struct {
	Kind string
	Data []byte
}

// Response is the result of a successful run.
type Response struct {
	Output []byte
}

// ErrPermanent marks a failure that retrying cannot fix. Wrap it:
//
//	return harness.Response{}, fmt.Errorf("bad prompt: %w", harness.ErrPermanent)
var ErrPermanent = errors.New("harness: permanent failure")
