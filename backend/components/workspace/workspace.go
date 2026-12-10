// Package workspace defines the space an assembled orchestration's agents work
// in. Each agent run opens its own environment on the workspace; the
// environment exposes the given mounts, runs commands with the workspace as
// their working directory, and has private scratch space for the run's own
// files. Implementations decide how strictly the mounts are enforced.
package workspace

import "context"

// Workspace is the storage an orchestration's agents share.
type Workspace interface {
	// Open prepares an environment for one agent run that exposes mounts.
	Open(ctx context.Context, mounts []Mount) (Env, error)
}

// Mount exposes part of the workspace to an environment.
type Mount struct {
	// Path is slash-separated and relative to the workspace root; "." is the
	// root itself. A writable mount that does not exist yet is created.
	Path     string
	ReadOnly bool
}

// Env is the execution environment of one agent run.
type Env interface {
	// Run executes bin with args in the environment, with the workspace as
	// its working directory, env added to the inherited environment and stdin
	// as its input, and returns its complete standard output. As the command
	// runs, each completed line of standard output is reported to onLine with
	// the trailing newline removed, letting a caller surface progress before
	// the command exits; onLine may be nil. Cancelling ctx stops the command
	// and everything it started.
	Run(ctx context.Context, bin string, args []string, env map[string]string, stdin []byte, onLine func(line []byte)) ([]byte, error)
	// Path returns the location of a scratch file, named by a slash-separated
	// relative name, as commands run by Run see it.
	Path(name string) string
	// WriteFile writes a scratch file, creating parent directories.
	WriteFile(name string, data []byte) error
	// ReadFile reads a scratch file.
	ReadFile(name string) ([]byte, error)
	// Close releases the environment and deletes its scratch space.
	Close() error
}
