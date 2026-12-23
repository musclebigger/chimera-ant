package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
	"oversight/kcp"
	"oversight/kcp/tools"
)

// panel is a semantic layer with a classified node read from a field.
func panel(t *testing.T) *kcp.Panel {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	t.Cleanup(func() { rt.Close() })
	ctx := context.Background()
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "merchant", Version: "v1"}
	if err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}, "W1", "T1",
		[]production.Candidate{{ID: "c1", Kind: semantic.Entity, Statement: "merchant Crossfit_Hanna", Fields: []production.Field{field}}},
		production.Acceptance{Task: "T1", Worker: "worker-1", By: "task-lead"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Submit(ctx, semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "organizer"}, runtime.ChangeRequest{Key: "k", Reason: "organize",
		Ops: []semantic.Op{
			semantic.CreateDomain{ID: "D-pay", Name: "payments"},
			semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid"},
			semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Entity, Statement: "Crossfit_Hanna", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
			semantic.ClassifyNode{Node: "N1", Concept: "C-merchant"},
		}}); err != nil {
		t.Fatal(err)
	}
	return kcp.New(rt)
}

// session sends the requests, a line each, and returns the answers by ID.
func session(t *testing.T, p *kcp.Panel, requests ...string) map[string]map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := tools.Serve(context.Background(), p, strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	answers := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var a map[string]any
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		answers[string(mustJSON(t, a["id"]))] = a
	}
	return answers
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// text is the text a tool call answered with, and whether it is an error.
func text(t *testing.T, a map[string]any) (string, bool) {
	t.Helper()
	result, ok := a["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", a)
	}
	parts := result["content"].([]any)
	return parts[0].(map[string]any)["text"].(string), result["isError"] == true
}

