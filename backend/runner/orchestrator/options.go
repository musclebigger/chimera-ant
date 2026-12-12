package orchestrator

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// Option configures an Engine.
type Option func(*config)

type config struct {
	store       Store
	admission   Admission
	concurrency int
	maxAttempts int
	backoff     func(failedAttempt int) time.Duration
	sink        func(Event)
	onError     func(error)
	newID       func() string
}

func defaultConfig() config {
	return config{
		concurrency: 4,
		maxAttempts: 1,
		backoff:     ExponentialBackoff(time.Second, time.Minute),
		onError:     func(error) {},
		newID:       randomID,
	}
}

// WithStore turns persistence on. See Store.
func WithStore(s Store) Option { return func(c *config) { c.store = s } }

// WithAdmission makes tasks wait for resources before they start. See
// Admission. Default: none.
func WithAdmission(a Admission) Option { return func(c *config) { c.admission = a } }

// WithConcurrency sets how many tasks may do work at once. A running task
// blocked in Wait on other tasks does not count. Default 4.
func WithConcurrency(n int) Option { return func(c *config) { c.concurrency = n } }

// WithMaxAttempts sets the default attempt budget per task (Task.MaxAttempts
// overrides it). Default 1: no retries.
func WithMaxAttempts(n int) Option { return func(c *config) { c.maxAttempts = n } }

// WithBackoff sets the delay before retrying, given the 1-based number of the
// attempt that just failed. Default ExponentialBackoff(time.Second, time.Minute).
func WithBackoff(f func(failedAttempt int) time.Duration) Option {
	return func(c *config) { c.backoff = f }
}

// WithEventSink receives every Event, in order, on a dedicated goroutine. It
// may call back into the engine. Default: none.
func WithEventSink(f func(Event)) Option { return func(c *config) { c.sink = f } }

// WithErrorHandler receives errors that have no caller to return to: Store
// write failures and trigger failures. It must not call back into the engine.
// Default: discard.
func WithErrorHandler(f func(error)) Option { return func(c *config) { c.onError = f } }

// WithIDGenerator sets how IDs are generated for tasks submitted without one.
// Default: 16 random hex characters.
func WithIDGenerator(f func() string) Option { return func(c *config) { c.newID = f } }

// ExponentialBackoff returns a backoff policy that starts at base and doubles
// per failed attempt, capped at max.
func ExponentialBackoff(base, max time.Duration) func(failedAttempt int) time.Duration {
	return func(failedAttempt int) time.Duration {
		d := base
		for i := 1; i < failedAttempt && d < max; i++ {
			d *= 2
		}
		return min(d, max)
	}
}

func randomID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return hex.EncodeToString(b[:])
}
