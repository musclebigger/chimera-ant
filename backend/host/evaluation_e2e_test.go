package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"entry/taskboard"
	"entry/taskpack"
	"oversight/agenttrace"
	"semanticagents"
)

// TestE2ETaskBoardEvaluates runs the service as it is run: its prompt
// fragments are the drafts the blueprint keeps (blueprint/sediment/prompts),
// and three assemblies drafted and published through its API lay out the Task
// Agents, the Worker groups and Semantic Agents. Started again on them, and
// on the real harbor command FUWALLS_HARBOR names, it takes a DABstep task
// submitted to the Task Board, hands it over to the Evaluation, where agents
// on real models (Claude Code, the reviewer Codex, as backend/.env
// configures) answer it, and the task's verifier scores the answer, in
// Docker. The board shows the task scored. The service's data is kept under
// .runs/<test>/<time>/.
func TestE2ETaskBoardEvaluates(t *testing.T) { testE2ETaskBoardEvaluates(t, false) }

func TestE2ETaskBoardEvaluatesBrowser(t *testing.T) {
	if os.Getenv("FUWALLS_BROWSER") == "" {
		t.Skip("FUWALLS_BROWSER enables the real Edge browser test; build frontend first")
	}
	testE2ETaskBoardEvaluates(t, true)
}

