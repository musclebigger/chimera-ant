// Package harness defines the unified interface every agent harness
// implements, and a registry of ready-to-use harness instances.
//
// Concrete harnesses live in subpackages (claudecode, codex, ...), one per
// kind. This package knows nothing about how harnesses are scheduled, where
// their environment comes from, or how permissions are decided.
package harness

import (
	"context"
	"errors"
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
	// Events receives progress events while the harness runs. Nil discards
	// them; harnesses report through Emit rather than calling it directly.
	Events func(Event)
	// Delegator hands work to other harnesses. Nil when the caller does not
	// support delegation.
	Delegator Delegator
}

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

// Delegator lets a running harness hand work to other registered harnesses
// and collect the results. Delegated work runs independently of the
// delegating harness; how it is executed and what it may access is the
// caller's concern.
type Delegator interface {
	// Delegate starts input on the harness registered as name and returns an
	// ID for it without waiting. files narrows the workspace access the
	// delegated work gets; with none, it gets the delegator's own access. It
	// fails with ErrNotFound for an unknown name, and when the caller does
	// not permit the delegation.
	Delegate(name string, input []byte, files ...FileAccess) (id string, err error)
	// Await blocks until the delegated work finishes or ctx is done. It
	// returns the Response of successful work, or an error describing how the
	// work ended otherwise.
	Await(ctx context.Context, id string) (Response, error)
	// Cancel stops work this harness delegated. Await then reports it as
	// cancelled.
	Cancel(id string) error
}

// Dir is a directory outside the working directory that a run may use.
type Dir struct {
	Path  string
	Write bool // false: read only
}

// FileAccess asks for access to a workspace path and everything below it.
type FileAccess struct {
	// Path is slash-separated and relative to the workspace root; "." is the
	// root itself.
	Path  string
	Write bool // false: read only
}

// EventText is the kind of event carrying text the model wrote, such as one
// assistant message, as the run produces it.
const EventText = "text"

// Emit reports a progress event, if anyone is listening.
func (r Request) Emit(kind string, data []byte) {
	if r.Events != nil {
		r.Events(Event{Kind: kind, Data: data})
	}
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
