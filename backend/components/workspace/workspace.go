// Package workspace defines the space an assembled orchestration's agents work
// in. Each agent run opens its own environment on the workspace; the
// environment exposes the given mounts, runs commands with the workspace as
// their working directory, and has private scratch space for the run's own
// files, which can be kept for a later run. Besides the workspace itself, an
// implementation may be configured with further named trees — directories
// outside the workspace — that mounts can expose too. Implementations decide
// how strictly the mounts are enforced.
package workspace

import "context"

// Workspace is the storage an orchestration's agents share.
type Workspace interface {
	// Open prepares an environment for one agent run.
	Open(ctx context.Context, setup Setup) (Env, error)
}

// Setup describes the environment of one agent run.
type Setup struct {
	// Mounts are the parts of the workspace and of other trees the
	// environment exposes.
	Mounts []Mount
	// Home, when not empty, names scratch space that outlasts the run: the
	// environment's scratch space starts with whatever the last environment
	// opened with the same Home left there, and Close keeps it. It is
	// slash-separated and relative, like a mount path. Empty: fresh scratch
	// space, deleted on Close.
	Home string
}

// Mount exposes part of the workspace, or of another tree, to an environment.
type Mount struct {
	// Tree names the tree the mount is in: "" is the workspace itself, any
	// other name a tree the implementation was configured with. Opening an
	// environment with a mount in an unknown tree fails.
	Tree string
	// Path is slash-separated and relative to the root of the tree; "." is
	// the root itself. A writable mount that does not exist yet is created.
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
	// Locate returns the location of a path in a tree, given as in a Mount,
	// as commands run by Run see it. It is meant for mounts the environment
	// was opened with; anything else may not be reachable there.
	Locate(tree, path string) string
	// Close releases the environment and deletes its scratch space, unless
	// that is kept as a Home.
	Close() error
}