func testE2ETaskBoardEvaluates(t *testing.T, browser bool) {
	env := readEnvFile(t, "../.env")
	for _, key := range []string{"CC_BASE_URL", "CC_MODEL", "CC_API_KEY", "CODEX_BASE_URL", "CODEX_MODEL", "CODEX_API_KEY"} {
		if env[key] == "" {
			t.Skipf("%s is empty in backend/.env", key)
		}
	}
	for _, cli := range []string{"claude", "codex"} {
		if _, err := exec.LookPath(cli); err != nil {
			t.Skipf("the %s CLI is not on PATH", cli)
		}
	}
	harbor := os.Getenv("FUWALLS_HARBOR")
	if harbor == "" {
		t.Skip("FUWALLS_HARBOR does not name the harbor command")
	}
	task, err := filepath.Abs(filepath.Join("..", "entry", "packages", "dabstep", "task-5"))
	if err != nil {
		t.Fatal(err)
	}
	if err := taskpack.Verify(task); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("DABstep is not downloaded (cd ../entry && go run ./cmd/fetch dabstep): %v", err)
	} else if err != nil {
		t.Fatal(err)
	}

	data, err := filepath.Abs(filepath.Join(".runs", t.Name(), time.Now().Format("20060102-150405")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	creds := map[string]credential{
		"claude": {BaseURL: env["CC_BASE_URL"], APIKey: env["CC_API_KEY"], Direct: env["CC_DIRECT"] == "true"},
		"codex":  {BaseURL: env["CODEX_BASE_URL"], APIKey: env["CODEX_API_KEY"], Direct: env["CODEX_DIRECT"] == "true"},
	}
	credsJSON, err := json.Marshal(creds)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "credentials.json"), credsJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "host.exe")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build the service: %v\n%s", err, out)
	}

	// Drafted and published as people do, through the API.
	svc := startService(t, bin, data)
	putFragments(t, svc, filepath.Join("..", "..", "blueprint", "sediment", "prompts"))
	claude := func(prompt ...string) harnessSpec {
		return harnessSpec{Kind: "claude-code", Credential: "claude", Model: env["CC_MODEL"], Prompt: prompt,
			Policy: policySpec{Files: []grantSpec{{Path: ".", Access: "read"}}}}
	}
	described := func(h harnessSpec, description string) harnessSpec {
		h.Description = description
		return h
	}
	reviewer := harnessSpec{Kind: "codex", Credential: "codex", Model: env["CODEX_MODEL"], Prompt: []string{"task/reviewer"},
		Options:     map[string]string{"wire_api": env["CODEX_WIRE_API"]},
		Description: "方向复核：交回决定之前，核对它是否朝着答对题目推进",
		Policy:      policySpec{Files: []grantSpec{{Path: ".", Access: "read"}}}}
	if reviewer.Options["wire_api"] == "" {
		reviewer.Options = nil
	}
	taskAgents := svc.publish(spec{
		Concurrency:   4,
		Collaboration: collaborationSpec{Type: "group_chat", Entry: "task-lead"},
		Harnesses: map[string]harnessSpec{
			"task-lead":  claude("task/moderator"),
			"asker":      described(claude("task/asker"), "问数：提出接下来要问语义层什么"),
			"tracker":    described(claude("task/tracker"), "任务追踪：已派任务的覆盖与缺口"),
			"dispatcher": described(claude("task/dispatcher"), "派发：提出本轮派发方案"),
			"reviewer":   reviewer,
		},
	})
	workers := svc.publish(spec{
		Collaboration: collaborationSpec{Type: "solo", Entry: "worker"},
		Harnesses:     map[string]harnessSpec{"worker": claude("worker/node")},
	})
	semantic := svc.publish(semanticAgents(claude, described))
	svc.stop()

	svc = startService(t, bin, data, "-task-agents", taskAgents, "-workers", workers, "-semantic", semantic, "-harbor", harbor)
	defer svc.stop()
	var board boardView
	svc.call("GET", "/api/taskboard/submissions", nil, &board)
	if !board.Evaluation {
		t.Fatal("the board says it hands no task over")
	}
	var sub taskboard.Submission
	var finishBrowser func()
	if browser {
		sub, finishBrowser = browserSubmit(t, svc, data, zipped(t, task, "task-5"))
	} else {
		sub = svc.submit(zipped(t, task, "task-5"))
	}
	started := time.Now()
	deadline := started.Add(2 * time.Hour)
	var watched chan watching
	for {
		svc.call("GET", "/api/taskboard/submissions/"+sub.ID, nil, &sub)
		// Watched from the moment it is handed over, as a person would.
		if id := sub.Tasks[0].Evaluation; id != "" && watched == nil {
			watched = make(chan watching, 1)
			go func() { watched <- watch(svc.url, id, 20) }()
		}
		if s := sub.Tasks[0].State; s == taskboard.Scored || s == taskboard.Unscored || s == taskboard.Failed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the task is still %s after %s", sub.Tasks[0].State, time.Since(started).Round(time.Second))
		}
		time.Sleep(10 * time.Second)
	}
	if finishBrowser != nil {
		finishBrowser()
	}
	got := sub.Tasks[0]
	want, err := os.ReadFile(filepath.Join(task, "tests", "answer.txt"))
	if err != nil {
		t.Fatal(err)
	}
	reward := "none"
	if got.Reward != nil {
		reward = fmt.Sprint(*got.Reward)
	}
	t.Logf("%s ended %s after %s: answered %q (want %q), reward %s; %s; kept in %s", got.Name, got.State,
		time.Since(started).Round(time.Second), got.Answer, strings.TrimSpace(string(want)), reward, got.Reason, data)
	if got.State != taskboard.Scored || got.Reward == nil {
		t.Errorf("the task ended %s: want it scored (%s)", got.State, got.Reason)
	}
	kept := filepath.Join(data, "evaluations", sub.ID, got.Evaluation)
	for _, name := range []string{"result.json", eventsFile} {
		if _, err := os.Stat(filepath.Join(kept, name)); err != nil {
			t.Errorf("the Evaluation kept no %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(data, "evaluations", sub.ID, "knowledge.db")); err != nil {
		t.Errorf("the submission has no knowledge database: %v", err)
	}

	// Watched as it ran, the stream dropped and resumed: nothing missed or
	// repeated, and the record read after is the same. The Evaluation
	// stands where the board says; its three spaces and Task Agents' tasks
	// are seen.
	var w watching
	select {
	case w = <-watched:
	case <-time.After(time.Minute):
		t.Fatal("the stream watched did not end with the Evaluation")
	}
	if w.err != nil {
		t.Fatalf("watching: %v", w.err)
	}
	for i, e := range w.events {
		if e.Seq != i+1 || e.Evaluation != got.Evaluation {
			t.Fatalf("watched event %d is %d of %q", i, e.Seq, e.Evaluation)
		}
	}
	if w.end.State != recordComplete || w.end.Events != len(w.events) {
		t.Errorf("the watched stream ended %+v after %d events", w.end, len(w.events))
	}
	var v evaluationView
	svc.call("GET", "/api/evaluations/"+got.Evaluation, nil, &v)
	if v.State != got.State || v.Record.State != recordComplete || v.Record.Events != len(w.events) {
		t.Errorf("the Evaluation seen: %s, record %+v; the board says %s", v.State, v.Record, got.State)
	}
	seen := map[string]agenttrace.Space{}
	for _, sp := range v.Summary.Spaces {
		seen[sp.Space] = sp
	}
	for _, space := range []string{spaceTaskAgents, spaceWorkers, spaceSemantic} {
		if len(seen[space].Collaborations) == 0 {
			t.Errorf("no collaboration of %s seen: %+v", space, v.Summary)
		}
	}
	if len(seen[spaceTaskAgents].Tasks) == 0 {
		t.Errorf("no task of Task Agents seen: %+v", seen[spaceTaskAgents])
	}
	after, end := ending(t, stream(t, context.Background(), svc.url, got.Evaluation, ""))
	if !sameEvents(after, w.events) || end.State != recordComplete {
		t.Errorf("read after: %d events, %+v; watched %d", len(after), end, len(w.events))
	}
	t.Logf("watched %d events, the stream dropped after 20 and resumed; %d spaces, %d tasks of Task Agents",
		len(w.events), len(v.Summary.Spaces), len(seen[spaceTaskAgents].Tasks))
}

// watching is what watch saw.
type watching struct {
	events []agenttrace.Event
	end    recordView
	err    error
}

// watch watches the Evaluation id at url to the end of its stream, dropping
// the stream after drop events and resuming it from the last one's place.
func watch(url, id string, drop int) (w watching) {
	read := func(cursor string, most int) (bool, error) {
		req, err := http.NewRequest(http.MethodGet, url+"/api/evaluations/"+id+"/events", nil)
		if err != nil {
			return false, err
		}
		if cursor != "" {
			req.Header.Set("Last-Event-ID", cursor)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false, fmt.Errorf("events after %q: %s", cursor, resp.Status)
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(nil, 64<<20)
		var name string
		for n := 0; sc.Scan(); {
			line := sc.Text()
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				name = v
			}
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			if name == "end" {
				return true, json.Unmarshal([]byte(data), &w.end)
			}
			var e agenttrace.Event
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				return false, err
			}
			w.events = append(w.events, e)
			if n++; n == most {
				return false, nil
			}
		}
		return false, fmt.Errorf("the stream after %q broke off: %v", cursor, sc.Err())
	}
	ended, err := read("", drop)
	if err == nil && !ended {
		_, err = read(strconv.Itoa(len(w.events)), -1)
	}
	w.err = err
	return w
}

