package taskpack_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"entry/taskpack"
	"harness"
	"harness/claudecode"
	"workspace"
	"workspace/local"
)

// The functional test: an agent on a real model, Claude Code with the model
// backend/.env configures (CC_BASE_URL, CC_MODEL, CC_API_KEY, CC_DIRECT),
// answers the tasks of DABstep's easy development questions with the
// package's tools alone. It is skipped when the model is not configured, Claude Code is not on
// PATH, or DABstep is not downloaded.

// The test binary is also the tool server the agent starts: with these set,
// it serves the package to the task and does nothing else.
const (
	serveDir   = "TASKPACK_E2E_PACKAGE"
	serveGrant = "TASKPACK_E2E_GRANT"
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(serveDir); dir != "" {
		grant := taskpack.Task{Sources: strings.Split(os.Getenv(serveGrant), ",")}
		if err := taskpack.Serve(context.Background(), dir, grant, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestE2EAnAgentAnswersWithThePackage(t *testing.T) {
	env := dotEnv(t, filepath.Join("..", "..", ".env"))
	for _, k := range []string{"CC_BASE_URL", "CC_MODEL", "CC_API_KEY"} {
		if env[k] == "" {
			t.Skipf("%s is not set in backend/.env", k)
		}
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("Claude Code is not on PATH")
	}
	configs, err := filepath.Glob(filepath.Join("..", "packages", "dabstep", "*", "task.toml"))
	if err != nil || len(configs) == 0 {
		t.Fatalf("no DABstep task: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := claudecode.Harness{BaseURL: env["CC_BASE_URL"], Model: env["CC_MODEL"], APIKey: env["CC_API_KEY"], Direct: env["CC_DIRECT"] == "true"}
	right := 0
	for _, c := range configs {
		dir, err := filepath.Abs(filepath.Dir(c))
		if err != nil {
			t.Fatal(err)
		}
		if err := taskpack.Verify(dir); err != nil {
			t.Skipf("DABstep is not downloaded (go run ./cmd/fetch dabstep): %v", err)
		}
		p, err := taskpack.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if p.Level != "easy" {
			continue
		}
		want, err := os.ReadFile(filepath.Join(dir, "tests", "answer.txt"))
		if err != nil {
			t.Fatal(err)
		}
		answer, calls := ask(t, h, self, dir, p)
		ok := matches(answer, strings.TrimSpace(string(want)))
		if ok {
			right++
		}
		t.Logf("%s: %q\n  answered %q (want %q, right %v) after %d tool calls:\n  %s", p.Name, p.Instruction, lastLine(answer), strings.TrimSpace(string(want)), ok, len(calls), strings.Join(calls, "\n  "))
		if !hasQuery(calls) {
			t.Errorf("%s was answered without querying the data", p.Name)
		}
	}
	if right == 0 {
		t.Error("no easy development question was answered right")
	}
}

// ask has the agent answer the task of package p in dir with the package's
// tools alone, granted every data source, and returns its answer and the
// tools it called.
func ask(t *testing.T, h claudecode.Harness, self, dir string, p taskpack.Package) (string, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	ws, err := local.Workspace{Root: t.TempDir(), Homes: t.TempDir()}.Open(ctx, workspace.Setup{Home: "home"})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	var sources []string
	for _, s := range p.DataSources {
		sources = append(sources, s.Name)
	}
	var (
		mu    sync.Mutex
		calls []string
	)
	resp, err := h.Run(ctx, harness.Request{
		Input: []byte(fmt.Sprintf("%s\n用任务包的工具在数据上查询来回答；最后一行只写答案，也就是要写进 %s 的内容。", p.Instruction, p.Artifact)),
		Env:   ws,
		Tools: []harness.Tool{{
			Name: "taskpack", Command: self,
			Env: map[string]string{serveDir: dir, serveGrant: strings.Join(sources, ",")},
		}},
		ExclusiveTools: true,
		Events: func(e harness.Event) {
			if e.Kind != harness.EventTool {
				return
			}
			var c harness.ToolCall
			if json.Unmarshal(e.Data, &c) == nil {
				mu.Lock()
				calls = append(calls, c.Name+" "+string(c.Input))
				mu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatalf("%s: %v", p.Name, err)
	}
	return string(resp.Output), calls
}

func hasQuery(calls []string) bool {
	for _, c := range calls {
		if strings.HasPrefix(c, "mcp__taskpack__query ") {
			return true
		}
	}
	return false
}

// matches says whether answer's last line is want, case and surrounding
// punctuation aside.
func matches(answer, want string) bool {
	clean := func(s string) string { return strings.ToLower(strings.Trim(strings.TrimSpace(s), "`*.。 ")) }
	return clean(lastLine(answer)) == clean(want)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// dotEnv reads KEY=VALUE lines; blank lines and # comments are ignored and
// values may be quoted. A missing file reads as empty.
func dotEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	env := map[string]string{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return env
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		env[strings.TrimSpace(key)] = value
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return env
}
