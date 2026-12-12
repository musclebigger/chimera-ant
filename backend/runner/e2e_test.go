package runner_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"collaboration"
	"factory"
	"harness"
	"harness/claudecode"
	"harness/codex"
	"harness/pi"
	"permission"
	"prompt"
	"runner"
	"workspace/local"
)

// End-to-end tests: real agent CLIs registered as harness instances of an
// assembled unit, collaborating through the runner. They call the LLM
// endpoints configured in backend/.env (see backend/.env.example) and skip
// any harness whose configuration or CLI is missing. An agent working alone is
// a collaboration with just itself.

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
			Direct: env["CC_DIRECT"] == "true",
		})
	}
	if configured(t, "codex", env, "CODEX_BASE_URL", "CODEX_MODEL", "CODEX_API_KEY") {
		register(t, reg, "codex", codex.Harness{
			BaseURL: env["CODEX_BASE_URL"], Model: env["CODEX_MODEL"], APIKey: env["CODEX_API_KEY"],
			WireAPI: env["CODEX_WIRE_API"], Direct: env["CODEX_DIRECT"] == "true",
		})
	}
	if configured(t, "pi", env, "PI_BASE_URL", "PI_MODEL", "PI_API_KEY") {
		register(t, reg, "pi", pi.Harness{
			BaseURL: env["PI_BASE_URL"], Model: env["PI_MODEL"], APIKey: env["PI_API_KEY"],
			API: env["PI_API"], Direct: env["PI_DIRECT"] == "true",
		})
	}
	if len(reg.Names()) == 0 {
		t.Skip("no harness configured: fill in .env (see .env.example)")
	}
	return reg
}

// e2eAssembly puts reg on a local workspace in a fresh temporary directory,
// which it returns, keeping conversations in another one. Every harness may
// read the whole workspace and contact every other one; write access is
// exclusive, so tests grant it where needed.
func e2eAssembly(t *testing.T, reg *harness.Registry) (factory.Assembly, string) {
	t.Helper()
	root := t.TempDir()
	policies := map[string]permission.Policy{}
	for _, name := range reg.Names() {
		policies[name] = permission.Policy{
			Files:    permission.Grants{{Path: ".", Access: permission.Read}},
			Contacts: reg.Names(),
		}
	}
	ws := local.Workspace{Root: root, Homes: t.TempDir()}
	return factory.Assembly{Workspace: ws, Harnesses: reg, Policies: policies}, root
}

func library(t *testing.T, files map[string]string) *prompt.Library {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, text := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(text)}
	}
	lib, err := prompt.Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return lib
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

// e2eBuild puts a together.
func e2eBuild(t *testing.T, a factory.Assembly) *factory.Unit {
	t.Helper()
	u, err := factory.Build(a)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

var collaborations atomic.Int32

// e2eCollaborate runs a collaboration of u starting at entry to its end,
// under an ID of its own, sending its events to emit unless emit is nil.
func e2eCollaborate(ctx context.Context, u *factory.Unit, entry, input string, emit func(runner.Event)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, e2eTimeout)
	defer cancel()
	if emit == nil {
		emit = func(runner.Event) {}
	}
	id := fmt.Sprintf("c%d", collaborations.Add(1))
	return runner.Collaborate(ctx, u, id, entry, input, runner.Options{Concurrency: 8}, emit)
}

// TestE2EEachHarness has every registered harness answer on its own.
func TestE2EEachHarness(t *testing.T) {
	reg := e2eRegistry(t)
	a, _ := e2eAssembly(t, reg)
	u := e2eBuild(t, a)
	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			answer, err := e2eCollaborate(context.Background(), u, name, pingPrompt, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.ToUpper(answer), "PONG") {
				t.Fatalf("reply %q does not contain PONG", answer)
			}
			t.Logf("replied %q", answer)
		})
	}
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
	u := e2eBuild(t, a)
	for name := range bind {
		t.Run(name, func(t *testing.T) {
			answer, err := e2eCollaborate(context.Background(), u, name, "What is your codeword? Reply with the codeword only.", nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(answer, "ZEBRA-42") {
				t.Fatalf("replied %q: the system prompt did not reach it", answer)
			}
			t.Logf("replied %q", answer)
		})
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
	if _, err := e2eCollaborate(context.Background(), e2eBuild(t, a), "pi",
		"Create a file named hello.txt in the current directory containing exactly: hi from pi\nThen reply DONE.", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "hello.txt"))
	if err != nil {
		t.Fatalf("the agent's file is not in the workspace: %v", err)
	}
	if !strings.Contains(string(data), "hi from pi") {
		t.Fatalf("hello.txt holds %q", data)
	}
}

