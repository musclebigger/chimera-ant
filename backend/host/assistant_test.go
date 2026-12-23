package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"harness"
	"oversight/kcp/tools"
)

// assistantAgent stands in for the assistant's agent: it hands each request
// it runs to asked, says a line of text, and waits for release before it
// ends, if release is not nil.
type assistantAgent struct {
	asked   chan harness.Request
	release chan struct{}
}

func (a assistantAgent) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	a.asked <- req
	req.Emit(harness.EventText, []byte("answered"))
	if a.release != nil {
		select {
		case <-a.release:
		case <-ctx.Done():
			return harness.Response{}, ctx.Err()
		}
	}
	return harness.Response{Output: []byte("answered")}, nil
}

// withAssistant runs the assistant on agent, through a credential "cheap".
func withAssistant(t *testing.T, agent assistantAgent) func(*server) {
	return func(s *server) {
		creds, err := json.Marshal(map[string]credential{"cheap": {BaseURL: "https://cheap.example", APIKey: "k"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.credentialsPath(), creds, 0o600); err != nil {
			t.Fatal(err)
		}
		s.kinds = map[string]kind{assistantKind: {build: func(credential, string, map[string]string) harness.Harness { return agent }}}
		s.assistantConfig = assistantConfig{Credential: "cheap", Model: "cheap-model"}
	}
}

// waitFor reads the conversation's events until one of kind for question q
// comes, and returns all read until then.
func waitFor(t *testing.T, f *fixture, id, q, kind string) []event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", f.url+"/api/kcp/assistant/conversations/"+id+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var seen []event
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		seen = append(seen, e)
		if e.Task == q && e.Kind == kind {
			return seen
		}
	}
	t.Fatalf("no %s for %s in %+v", kind, q, seen)
	return nil
}

func eventKinds(events []event) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.Task+" "+e.Kind)
	}
	return out
}