// TestTheAssistantGetsWhatAPersonCanDo: the server answers MCP's handshake,
// lists the panel's tools and nothing else, reads the layer through them,
// and answers notifications with nothing.
func TestTheAssistantGetsWhatAPersonCanDo(t *testing.T) {
	answers := session(t, panel(t),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"kcp_object","arguments":{"kind":"node","id":"N1"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"kcp_find","arguments":{"kind":"node","concept":"C-merchant"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"kcp_object","arguments":{"kind":"node","id":"N9"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"run_shell","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"kcp_object","arguments":{"kind":"node","id":"N1","version":0}}}`,
	)
	if len(answers) != 8 {
		t.Fatalf("%d answers to 8 requests and a notification: %v", len(answers), answers)
	}
	init := answers["1"]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || init["capabilities"].(map[string]any)["tools"] == nil {
		t.Errorf("initialize: %v", init)
	}
	var names []string
	for _, tl := range answers["2"]["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tl.(map[string]any)["name"].(string))
		// A client takes the list only if every schema in it is well formed:
		// Claude Code refuses all the tools for one whose properties are null.
		if bad := malformed(tl.(map[string]any)["inputSchema"]); bad != "" {
			t.Errorf("%s: %s", names[len(names)-1], bad)
		}
	}
	want := []string{"kcp_overview", "kcp_find", "kcp_object", "kcp_graph", "kcp_diff", "kcp_corrections", "kcp_contracts", "kcp_propose_correction"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("tools %v", names)
	}
	if got, isErr := text(t, answers["3"]); isErr || !strings.Contains(got, `"Fields":[{"Source":"payments","Type":"database","Name":"merchant"`) || !strings.Contains(got, "C-merchant") {
		t.Errorf("N1: %s", got)
	}
	if got, isErr := text(t, answers["4"]); isErr || !strings.Contains(got, `"ID":"N1"`) || strings.Contains(got, "Sources") {
		t.Errorf("the merchants, a line each: %s", got)
	}
	if got, isErr := text(t, answers["5"]); !isErr || !strings.Contains(got, "N9") {
		t.Errorf("a node never made: %s, error %v", got, isErr)
	}
	if answers["6"]["error"] == nil || answers["7"]["error"] == nil {
		t.Errorf("a tool or method there is none of: %v, %v", answers["6"], answers["7"])
	}
	if got, isErr := text(t, answers["8"]); !isErr || !strings.Contains(got, "N1") {
		t.Errorf("N1 at version 0, before it was made: %s", got)
	}
}

// malformed says what in a JSON schema is not as JSON Schema has it: an
// object schema whose properties are not an object, at any depth.
func malformed(schema any) string {
	s, ok := schema.(map[string]any)
	if !ok {
		return fmt.Sprintf("a schema that is not an object: %v", schema)
	}
	if p, has := s["properties"]; has {
		properties, ok := p.(map[string]any)
		if !ok {
			return fmt.Sprintf("properties %v", p)
		}
		for name, property := range properties {
			if bad := malformed(property); bad != "" {
				return name + ": " + bad
			}
		}
	}
	if items, has := s["items"]; has {
		if bad := malformed(items); bad != "" {
			return "items: " + bad
		}
	}
	return ""
}

// TestAProposalIsCheckedAndNotSubmitted: a proposal well formed comes back to
// be reviewed, and the layer is as it was; one of no type, operations its
// type does not take, or without a reason is refused, saying why.
func TestAProposalIsCheckedAndNotSubmitted(t *testing.T) {
	p := panel(t)
	call := func(id int, proposal string) string {
		return `{"jsonrpc":"2.0","id":` + string(mustJSON(t, id)) + `,"method":"tools/call","params":{"name":"kcp_propose_correction","arguments":` + proposal + `}}`
	}
	answers := session(t, p,
		call(1, `{"type":"verification","target":{"kind":"node","id":"N1"},"ops":[{"verb":"verify node","op":{"Node":"N1","Verification":"refuted"}}],"reason":"no such club","evidence":["E1"]}`),
		call(2, `{"type":"approval","target":{"kind":"node","id":"N1"},"ops":[{"verb":"verify node","op":{"Node":"N1"}}],"reason":"r"}`),
		call(3, `{"type":"verification","target":{"kind":"node","id":"N1"},"ops":[{"verb":"merge nodes","op":{"Into":"N1","Nodes":[]}}],"reason":"r"}`),
		call(4, `{"type":"verification","target":{"kind":"node","id":"N1"},"ops":[{"verb":"verify node","op":{"Node":"N1"}}]}`),
		call(5, `{"type":"verification","target":{"kind":"node","id":"N1"},"ops":[{"verb":"verify node","op":{"Node":"N1","Approved":true}}],"reason":"r"}`),
	)
	if got, isErr := text(t, answers["1"]); isErr || !strings.Contains(got, `"proposed"`) || !strings.Contains(got, "人点提交才生效") {
		t.Errorf("a proposal well formed: %s", got)
	}
	for _, id := range []string{"2", "3", "4", "5"} {
		if got, isErr := text(t, answers[id]); !isErr {
			t.Errorf("proposal %s taken: %s", id, got)
		}
	}
	records, err := p.Corrections(context.Background(), runtime.CorrectionFilter{})
	if err != nil || len(records) != 0 {
		t.Errorf("a proposal submitted something: %+v, %v", records, err)
	}
	d, err := p.Object(context.Background(), semantic.KindNode, "N1", runtime.Latest)
	if err != nil || d.Object.(*semantic.Node).Verification != "" {
		t.Errorf("N1 after proposals: %+v, %v", d.Object, err)
	}
}

// TestThePromptSaysTheAssistantProposesOnly: the assistant is told it serves
// the person and that what it proposes takes effect only once they submit it.
func TestThePromptSaysTheAssistantProposesOnly(t *testing.T) {
	for _, must := range []string{"kcp_propose_correction", "人会检查，点提交才", "依据的对象 ID"} {
		if !strings.Contains(tools.Prompt, must) {
			t.Errorf("the prompt does not say %q", must)
		}
	}
}
