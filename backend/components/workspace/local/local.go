// Package local is a Workspace on a host directory.
//
// It does NOT isolate anything: commands run directly on the host, as the
// current user, and can reach every path that user can. Mounts are validated
// and writable ones are created, but they are not enforced. Use it for
// development and tests, not to contain untrusted agents.
package local

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"workspace"
)

// Workspace is a host directory shared by every environment opened on it.
type Workspace struct {
	Root string
}

var _ workspace.Workspace = Workspace{}

// Open implements workspace.Workspace.
func (w Workspace) Open(_ context.Context, mounts []workspace.Mount) (workspace.Env, error) {
	root, err := filepath.Abs(w.Root)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("local: workspace root %q is not a directory", w.Root)
	}
	for _, m := range mounts {
		rel, err := relPath(m.Path)
		if err != nil {
			return nil, err
		}
		if !m.ReadOnly {
			if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
				return nil, err
			}
		}
	}
	scratch, err := os.MkdirTemp("", "workspace-")
	if err != nil {
		return nil, err
	}
	return &env{root: root, scratch: scratch}, nil
}

type env struct {
	root, scratch string
}

func (e *env) Run(ctx context.Context, bin string, args []string, vars map[string]string, stdin []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = e.root
	cmd.Env = mergeEnv(os.Environ(), vars)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Cancel = func() error { return killTree(cmd.Process) }
	cmd.WaitDelay = 5 * time.Second

	err := cmd.Run()
	if ctx.Err() != nil {
		return stdout.Bytes(), context.Cause(ctx)
	}
	if err != nil {
		return stdout.Bytes(), fmt.Errorf("%s: %w: %s", bin, err, tail(stderr.Bytes(), 2000))
	}
	return stdout.Bytes(), nil
}

func (e *env) Path(name string) string {
	return filepath.Join(e.scratch, filepath.FromSlash(name))
}

func (e *env) WriteFile(name string, data []byte) error {
	p := e.Path(name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

func (e *env) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(e.Path(name))
}

func (e *env) Close() error {
	return os.RemoveAll(e.scratch)
}

// relPath turns a mount path into a clean host-relative path inside the root.
func relPath(p string) (string, error) {
	c := path.Clean(p)
	if strings.Contains(p, `\`) || path.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("local: mount path %q is not inside the workspace", p)
	}
	return filepath.FromSlash(c), nil
}

// mergeEnv returns base with overrides applied. Keys match case-insensitively,
// as environment variables do on Windows.
func mergeEnv(base []string, overrides map[string]string) []string {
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

// killTree kills p and its descendants; npm installs CLIs behind shims whose
// child processes would otherwise outlive a cancelled command.
func killTree(p *os.Process) error {
	if runtime.GOOS == "windows" {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run()
	}
	return p.Kill()
}

func tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.TrimSpace(string(b))
}