// semanticAgents lays Semantic Agents out by their convention
// (semanticagents.Conventional), as they were run on real models before:
// one Semantic Agent, its prompt the protocol and every task's contract, each
// member given its task by the topic it subscribes to; what a member finds
// wakes the next.
func semanticAgents(claude func(...string) harnessSpec, described func(harnessSpec, string) harnessSpec) spec {
	prompt := []string{"semantic/protocol"}
	for _, task := range []string{"classify", "consolidate", "relate", "abstract", "verify"} {
		prompt = append(prompt, semanticagents.TaskContracts[task].Prompt)
	}
	given := map[string]string{"classifier": "classify", "consolidator": "consolidate", "relater": "relate", "abstractor": "abstract", "verifier": "verify"}
	members := slices.Sorted(maps.Keys(given))
	topics := map[string]topicSpec{
		"nodes.new":        {Publishers: []string{"runner-entry"}, Subscribers: []string{"classifier", "consolidator"}},
		"nodes.classified": {Publishers: []string{"classifier"}, Subscribers: []string{"consolidator", "relater"}},
		"nodes.merged":     {Publishers: []string{"consolidator"}, Subscribers: []string{"relater"}},
		"relations.found":  {Publishers: []string{"relater"}, Subscribers: []string{"abstractor"}},
		"changes":          {Publishers: members, Subscribers: []string{"runtime-intake"}},
	}
	for m, task := range given {
		topics["tasks."+task] = topicSpec{Publishers: []string{"runner-entry"}, Subscribers: []string{m}}
		topics["receipts."+m] = topicSpec{Publishers: []string{"runtime-intake"}, Subscribers: []string{m}}
	}
	return spec{
		Concurrency:   8,
		Collaboration: collaborationSpec{Type: "bus", Entry: "runner-entry", Topics: topics},
		Harnesses: map[string]harnessSpec{
			"runner-entry":   {Kind: "knowledge-runner", Description: "Knowledge Runner：按层把要组织的对象放上总线"},
			"runtime-intake": {Kind: "knowledge-runtime", Description: "Knowledge Runtime：校验变更请求并使之生效，被拒的告诉提交者"},
			"classifier":     described(claude(prompt...), "分类：把节点映射到概念，必要时提出新概念"),
			"consolidator":   described(claude(prompt...), "归并：处理重复、同义、矛盾的节点"),
			"relater":        described(claude(prompt...), "关联：识别对象之间的关系"),
			"abstractor":     described(claude(prompt...), "抽象：组织更高层的语义结构"),
			"verifier":       described(claude(prompt...), "复核：重新验证来源变化影响到的对象"),
		},
	}
}

