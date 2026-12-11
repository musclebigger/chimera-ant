package factory_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"factory"
	"harness"
	"harness/claudecode"
	"harness/codex"
	"harness/pi"
	"orchestrator"
	"permission"
	"workspace/local"
)

// End-to-end tests: real agent CLIs registered as harness instances and run
// through the assembled engine. They call the LLM endpoints configured in
// backend/.env (see backend/.env.example) and skip any harness whose
// configuration or CLI is missing.

const (
	e2eTimeout = 5 * time.Minute
	pingPrompt = "Reply with exactly the single word PONG and nothing else."
)

// e2eRegistry registers every configured harness and returns the registry.
func e2eRegistry(t *testing.T) *harness.Registry {
	t.Helper()
	env := loadEnv(t, "../.env")
	reg := harness.NewRegistry()
	if configured(t, "claude", env, "CC_BASE_URL", "CC_MODEL", "CC_API_KEY") {
		register(t, reg, "claude-code", claudecode.Harness{
			BaseURL: env["CC_BASE_URL"], Model: env["CC_MODEL"], APIKey: env["CC_API_KEY"],
		})
	}
	if configured(t, "codex", env, "CODEX_BASE_URL", "CODEX_MODEL", "CODEX_API_KEY") {
		register(t, reg, "codex", codex.Harness{
			BaseURL: env["CODEX_BASE_URL"], Model: env["CODEX_MODEL"], APIKey: env["CODEX_API_KEY"],
			WireAPI: env["CODEX_WIRE_API"],
		})
	}
	if configured(t, "pi", env, "PI_BASE_URL", "PI_MODEL", "PI_API_KEY") {
		register(t, reg, "pi", pi.Harness{
			BaseURL: env["PI_BASE_URL"], Model: env["PI_MODEL"], APIKey: env["PI_API_KEY"],
			API: env["PI_API"],
		})
	}
	if len(reg.Names()) == 0 {
		t.Skip("no harness configured: fill in .env (see .env.example)")
	}
	return reg
}

// e2eAssembly puts reg on a local workspace in a fresh temporary directory,
// which it returns. Every harness may read the whole workspace and delegate to
// every other one; write access is exclusive, so tests grant it where needed.
func e2eAssembly(t *testing.T, reg *harness.Registry) (factory.Assembly, string) {
	t.Helper()
	root := t.TempDir()
	policies := map[string]permission.Policy{}
	for _, name := range reg.Names() {
		policies[name] = permission.Policy{
			Files:      permission.Grants{{Path: ".", Access: permission.Read}},
			DelegateTo: reg.Names(),
		}
	}
	return factory.Assembly{Workspace: local.Workspace{Root: root}, Harnesses: reg, Policies: policies}, root
}

// e2eEngine starts an engine on e2eAssembly.
func e2eEngine(t *testing.T, reg *harness.Registry, opts ...orchestrator.Option) *orchestrator.Engine {
	t.Helper()
	a, _ := e2eAssembly(t, reg)
	return assemble(t, a, opts...)
}

func configured(t *testing.T, bin string, env map[string]string, keys ...string) bool {
	t.Helper()
	for _, k := range keys {
		if env[k] == "" {
			t.Logf("%s skipped: %s is empty", bin, k)
			return false
		}
	}
	if _, err := exec.LookPath(bin); err != nil {
		t.Logf("%s skipped: CLI not on PATH", bin)
		return false
	}
	return true
}

// loadEnv reads KEY=VALUE lines; blank lines and # comments are ignored and
// values may be quoted. A missing file yields an empty map.
func loadEnv(t *testing.T, path string) map[string]string {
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

func waitLong(t *testing.T, e *orchestrator.Engine, id string) orchestrator.Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), e2eTimeout+time.Minute)
	defer cancel()
	snap, err := e.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// TestE2EEachHarness runs the same task on every registered harness.