// TestE2EWritersTakeTurns has a scripted lead give work at once to several
// real agents, each with write access to the whole workspace: they must take
// turns and all succeed, rather than fail on their overlapping writes.
func TestE2EWritersTakeTurns(t *testing.T) {
	reg := e2eRegistry(t)
	agent, ok := reg.Get("pi")
	if !ok {
		t.Skip("pi is not configured")
	}
	writers := []string{"w1", "w2", "w3"}
	var lead strings.Builder
	for _, w := range writers {
		register(t, reg, w, agent)
		fmt.Fprintf(&lead, `<send to="%s">%s</send>`, w, pingPrompt)
	}
	var rounds atomic.Int32
	register(t, reg, "lead", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		if rounds.Add(1) == 1 {
			return harness.Response{Output: []byte(lead.String())}, nil
		}
		return harness.Response{Output: []byte("<done>" + string(req.Input) + "</done>")}, nil
	}))
	a, _ := e2eAssembly(t, reg)
	for _, w := range writers {
		a.Policies[w] = permission.Policy{Files: permission.Grants{{Path: ".", Access: permission.Write}}}
	}
	var mu sync.Mutex
	blocked := map[string]bool{}
	answer, err := e2eCollaborate(context.Background(), e2eBuild(t, a), "lead", "go", func(ev runner.Event) {
		if ev.Kind == "blocked" {
			mu.Lock()
			blocked[ev.Round] = true
			mu.Unlock()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(answer, `status="completed"`); got != len(writers) {
		t.Fatalf("the lead got %q: want every writer to complete", answer)
	}
	if len(blocked) != len(writers)-1 {
		t.Fatalf("%d rounds waited for write access, want %d", len(blocked), len(writers)-1)
	}
	t.Logf("all %d writers completed; %d waited their turn", len(writers), len(blocked))
}

// TestE2ECancelStopsAgent proves cancelling reaches a real agent process.
func TestE2ECancelStopsAgent(t *testing.T) {
	reg := e2eRegistry(t)
	a, _ := e2eAssembly(t, reg)
	u := e2eBuild(t, a)
	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(3*time.Second, cancel) // let the CLI get going
			began := time.Now()
			_, err := e2eCollaborate(ctx, u, name,
				"Count slowly from 1 to 500, one number per line, explaining each number in a sentence.", nil)
			if err == nil {
				t.Skip("agent finished before it could be cancelled")
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err %v, want context.Canceled", err)
			}
			if d := time.Since(began); d > 18*time.Second {
				t.Fatalf("cancellation took %v", d-3*time.Second)
			}
		})
	}
}

// TestE2ETextEvents checks that every harness reports what the model wrote as
// "text" events of its round while it runs, as plain text rather than raw CLI
// output.
func TestE2ETextEvents(t *testing.T) {
	reg := e2eRegistry(t)
	a, _ := e2eAssembly(t, reg)
	u := e2eBuild(t, a)
	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var texts []string
			if _, err := e2eCollaborate(context.Background(), u, name, pingPrompt, func(ev runner.Event) {
				if ev.Kind == harness.EventText && ev.Round != "" {
					mu.Lock()
					texts = append(texts, string(ev.Data))
					mu.Unlock()
				}
			}); err != nil {
				t.Fatal(err)
			}
			t.Logf("text events: %q", texts)
			if len(texts) == 0 {
				t.Fatal("no text events")
			}
			for _, text := range texts {
				if strings.HasPrefix(strings.TrimSpace(text), "{") {
					t.Errorf("text event looks like raw JSON: %s", text)
				}
			}
			if !strings.Contains(strings.ToUpper(strings.Join(texts, "\n")), "PONG") {
				t.Errorf("text events %q do not contain the reply PONG", texts)
			}
		})
	}
}