// service is the service, started as its executable.
type service struct {
	t      *testing.T
	url    string
	cmd    *exec.Cmd
	exited chan error // gets how it exited, once it has
}

// startService starts the service's executable bin with args, and waits until
// it serves. Its data directory, data, is given to it relative to this
// directory, as people give it.
func startService(t *testing.T, bin, data string, args ...string) *service {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(here, data)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, append([]string{"-addr", addr, "-data", rel}, args...)...)
	logFile, err := os.OpenFile(filepath.Join(data, "service.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logFile.Close() })
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &service{t: t, url: "http://" + addr, cmd: cmd, exited: make(chan error, 1)}
	go func() { s.exited <- cmd.Wait() }()
	deadline := time.After(time.Minute)
	for {
		if resp, err := http.Get(s.url + "/api/kinds"); err == nil {
			resp.Body.Close()
			return s
		}
		select {
		case err := <-s.exited:
			t.Fatalf("the service exited: %v (see %s)", err, logFile.Name())
		case <-deadline:
			s.stop()
			t.Fatalf("the service did not serve within a minute (see %s)", logFile.Name())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// stop ends the service, once.
func (s *service) stop() {
	if s.exited == nil {
		return
	}
	s.cmd.Process.Kill()
	<-s.exited
	s.exited = nil
}

// call sends a JSON request, fails unless it succeeds, and decodes the JSON
// response into out, if not nil.
func (s *service) call(method, path string, body, out any) {
	s.t.Helper()
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, s.url+path, r)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	s.do(req, out)
}

func (s *service) do(req *http.Request, out any) {
	s.t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	if resp.StatusCode >= 300 {
		s.t.Fatalf("%s %s: %s %s", req.Method, req.URL.Path, resp.Status, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			s.t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
		}
	}
}

// publish drafts the assembly sp describes, publishes it and returns its ID.
func (s *service) publish(sp spec) string {
	s.t.Helper()
	var a assembly
	s.call("POST", "/api/assemblies", assemblyBody{Name: "e2e", Spec: sp}, &a)
	s.call("POST", "/api/assemblies/"+a.ID+"/publish", nil, &a)
	return a.ID
}

// submit submits a zip to the Task Board.
func (s *service) submit(zip []byte) taskboard.Submission {
	s.t.Helper()
	req, err := http.NewRequest("POST", s.url+"/api/taskboard/submissions?by=e2e", bytes.NewReader(zip))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/zip")
	var sub taskboard.Submission
	s.do(req, &sub)
	return sub
}

// putFragments puts every Markdown file under dir as the fragment its path
// names: semantic/protocol.md is semantic/protocol.
func putFragments(t *testing.T, s *service, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		s.call("PUT", "/api/prompts/"+strings.TrimSuffix(filepath.ToSlash(rel), ".md"), map[string]string{"text": string(text)}, nil)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