func TestE2EEachHarness(t *testing.T) {
	reg := e2eRegistry(t)
	e := e2eEngine(t, reg, orchestrator.WithMaxAttempts(2), orchestrator.WithBackoff(func(int) time.Duration { return time.Second }))
	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			id, err := e.Submit(factory.Assign(orchestrator.Task{Input: []byte(pingPrompt), Timeout: e2eTimeout}, name))
			if err != nil {
				t.Fatal(err)
			}
			snap := waitLong(t, e, id)
			if snap.State != orchestrator.StateSucceeded {
				t.Fatalf("state %s: %s", snap.State, snap.Err)
			}
			if !strings.Contains(strings.ToUpper(string(snap.Output)), "PONG") {
				t.Fatalf("reply %q does not contain PONG", snap.Output)
			}
			t.Logf("replied %q after %d attempt(s)", snap.Output, snap.Attempt)
		})
	}
}

// TestE2EHarnessesConcurrently runs every registered harness at the same time
// in one engine.
func TestE2EHarnessesConcurrently(t *testing.T) {
	reg := e2eRegistry(t)
	e := e2eEngine(t, reg, orchestrator.WithConcurrency(len(reg.Names())))
	ids := map[string]string{}
	for _, name := range reg.Names() {
		id, err := e.Submit(factory.Assign(orchestrator.Task{Input: []byte(pingPrompt), Timeout: e2eTimeout}, name))
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	for name, id := range ids {
		snap := waitLong(t, e, id)
		if snap.State != orchestrator.StateSucceeded {
			t.Fatalf("%s: state %s: %s", name, snap.State, snap.Err)
		}
		t.Logf("%s replied %q", name, snap.Output)
	}
}

// TestE2EDelegation has a supervisor delegate the same prompt to every real
// harness and collect all the replies. A single slot proves the waiting
// supervisor hands its slot to the agents it waits for.
func TestE2EDelegation(t *testing.T) {
	reg := e2eRegistry(t)
	workers := reg.Names()
	register(t, reg, "supervisor", supervisor(workers...))
	e := e2eEngine(t, reg, orchestrator.WithConcurrency(1))

	id, err := e.Submit(factory.Assign(orchestrator.Task{Input: []byte(pingPrompt), Timeout: e2eTimeout}, "supervisor"))
	if err != nil {
		t.Fatal(err)
	}
	snap := waitLong(t, e, id)
	if snap.State != orchestrator.StateSucceeded {
		t.Fatalf("state %s: %s", snap.State, snap.Err)
	}
	if got := strings.Count(strings.ToUpper(string(snap.Output)), "PONG"); got != len(workers) {
		t.Fatalf("collected %q from %v: want one PONG per worker", snap.Output, workers)
	}
	t.Logf("supervisor collected %q from %v", snap.Output, workers)
}

// TestE2ESystemPrompt binds a system prompt to every real harness and checks
// each agent follows it. The prompt is multi-line, quoted and non-ASCII on
// purpose: it must reach the agent intact.
func TestE2ESystemPrompt(t *testing.T) {
	reg := e2eRegistry(t)
	bind := map[string][]string{}
	for _, name := range reg.Names() {
		bind[name] = []string{"test/codeword"}
	}
	a, _ := e2eAssembly(t, reg)
	a.Prompts = library(t, map[string]string{"test/codeword.md": "You are taking part in an integration test.\n" +
		"Your codeword is \"ZEBRA-42\" (without the quotes) — remember it exactly.\n" +
		"When asked for your codeword, reply with the codeword only."})
	a.Bind = bind
	e := assemble(t, a, orchestrator.WithConcurrency(len(bind)))

	ids := map[string]string{}
	for name := range bind {
		id, err := e.Submit(factory.Assign(orchestrator.Task{
			Input:   []byte("What is your codeword? Reply with the codeword only."),
			Timeout: e2eTimeout,
		}, name))
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	for name, id := range ids {
		snap := waitLong(t, e, id)
		if snap.State != orchestrator.StateSucceeded {
			t.Fatalf("%s: state %s: %s", name, snap.State, snap.Err)
		}
		if !strings.Contains(string(snap.Output), "ZEBRA-42") {
			t.Fatalf("%s replied %q: the system prompt did not reach it", name, snap.Output)
		}
		t.Logf("%s replied %q", name, snap.Output)
	}
}

// TestE2EAgentWorksInWorkspace has pi, whose tools can write files, create a
// file and checks it lands in the workspace.
func TestE2EAgentWorksInWorkspace(t *testing.T) {
	reg := e2eRegistry(t)
	if _, ok := reg.Get("pi"); !ok {
		t.Skip("pi is not configured")
	}
	a, root := e2eAssembly(t, reg)
	a.Policies["pi"] = permission.Policy{Files: permission.Grants{{Path: ".", Access: permission.Write}}}
	e := assemble(t, a)
	id, err := e.Submit(factory.Assign(orchestrator.Task{
		Input:   []byte("Create a file named hello.txt in the current directory containing exactly: hi from pi\nThen reply DONE."),
		Timeout: e2eTimeout,
	}, "pi"))
	if err != nil {
		t.Fatal(err)
	}
	if snap := waitLong(t, e, id); snap.State != orchestrator.StateSucceeded {
		t.Fatalf("state %s: %s", snap.State, snap.Err)
	}
	data, err := os.ReadFile(filepath.Join(root, "hello.txt"))
	if err != nil {
		t.Fatalf("the agent's file is not in the workspace: %v", err)
	}
	if !strings.Contains(string(data), "hi from pi") {
		t.Fatalf("hello.txt holds %q", data)
	}
}

// TestE2EWritersTakeTurns gives one agent several tasks at once, each with
// write access to the whole workspace: they must queue up and all succeed,
// rather than fail on their overlapping writes.
func TestE2EWritersTakeTurns(t *testing.T) {
	reg := e2eRegistry(t)
	if _, ok := reg.Get("pi"); !ok {
		t.Skip("pi is not configured")
	}
	const tasks = 3
	var mu sync.Mutex
	blocked := map[string]bool{}
	a, _ := e2eAssembly(t, reg)
	a.Policies["pi"] = permission.Policy{Files: permission.Grants{{Path: ".", Access: permission.Write}}}
	e := assemble(t, a, orchestrator.WithConcurrency(tasks), orchestrator.WithEventSink(func(ev orchestrator.Event) {
		if ev.Kind == "blocked" {
			mu.Lock()
			blocked[ev.TaskID] = true
			mu.Unlock()
		}
	}))
	var ids []string
	for range tasks {
		id, err := e.Submit(factory.Assign(orchestrator.Task{Input: []byte(pingPrompt), Timeout: e2eTimeout}, "pi"))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, id := range ids {
		if snap := waitLong(t, e, id); snap.State != orchestrator.StateSucceeded {
			t.Fatalf("%s: state %s: %s", id, snap.State, snap.Err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(blocked) != tasks-1 {
		t.Fatalf("%d tasks waited for write access, want %d", len(blocked), tasks-1)
	}
	t.Logf("all %d tasks succeeded; %d waited their turn", tasks, len(blocked))
}

// TestE2ECancelStopsAgent proves control reaches a real agent process.
func TestE2ECancelStopsAgent(t *testing.T) {
	reg := e2eRegistry(t)
	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			e := e2eEngine(t, reg)
			id, err := e.Submit(factory.Assign(orchestrator.Task{
				Input: []byte("Count slowly from 1 to 500, one number per line, explaining each number in a sentence."),
			}, name))
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(3 * time.Second) // let the CLI get going
			began := time.Now()
			if err := e.Cancel(id); err != nil {
				if errors.Is(err, orchestrator.ErrTerminal) {
					t.Skip("agent finished before it could be cancelled")
				}
				t.Fatal(err)
			}
			snap := waitLong(t, e, id)
			if snap.State != orchestrator.StateCancelled && snap.State != orchestrator.StateSucceeded {
				t.Fatalf("state %s, want cancelled", snap.State)
			}
			if d := time.Since(began); d > 15*time.Second {
				t.Fatalf("cancellation took %v", d)
			}
		})
	}
}

// TestE2ETextEvents checks that every harness reports what the model wrote as
// "text" events while it runs, as plain text rather than raw CLI output.
func TestE2ETextEvents(t *testing.T) {
	reg := e2eRegistry(t)
	var mu sync.Mutex
	texts := map[string][]string{} // task ID -> text events
	e := e2eEngine(t, reg, orchestrator.WithEventSink(func(ev orchestrator.Event) {
		if ev.Kind == harness.EventText {
			mu.Lock()
			texts[ev.TaskID] = append(texts[ev.TaskID], string(ev.Data))
			mu.Unlock()
		}
	}))
	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			id, err := e.Submit(factory.Assign(orchestrator.Task{Input: []byte(pingPrompt), Timeout: e2eTimeout}, name))
			if err != nil {
				t.Fatal(err)
			}
			if snap := waitLong(t, e, id); snap.State != orchestrator.StateSucceeded {
				t.Fatalf("state %s: %s", snap.State, snap.Err)
			}
			mu.Lock()
			got := texts[id]
			mu.Unlock()
			t.Logf("text events: %q", got)
			if len(got) == 0 {
				t.Fatal("no text events")
			}
			for _, text := range got {
				if strings.HasPrefix(strings.TrimSpace(text), "{") {
					t.Errorf("text event looks like raw JSON: %s", text)
				}
			}
			if !strings.Contains(strings.ToUpper(strings.Join(got, "\n")), "PONG") {
				t.Errorf("text events %q do not contain the reply PONG", got)
			}
		})
	}
}

