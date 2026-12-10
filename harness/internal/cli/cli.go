// Package cli runs an agent CLI as a subprocess. It is shared by the
// CLI-based harnesses and is not part of the public API.
package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Command is one CLI invocation. The input goes in on stdin, which sidesteps
// argument quoting through the .cmd shims npm installs on Windows.
type Command struct {
	Bin   string
	Args  []string
	Env   map[string]string // overrides on top of the inherited environment
	Stdin []byte
	Dir   string
}

// Run executes the command and returns its stdout. Cancelling ctx kills the
// whole process tree, so the agent really stops; the error is then the
// context's cause.
func (c Command) Run(ctx context.Context) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Bin, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = MergeEnv(os.Environ(), c.Env)
	cmd.Stdin = bytes.NewReader(c.Stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Cancel = func() error { return killTree(cmd.Process) }
	cmd.WaitDelay = 5 * time.Second

	err := cmd.Run()
	if ctx.Err() != nil {
		return stdout.Bytes(), context.Cause(ctx)
	}
	if err != nil {
		return stdout.Bytes(), fmt.Errorf("%s: %w: %s", c.Bin, err, Tail(stderr.Bytes(), 2000))
	}
	return stdout.Bytes(), nil
}

// MergeEnv returns base with overrides applied. Keys match case-insensitively,
// as environment variables do on Windows.
func MergeEnv(base []string, overrides map[string]string) []string {
	upper := make(map[string]bool, len(overrides))
	for k := range overrides {
		upper[strings.ToUpper(k)] = true
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		if !upper[strings.ToUpper(key)] {
			out = append(out, kv)
		}
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

// Tail returns at most the last n bytes of b as trimmed text.
func Tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.TrimSpace(string(b))
}

func killTree(p *os.Process) error {
	if runtime.GOOS == "windows" {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run()
	}
	return p.Kill()
}