// TestTheAssistantAnswersWithThePanelsToolsAlone: a person's question, with
// what they had in view, is answered by the assistant's agent run apart from
// any assembly, given the panel's tools and none of its own, its session kept
// and continued; what happens is in the conversation's events, kept across a
// restart; one question at a time, and one can be stopped.
func TestTheAssistantAnswersWithThePanelsToolsAlone(t *testing.T) {
	agent := assistantAgent{asked: make(chan harness.Request, 4)}
	f, _ := kcpFixture(t, withAssistant(t, agent))
	var status struct {
		Available bool   `json:"available"`
		Model     string `json:"model"`
	}
	f.expect(http.StatusOK, "GET", "/api/kcp/assistant", nil, &status)
	if !status.Available || status.Model != "cheap-model" {
		t.Fatalf("status: %+v", status)
	}
	var c conversationMeta
	f.expect(http.StatusCreated, "POST", "/api/kcp/assistant/conversations", map[string]any{"person": "auditor"}, &c)
	question := map[string]any{"text": "N/1 为什么成立？", "context": map[string]any{"version": 3, "focus": "N/1", "selected": map[string]any{"kind": "node", "id": "N/1"}}}
	var asked struct{ Question int }
	f.expect(http.StatusAccepted, "POST", "/api/kcp/assistant/conversations/"+c.ID+"/questions", question, &asked)
	if asked.Question != 1 {
		t.Errorf("question %d", asked.Question)
	}
	req := <-agent.asked
	input := string(req.Input)
	if !req.ExclusiveTools || len(req.Tools) != 1 || req.Tools[0].Name != "kcp" || req.Conversation != harness.Keep || req.SystemPrompt != tools.Prompt {
		t.Errorf("run with tools %+v, exclusive %v, conversation %v", req.Tools, req.ExclusiveTools, req.Conversation)
	}
	if args := req.Tools[0].Args; len(args) != 3 || args[0] != "kcp-tools" || args[1] != "-knowledge" || !filepath.IsAbs(args[2]) {
		t.Errorf("the tools' arguments %q", args)
	}
	for _, said := range []string{"历史版本 v3", "以节点 N/1 为中心", "选中了 node N/1", "N/1 为什么成立？"} {
		if !strings.Contains(input, said) {
			t.Errorf("the agent's input %q does not say %q", input, said)
		}
	}
	events := waitFor(t, f, c.ID, "q1", "state.succeeded")
	if !slices.Equal(eventKinds(events), []string{"q1 question", "q1 state.running", "q1 text", "q1 state.succeeded"}) || events[0].Data != "N/1 为什么成立？" {
		t.Errorf("events %v", eventKinds(events))
	}
	f.expect(http.StatusAccepted, "POST", "/api/kcp/assistant/conversations/"+c.ID+"/questions", map[string]any{"text": "再说说证据"}, nil)
	if req := <-agent.asked; req.Conversation != harness.Continue || !strings.Contains(string(req.Input), "读的是最新版本") {
		t.Errorf("the second question: conversation %v, input %q", req.Conversation, req.Input)
	}
	waitFor(t, f, c.ID, "q2", "state.succeeded")
	var mine, others []conversationMeta
	f.expect(http.StatusOK, "GET", "/api/kcp/assistant/conversations?person=auditor", nil, &mine)
	f.expect(http.StatusOK, "GET", "/api/kcp/assistant/conversations?person=someone", nil, &others)
	if len(mine) != 1 || mine[0].Questions != 2 || mine[0].Answering || len(others) != 0 {
		t.Errorf("conversations: %+v, %+v", mine, others)
	}

	restarted, err := newServer(f.data, filepath.Join(filepath.Dir(f.data), "unused.db"), testKinds)
	if err != nil {
		t.Fatal(err)
	}
	shutDown(t, restarted)
	again, err := restarted.assistant.get(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	kept, _, _ := again.log.since(0)
	if len(kept) != 8 || again.meta.Questions != 2 {
		t.Errorf("after a restart: %d events, %d questions", len(kept), again.meta.Questions)
	}
}

// TestTheAssistantAnswersOneQuestionAtATime: a question while one is being
// answered is refused; stopping the answer ends it as cancelled.
func TestTheAssistantAnswersOneQuestionAtATime(t *testing.T) {
	agent := assistantAgent{asked: make(chan harness.Request, 2), release: make(chan struct{})}
	f, _ := kcpFixture(t, withAssistant(t, agent))
	var c conversationMeta
	f.expect(http.StatusCreated, "POST", "/api/kcp/assistant/conversations", map[string]any{"person": "auditor"}, &c)
	f.expect(http.StatusAccepted, "POST", "/api/kcp/assistant/conversations/"+c.ID+"/questions", map[string]any{"text": "第一问"}, nil)
	<-agent.asked
	f.expect(http.StatusConflict, "POST", "/api/kcp/assistant/conversations/"+c.ID+"/questions", map[string]any{"text": "第二问"}, nil)
	f.expect(http.StatusNoContent, "POST", "/api/kcp/assistant/conversations/"+c.ID+"/cancel", map[string]any{}, nil)
	waitFor(t, f, c.ID, "q1", "state.cancelled")
	f.expect(http.StatusNotFound, "POST", "/api/kcp/assistant/conversations/none/questions", map[string]any{"text": "?"}, nil)
	f.expect(http.StatusBadRequest, "POST", "/api/kcp/assistant/conversations", map[string]any{"person": " "}, nil)
}

// TestTheAssistantWaitsForItsConfiguration: without a credential and a model
// the assistant says why it is unavailable, and asks are refused.
func TestTheAssistantWaitsForItsConfiguration(t *testing.T) {
	f, _ := kcpFixture(t)
	var status struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
	}
	f.expect(http.StatusOK, "GET", "/api/kcp/assistant", nil, &status)
	if status.Available || !strings.Contains(status.Reason, "-assistant-credential") {
		t.Errorf("status: %+v", status)
	}
	var c conversationMeta
	f.expect(http.StatusCreated, "POST", "/api/kcp/assistant/conversations", map[string]any{"person": "auditor"}, &c)
	f.expect(http.StatusServiceUnavailable, "POST", "/api/kcp/assistant/conversations/"+c.ID+"/questions", map[string]any{"text": "?"}, nil)
}

// TestTheToolsServeTheKnowledgeDatabase: the service's own executable, run
// as kcp-tools, answers the assistant's agent over MCP from the database it
// is given.
func TestTheToolsServeTheKnowledgeDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	knowledgeAt(t, path)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"kcp_object","arguments":{"kind":"node","id":"N/1"}}}` + "\n")
	var out bytes.Buffer
	if err := serveTools([]string{"-knowledge", path}, in, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `\"ID\":\"N/1\"`) || strings.Contains(out.String(), `"isError":true`) {
		t.Errorf("answered %s", out.String())
	}
	if err := serveTools(nil, strings.NewReader(""), &out); err == nil {
		t.Error("served with no database named")
	}
}
