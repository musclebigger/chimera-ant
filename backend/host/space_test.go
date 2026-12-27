package main

import (
	"bufio"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// semanticSpec is a bus laid out as Semantic Agents run it: Knowledge
// Runner's entry publishes new items to a member, which publishes its change
// requests to Knowledge Runtime's intake and hears its receipts.
func semanticSpec() spec {
	return spec{
		Collaboration: collaborationSpec{Type: "bus", Entry: "runner", Topics: map[string]topicSpec{
			"nodes.new":       {Publishers: []string{"runner"}, Subscribers: []string{"member"}},
			"changes":         {Publishers: []string{"member"}, Subscribers: []string{"intake"}},
			"receipts.member": {Publishers: []string{"intake"}, Subscribers: []string{"member"}},
		}},
		Harnesses: map[string]harnessSpec{
			"runner": {Kind: "knowledge-runner"},
			"intake": {Kind: "knowledge-runtime"},
			"member": {Kind: "editor", Credential: "local", Model: "m"},
		},
	}
}

// TestSpaceInstancesStandForTheirSpace: Knowledge Runner's entry and
// Knowledge Runtime's intake call no model and take no policy, are of a bus
// alone, one each at most, neither without the other, the former its entry.
func TestSpaceInstancesStandForTheirSpace(t *testing.T) {
	creds := map[string]credential{"local": {}}
	if p := problems(semanticSpec(), testKinds, creds, nil); len(p) > 0 {
		t.Fatalf("a bus laid out as Semantic Agents run it: %q", p)
	}
	for name, tc := range map[string]struct {
		change func(*spec)
		says   string
	}{
		"a model": {func(s *spec) {
			s.Harnesses["runner"] = harnessSpec{Kind: "knowledge-runner", Credential: "local", Model: "m"}
		}, "harnesses.runner: a knowledge-runner calls no model"},
		"options": {func(s *spec) {
			s.Harnesses["intake"] = harnessSpec{Kind: "knowledge-runtime", Options: map[string]string{"effort": "high"}}
		}, "harnesses.intake: a knowledge-runtime calls no model"},
		"a prompt": {func(s *spec) {
			s.Harnesses["intake"] = harnessSpec{Kind: "knowledge-runtime", Prompt: []string{"roles/editor"}}
		}, "harnesses.intake: a knowledge-runtime calls no model"},
		"a policy": {func(s *spec) {
			s.Harnesses["runner"] = harnessSpec{Kind: "knowledge-runner", Policy: policySpec{Files: []grantSpec{{Path: "../x", Access: "x"}}}}
		}, "harnesses.runner: a knowledge-runner calls no model: it takes no credential, model, options, prompt or policy"},
		"no runner": {func(s *spec) {
			delete(s.Harnesses, "runner")
			s.Harnesses["entry"] = harnessSpec{Kind: "editor", Credential: "local", Model: "m"}
			s.Collaboration.Entry = "entry"
			s.Collaboration.Topics["nodes.new"] = topicSpec{Publishers: []string{"entry"}, Subscribers: []string{"member"}}
		}, "harnesses: a knowledge-runtime is of a space with all of knowledge-runner, knowledge-runtime"},
		"two intakes": {func(s *spec) {
			s.Harnesses["intake2"] = harnessSpec{Kind: "knowledge-runtime"}
			s.Collaboration.Topics["changes"] = topicSpec{Publishers: []string{"member"}, Subscribers: []string{"intake", "intake2"}}
		}, "one knowledge-runtime at most, not intake, intake2"},
		"two runners": {func(s *spec) {
			s.Harnesses["runner2"] = harnessSpec{Kind: "knowledge-runner"}
			s.Collaboration.Topics["nodes.new"] = topicSpec{Publishers: []string{"runner", "runner2"}, Subscribers: []string{"member"}}
		}, "one knowledge-runner at most, not runner, runner2"},
		"not the entry": {func(s *spec) {
			s.Collaboration.Entry = "member"
			s.Collaboration.Topics["nodes.new"] = topicSpec{Publishers: []string{"runner", "member"}, Subscribers: []string{"intake"}}
		}, "collaboration.entry: the knowledge-runner runner is the entry"},
		"not a bus": {func(s *spec) {
			*s = spec{Collaboration: collaborationSpec{Type: "solo", Entry: "runner"}, Harnesses: map[string]harnessSpec{"runner": {Kind: "knowledge-runner"}}}
		}, "harnesses: a knowledge-runner is only of a bus"},
	} {
		s := semanticSpec()
		tc.change(&s)
		if p := problems(s, testKinds, creds, nil); !slices.ContainsFunc(p, func(p string) bool { return strings.Contains(p, tc.says) }) {
			t.Errorf("%s: problems %q, want %q among them", name, p, tc.says)
		}
	}
}

// TestAnAssemblyOfASpaceIsNotTestRun: an assembly holding an instance its
// space provides runs only as that space, never in a test run.
func TestAnAssemblyOfASpaceIsNotTestRun(t *testing.T) {
	f := newFixture(t)
	a := f.createAssembly(semanticSpec())
	f.startTest(http.StatusBadRequest, a.ID, map[string]any{"harness": "member", "input": "go"})
}

// TestTheServiceServesSemanticAgentsTheSemanticLayer: started as
// semantic-tools, the service serves the latest semantic layer of a
// knowledge database over MCP; it serves nothing without -knowledge, nor
// with -inherited in no directory, and serves no package without -inherited.
func TestTheServiceServesSemanticAgentsTheSemanticLayer(t *testing.T) {
	db, _ := knowledgeBase(t)
	args := []string{"-knowledge", db, "-inherited", filepath.Join(t.TempDir(), "inherited.json")}
	toServer, toolsIn := io.Pipe()
	toolsOut, fromServer := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveLayer(args, toServer, fromServer) }()
	answers := bufio.NewScanner(toolsOut)
	ask := func(line string) string {
		t.Helper()
		if _, err := io.WriteString(toolsIn, line+"\n"); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, `"id"`) {
			if !answers.Scan() {
				t.Fatalf("no answer to %s: %v", line, answers.Err())
			}
			return answers.Text()
		}
		return ""
	}
	ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	ask(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if got := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"semantic_overview","arguments":{}}}`); !strings.Contains(got, "N1 [fact，D-pay，unclassified] NL issues the most") {
		t.Errorf("the overview: %s", got)
	}
	toolsIn.Close()
	if err := <-done; err != nil {
		t.Errorf("serving ended, its input ended, with %v", err)
	}
	if err := serveLayer(args[2:], io.NopCloser(strings.NewReader("")), nopWriter{io.Discard}); err == nil {
		t.Error("served without -knowledge")
	}
	if err := serveLayer(args[:2], io.NopCloser(strings.NewReader("")), nopWriter{io.Discard}); err != nil {
		t.Errorf("serving without -inherited, which names no package: %v", err)
	}
	nowhere := []string{"-knowledge", db, "-inherited", filepath.Join(t.TempDir(), "no-such-dir", "inherited.json")}
	if err := serveLayer(nowhere, io.NopCloser(strings.NewReader("")), nopWriter{io.Discard}); err == nil {
		t.Error("served with -inherited in no directory")
	}
}
