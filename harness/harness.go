// Package harness defines the unified interface every agent harness
// implements, and a registry of ready-to-use harness instances.
//
// Concrete harnesses live in subpackages (claudecode, codex, ...), one per
// kind. This package knows nothing about how harnesses are scheduled.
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
	// Events receives progress events while the harness runs. Nil discards
	// them; harnesses report through Emit rather than calling it directly.
	Events func(Event)
	// Delegator hands work to other harnesses. Nil when the caller does not
	// support delegation.
	Delegator Delegator
}

// Delegator lets a running harness hand work to other registered harnesses
// and collect the results. Delegated work runs independently of the
// delegating harness; how it is executed is the caller's concern.
type Delegator interface {
	// Delegate starts input on the harness registered as name and returns an
	// ID for it without waiting. It fails with ErrNotFound for an unknown name.
	Delegate(name string, input []byte) (id string, err error)
	// Await blocks until the delegated work finishes or ctx is done. It
	// returns the Response of successful work, or an error describing how the
	// work ended otherwise.
	Await(ctx context.Context, id string) (Response, error)
	// Cancel stops delegated work. Await then reports it as cancelled.
	Cancel(id string) error
}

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