// TestE2EToolEvents checks that every harness reports the tools its agent
// calls, with their results, named after the agent. Codex is skipped: it
// reports no tool calls yet, and on Windows its sandbox lets it run none.
func TestE2EToolEvents(t *testing.T) {
	reg := e2eRegistry(t)
	a, root := e2eAssembly(t, reg)
	if err := os.WriteFile(filepath.Join(root, "probe.txt"), []byte("PROBE-CONTENT-42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u := e2eBuild(t, a)
	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			if name == "codex" {
				t.Skip("codex reports no tool calls yet")
			}
			var mu sync.Mutex
			var calls, results []harness.ToolCall
			var outputs []string
			if _, err := e2eCollaborate(context.Background(), u, name,
				"Use your shell tool to print the contents of the file probe.txt, then reply with what it printed.", func(ev runner.Event) {
					if ev.Kind != harness.EventTool && ev.Kind != harness.EventToolResult {
						return
					}
					if ev.Agent != name {
						t.Errorf("a %s event names agent %q, want %q", ev.Kind, ev.Agent, name)
					}
					var call harness.ToolCall
					var result harness.ToolResult
					mu.Lock()
					defer mu.Unlock()
					if ev.Kind == harness.EventTool && json.Unmarshal(ev.Data, &call) == nil {
						calls = append(calls, call)
					}
					if ev.Kind == harness.EventToolResult && json.Unmarshal(ev.Data, &result) == nil {
						results = append(results, harness.ToolCall{ID: result.ID, Name: result.Name})
						outputs = append(outputs, result.Output)
					}
				}); err != nil {
				t.Fatal(err)
			}
			for _, c := range calls {
				t.Logf("called %s %s", c.Name, c.Input)
			}
			t.Logf("results %q", outputs)
			if len(calls) == 0 || len(results) == 0 {
				t.Fatal("no tool call or no result reported")
			}
			paired := slices.ContainsFunc(results, func(r harness.ToolCall) bool {
				return slices.ContainsFunc(calls, func(c harness.ToolCall) bool { return c.ID == r.ID && c.Name == r.Name && c.Name != "" })
			})
			if !paired || !slices.ContainsFunc(outputs, func(o string) bool { return strings.Contains(o, "PROBE-CONTENT-42") }) {
				t.Fatal("want a result naming its call and holding the file's contents")
			}
		})
	}
}