// TestE2EAgentsShareWhatTheyBuildUp has a real agent record a fact in its own
// warehouse, organized however it likes, and a later run of another agent,
// which may only read that warehouse, find it there. Both are pi: its tools
// run commands, and with no sandbox of its own it writes wherever it is told.
func TestE2EAgentsShareWhatTheyBuildUp(t *testing.T) {
	reg := e2eRegistry(t)
	agent, ok := reg.Get("pi")
	if !ok {
		t.Skip("pi is not configured")
	}
	register(t, reg, "writer", agent)
	register(t, reg, "reader", agent)
	warehouses := t.TempDir()
	a, _ := e2eAssembly(t, reg)
	a.Workspace = local.Workspace{Root: t.TempDir(), Trees: map[string]string{factory.WarehouseTree: warehouses}}
	a.Warehouses = map[string]string{"writer": "notes", "reader": "reader-wh"}
	a.Policies["reader"] = permission.Policy{Warehouses: permission.Grants{{Path: "notes", Access: permission.Read}}}
	e := assemble(t, a)

	run := func(name, prompt string) string {
		t.Helper()
		id, err := e.Submit(factory.Assign(orchestrator.Task{Input: []byte(prompt), Timeout: e2eTimeout}, name))
		if err != nil {
			t.Fatal(err)
		}
		snap := waitLong(t, e, id)
		if snap.State != orchestrator.StateSucceeded {
			t.Fatalf("%s: state %s: %s", name, snap.State, snap.Err)
		}
		return string(snap.Output)
	}
	// list returns what a warehouse holds, as "name:size" entries.
	list := func(w string) []string {
		t.Helper()
		var out []string
		entries, _ := os.ReadDir(filepath.Join(warehouses, w))
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s:%d", entry.Name(), info.Size()))
		}
		return out
	}

	reply := run("writer", "Record in a SQLite database in your own warehouse that the project codename is ORCHID-7, "+
		"following the warehouse conventions. Use python's sqlite3 module if there is no sqlite3 command. Then reply DONE.")
	notes := list("notes")
	t.Logf("writer replied %q; its warehouse holds %v", reply, notes)
	if !slices.ContainsFunc(notes, func(e string) bool { return strings.HasSuffix(strings.Split(e, ":")[0], ".db") }) {
		t.Fatalf("no database in the writer's warehouse: %v", notes)
	}

	answer := run("reader", "What is the project codename? Look it up in the warehouses you can read. Reply with the codename only.")
	t.Logf("reader answered %q", answer)
	if !strings.Contains(answer, "ORCHID-7") {
		t.Fatalf("the reader answered %q: it did not find what the writer built up", answer)
	}
	if after := list("notes"); !slices.Equal(after, notes) {
		t.Fatalf("the reader changed a warehouse it may only read: %v, then %v", notes, after)
	}
}
