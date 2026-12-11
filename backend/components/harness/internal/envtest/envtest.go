// Package envtest provides a harness.Env for adapter tests: it records the
// commands it is asked to run instead of running them.
package envtest

import (
	"context"
	"maps"
	"os"
	"slices"

	"harness"
)

// Env records every command and replies with Stdout. Scratch files live in
// Files, so a test can plant the files a command would have written.
type Env struct {
	Stdout []byte
	Files  map[string][]byte
	Calls  []Call
}

var _ harness.Env = (*Env)(nil)

// Call is one command the Env was asked to run.
type Call struct {
	Bin   string
	Args  []string
	Vars  map[string]string
	Stdin []byte
}

func (e *Env) Run(_ context.Context, bin string, args []string, vars map[string]string, stdin []byte, _ func([]byte)) ([]byte, error) {
	e.Calls = append(e.Calls, Call{Bin: bin, Args: slices.Clone(args), Vars: maps.Clone(vars), Stdin: slices.Clone(stdin)})
	return e.Stdout, nil
}

func (e *Env) Path(name string) string { return "scratch/" + name }

func (e *Env) WriteFile(name string, data []byte) error {
	if e.Files == nil {
		e.Files = map[string][]byte{}
	}
	e.Files[name] = slices.Clone(data)
	return nil
}

func (e *Env) ReadFile(name string) ([]byte, error) {
	data, ok := e.Files[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return data, nil
}

// Values returns the value following each occurrence of flag in args.
func Values(args []string, flag string) []string {
	var out []string
	for i, a := range args[:max(len(args)-1, 0)] {
		if a == flag {
			out = append(out, args[i+1])
		}
	}
	return out
}