// TestE2EAgentsShareWhatTheyBuildUp has a real agent record a fact in its own
// warehouse, organized however it likes, and a later collaboration of another
// agent, which may only read that warehouse, find it there. Both are pi: its
// tools run commands, and with no sandbox of its own it writes wherever it is
// told.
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
	a.Workspace = local.Workspace{Root: t.TempDir(), Trees: map[string]string{factory.WarehouseTree: warehouses}, Homes: t.TempDir()}
	a.Warehouses = map[string]string{"writer": "notes", "reader": "reader-wh"}
	a.Policies["reader"] = permission.Policy{Warehouses: permission.Grants{{Path: "notes", Access: permission.Read}}}
	u := e2eBuild(t, a)

	run := func(name, prompt string) string {
		t.Helper()
		answer, err := e2eCollaborate(context.Background(), u, name, prompt, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return answer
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
	// Whatever the agent named it, a SQLite database starts with this header.
	isDatabase := func(entry string) bool {
		data, err := os.ReadFile(filepath.Join(warehouses, "notes", strings.Split(entry, ":")[0]))
		return err == nil && bytes.HasPrefix(data, []byte("SQLite format 3\x00"))
	}
	if !slices.ContainsFunc(notes, isDatabase) {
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

// TestE2EAgentsRememberTheirConversation has a scripted lead give every real
// agent, all at once, a codeword, then ask for it back in a second message:
// each agent has to continue its conversation to know it.
func TestE2EAgentsRememberTheirConversation(t *testing.T) {
	reg := e2eRegistry(t)
	agents := reg.Names()
	var rounds atomic.Int32 // the lead's rounds follow one another
	register(t, reg, "lead", fn(func(_ context.Context, req harness.Request) (harness.Response, error) {
		var reply strings.Builder
		switch rounds.Add(1) {
		case 1:
			for _, a := range agents {
				fmt.Fprintf(&reply, `<send to="%s">Remember the codeword ORCHID-7. Reply with just OK.</send>`, a)
			}
		case 2:
			for _, a := range agents {
				fmt.Fprintf(&reply, `<send to="%s">What codeword did I give you? Reply with just the codeword.</send>`, a)
			}
		default:
			fmt.Fprintf(&reply, "<done>%s</done>", req.Input)
		}
		return harness.Response{Output: []byte(reply.String())}, nil
	}))
	a, _ := e2eAssembly(t, reg)
	answer, err := e2eCollaborate(context.Background(), e2eBuild(t, a), "lead", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(strings.ToUpper(answer), "ORCHID-7"); got != len(agents) {
		t.Fatalf("the lead collected %q from %v: want the codeword back from each", answer, agents)
	}
	t.Logf("the lead collected %q", answer)
}

// TestE2ELeadMessagesAnotherAgent has every real agent, as the lead, get a
// fact only a scripted keeper knows: it has to follow the collaboration guide
// to message the keeper, then answer the user with what it learned.
func TestE2ELeadMessagesAnotherAgent(t *testing.T) {
	reg := e2eRegistry(t)
	leads := reg.Names()
	register(t, reg, "keeper", fn(func(context.Context, harness.Request) (harness.Response, error) {
		return harness.Response{Output: []byte("The secret word is PELICAN.")}, nil
	}))
	a, _ := e2eAssembly(t, reg)
	a.Descriptions = map[string]string{"keeper": "knows the secret word"}
	for _, lead := range leads {
		p := a.Policies[lead]
		p.Contacts = []string{"keeper"}
		a.Policies[lead] = p
	}
	expectSecretWord(t, e2eBuild(t, a), leads, "Find out the secret word from another agent, then tell me what it is.")
}

// TestE2EModeratorRunsAGroupChat has every real agent moderate a group chat
// with a scripted member that knows a fact: the moderator has to give it the
// floor, then answer the user with what it said.
func TestE2EModeratorRunsAGroupChat(t *testing.T) {
	reg := e2eRegistry(t)
	moderators := reg.Names()
	register(t, reg, "keeper", fn(func(context.Context, harness.Request) (harness.Response, error) {
		return harness.Response{Output: []byte("The secret word is PELICAN.")}, nil
	}))
	a, _ := e2eAssembly(t, reg)
	a.Style = collaboration.GroupChat
	a.Descriptions = map[string]string{"keeper": "knows the secret word"}
	for _, m := range moderators {
		p := a.Policies[m]
		p.Contacts = []string{"keeper"}
		a.Policies[m] = p
	}
	expectSecretWord(t, e2eBuild(t, a), moderators, "Ask the members of the chat for the secret word, then tell me what it is.")
}

// TestE2EEntryDrivesABus has every real agent start the work on a bus: it has
// to publish a question to a topic a scripted keeper reads, then answer the
// user with what the keeper published back.
func TestE2EEntryDrivesABus(t *testing.T) {
	reg := e2eRegistry(t)
	entries := reg.Names()
	register(t, reg, "keeper", fn(func(context.Context, harness.Request) (harness.Response, error) {
		return harness.Response{Output: []byte(`<publish topic="answers">The secret word is PELICAN.</publish>`)}, nil
	}))
	a, _ := e2eAssembly(t, reg)
	a.Style = collaboration.Bus
	a.Topics = map[string]collaboration.Topic{
		"questions": {Publishers: entries, Subscribers: []string{"keeper"}},
		"answers":   {Publishers: []string{"keeper"}, Subscribers: entries},
	}
	expectSecretWord(t, e2eBuild(t, a), entries, "Find out the secret word by asking on the bus, then tell me what it is.")
}

// expectSecretWord runs a collaboration starting at each of entries, all at
// once, and checks every one answers with the secret word.
func expectSecretWord(t *testing.T, u *factory.Unit, entries []string, input string) {
	t.Helper()
	var wg sync.WaitGroup
	for _, entry := range entries {
		wg.Go(func() {
			answer, err := e2eCollaborate(context.Background(), u, entry, input, nil)
			if err != nil || !strings.Contains(strings.ToUpper(answer), "PELICAN") {
				t.Errorf("%s: answer %q, error %v: want the secret word", entry, answer, err)
				return
			}
			t.Logf("%s answered %q", entry, answer)
		})
	}
	wg.Wait()
}
