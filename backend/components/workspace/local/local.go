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
	"errors"
	"fmt"
	"io"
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

// Workspace is a host directory shared by every environment opened on it,
// along with further named trees on the host that mounts may be in.
type Workspace struct {
	Root string
	// Trees maps the name of each further tree to its host directory.
	Trees map[string]string
	// Homes is the host directory kept scratch spaces are in, one directory
	// per Home. Required to open an environment with a Home.
	Homes string
}

var _ workspace.Workspace = Workspace{}

// Open implements workspace.Workspace.
func (w Workspace) Open(_ context.Context, setup workspace.Setup) (workspace.Env, error) {
	roots, err := w.roots(setup.Mounts)
	if err != nil {
		return nil, err
	}
	for _, m := range setup.Mounts {
		rel, err := relPath(m.Path)
		if err != nil {
			return nil, fmt.Errorf("local: mount path %q is not inside its tree", m.Path)
		}
		if !m.ReadOnly {
			if err := os.MkdirAll(filepath.Join(roots[m.Tree], rel), 0o755); err != nil {
				return nil, err
			}
		}
	}
	if setup.Home != "" {
		home, err := w.home(setup.Home)
		if err != nil {
			return nil, err
		}
		return &env{roots: roots, scratch: home, kept: true}, nil
	}
	scratch, err := os.MkdirTemp("", "workspace-")
	if err != nil {
		return nil, err
	}
	return &env{roots: roots, scratch: scratch}, nil
}

// home returns the host directory of a kept scratch space, creating it.
func (w Workspace) home(name string) (string, error) {
	if w.Homes == "" {
		return "", fmt.Errorf("local: home %q, but no Homes directory is configured", name)
	}
	rel, err := relPath(name)
	if err != nil || rel == "." {
		return "", fmt.Errorf("local: home %q is not a directory inside Homes", name)
	}
	dir, err := filepath.Abs(filepath.Join(w.Homes, rel))
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

// roots resolves the host directory of the workspace and of every tree the
// mounts are in, keyed by tree name ("" for the workspace).
func (w Workspace) roots(mounts []workspace.Mount) (map[string]string, error) {
	roots := map[string]string{}
	resolve := func(tree, dir string) error {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			if tree == "" {
				return fmt.Errorf("local: workspace root %q is not a directory", dir)
			}
			return fmt.Errorf("local: root %q of tree %q is not a directory", dir, tree)
		}
		roots[tree] = abs
		return nil
	}
	if err := resolve("", w.Root); err != nil {
		return nil, err
	}
	for _, m := range mounts {
		if _, ok := roots[m.Tree]; ok {
			continue
		}
		dir, ok := w.Trees[m.Tree]
		if !ok {
			return nil, fmt.Errorf("local: mount %q is in unknown tree %q", m.Path, m.Tree)
		}
		if err := resolve(m.Tree, dir); err != nil {
			return nil, err
		}
	}
	return roots, nil
}

type env struct {
	roots   map[string]string // host directory by tree name; "" is the workspace
	scratch string
	kept    bool // scratch is a Home, which Close keeps
}

func (e *env) Run(ctx context.Context, bin string, args []string, vars map[string]string, stdin []byte, onLine func(line []byte)) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = e.roots[""]
	cmd.Env = mergeEnv(os.Environ(), vars)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	lines := &lineSplitter{w: &stdout, onLine: onLine}
	cmd.Stdout, cmd.Stderr = lines, &stderr
	cmd.Cancel = func() error { return killTree(cmd.Process) }
	cmd.WaitDelay = 5 * time.Second

	err := cmd.Run()
	lines.flush()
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

func (e *env) Locate(tree, p string) string {
	root, ok := e.roots[tree]
	if !ok {
		return ""
	}
	return filepath.Join(root, filepath.FromSlash(path.Clean(p)))
}

func (e *env) Close() error {
	if e.kept {
		return nil
	}
	return os.RemoveAll(e.scratch)
}

// lineSplitter tees everything written to it into w, keeping the output whole,
// and reports each completed line to onLine as it arrives, with the trailing
// newline and any carriage return removed. flush reports a final unterminated
// line, if any. Empty lines are not reported, and a nil onLine disables
// reporting. os/exec copies a command's stdout on one goroutine, so Write is
// never called concurrently with itself.
type lineSplitter struct {
	w       io.Writer
	onLine  func(line []byte)
	pending []byte
}

func (s *lineSplitter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if s.onLine != nil {
		s.pending = append(s.pending, p[:n]...)
		for {
			i := bytes.IndexByte(s.pending, '\n')
			if i < 0 {
				break
			}
			s.report(s.pending[:i])
			s.pending = s.pending[i+1:]
		}
	}
	return n, err
}

func (s *lineSplitter) flush() {
	if s.onLine != nil {
		s.report(s.pending)
		s.pending = nil
	}
}

func (s *lineSplitter) report(line []byte) {
	line = bytes.TrimSuffix(line, []byte("\r"))
	if len(line) == 0 {
		return
	}
	s.onLine(bytes.Clone(line))
}

// relPath turns a slash-separated relative path into a clean host-relative
// one, failing for a path that leaves the directory it is relative to.
func relPath(p string) (string, error) {
	c := path.Clean(p)
	if strings.Contains(p, `\`) || path.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") {
		return "", errors.New("not a relative path inside its root")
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
