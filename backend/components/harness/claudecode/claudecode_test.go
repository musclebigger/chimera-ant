package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"harness"
	"harness/internal/envtest"
)

func TestDirsAreAdded(t *testing.T) {
	env := &envtest.Env{Stdout: []byte(`{"type":"result","result":"ok"}`)}
	_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{
		Env:  env,
		Dirs: []harness.Dir{{Path: "/wh/mine", Write: true}, {Path: "/wh/theirs"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Claude Code needs every directory added, read-only ones included, for
	// its file tools to reach them.
	if got, want := envtest.Values(env.Calls[0].Args, "--add-dir"), []string{"/wh/mine", "/wh/theirs"}; !slices.Equal(got, want) {
		t.Fatalf("--add-dir %q, want %q", got, want)
	}
}

func TestConversation(t *testing.T) {
	for _, tc := range []struct {
		conv      harness.Conversation
		flag      string // the session flag expected, "" for none
		configDir bool   // whether the conversation has a configuration directory of its own
	}{
		{harness.Discard, "--no-session-persistence", false},
		{harness.Keep, "", true},
		{harness.Continue, "--continue", true},
	} {
		env := &envtest.Env{Stdout: []byte(`{"type":"result","result":"ok"}`)}
		if _, err := (Harness{Model: "m"}).Run(context.Background(), harness.Request{Env: env, Conversation: tc.conv}); err != nil {
			t.Fatal(err)
		}
		call := env.Calls[0]
		for _, flag := range []string{"--no-session-persistence", "--continue"} {
			if got := slices.Contains(call.Args, flag); got != (flag == tc.flag) {
				t.Errorf("conversation %d: %s present = %v", tc.conv, flag, got)
			}
		}
		if dir, ok := call.Vars["CLAUDE_CONFIG_DIR"]; ok != tc.configDir || ok && dir != env.Path("claude") {
			t.Errorf("conversation %d: CLAUDE_CONFIG_DIR = %q (set: %v)", tc.conv, dir, ok)
		}
	}
}

func TestFinalResult(t *testing.T) {
	stream := `{"type":"system","subtype":"init","session_id":"s1"}
{"type":"assistant","message":{"role":"assistant"}}
{"type":"result","subtype":"success","is_error":false,"result":"the answer"}
`
	resp, err := finalResult([]byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.Output) != "the answer" {
		t.Fatalf("output %q, want %q", resp.Output, "the answer")
	}
}

// TestReport feeds the lines of a real run that called a tool, trimmed, and
// checks what is reported: the call, its result named after the call, the
// reply, then the tokens the run used, when told. Results come as a string, or
// as a list of parts.
func TestReport(t *testing.T) {
	var got []string
	report := reporter(harness.Request{Events: func(ev harness.Event) { got = append(got, ev.Kind+" "+string(ev.Data)) }})
	for _, line := range []string{
		`{"type":"system","subtype":"init"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"run it"}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"call_00_z","name":"PowerShell","input":{"command":"cat probe.txt"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"call_00_z","type":"tool_result","content":"PROBE-CONTENT-42","is_error":false}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"reading "},{"type":"tool_use","id":"call_01_r","name":"Read","input":{"file_path":"a.txt"}}]}}`,
		`{"type":"user","message":{"content":[{"tool_use_id":"call_01_r","type":"tool_result","content":[{"type":"text","text":"no such file"}],"is_error":true}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"PROBE-CONTENT-42"}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"PROBE-CONTENT-42","usage":{"input_tokens":120,"cache_creation_input_tokens":3000,"cache_read_input_tokens":9000,"output_tokens":45}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"no usage told"}`,
		`not json`,
	} {
		report([]byte(line))
	}
	want := []string{
		`tool {"id":"call_00_z","name":"PowerShell","input":{"command":"cat probe.txt"}}`,
		`tool.result {"id":"call_00_z","name":"PowerShell","output":"PROBE-CONTENT-42"}`,
		`text reading`,
		`tool {"id":"call_01_r","name":"Read","input":{"file_path":"a.txt"}}`,
		`tool.result {"id":"call_01_r","name":"Read","output":"no such file","error":true}`,
		`text PROBE-CONTENT-42`,
		`usage {"input_tokens":120,"output_tokens":45,"cache_read_tokens":9000,"cache_write_tokens":3000}`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events:\n  got  %q\n  want %q", got, want)
	}
}

func TestFinalResultError(t *testing.T) {
	stream := `{"type":"system","subtype":"init"}
{"type":"result","is_error":true,"result":"401 unauthorized"}
`
	if _, err := finalResult([]byte(stream)); err == nil || !strings.Contains(err.Error(), "401 unauthorized") {
		t.Fatalf("err %v, want it to carry the reported error", err)
	}
}

func TestFinalResultMissing(t *testing.T) {
	// Non-JSON lines (such as stderr that leaked in) and non-result events are
	// skipped; with no result event at all, the run has no reply.
	stream := `[claude-code:unrecognized_model] {"model":"x"}
{"type":"system","subtype":"init"}
`
	if _, err := finalResult([]byte(stream)); err == nil {
		t.Fatal("want an error when no result event is present")
	}
}

func TestDirectBypassesTheProxy(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	for _, direct := range []bool{false, true} {
		env := &envtest.Env{Stdout: []byte(`{"type":"result","result":"ok"}`)}
		if _, err := (Harness{Model: "m", BaseURL: "https://ark.example.com/api", Direct: direct}).Run(context.Background(), harness.Request{Env: env}); err != nil {
			t.Fatal(err)
		}
		got, set := env.Calls[0].Vars["NO_PROXY"]
		if direct != set || direct && got != "ark.example.com" {
			t.Errorf("direct %v: NO_PROXY %q (set: %v)", direct, got, set)
		}
		// Claude Code reaches api.anthropic.com too, through the proxy, for
		// what a run does not need; going direct, it does not.
		if off := env.Calls[0].Vars["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"]; direct != (off == "1") {
			t.Errorf("direct %v: nonessential traffic off %q", direct, off)
		}
	}
}

// TestToolsAreGivenOverMCP: each tool server goes into an MCP config of its
// own, only those servers are loaded, and every tool of each is allowed.
func TestToolsAreGivenOverMCP(t *testing.T) {
	env := &envtest.Env{Stdout: []byte(`{"type":"result","result":"ok"}`)}
	_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{
		Env: env,
		Tools: []harness.Tool{
			{Name: "taskenv", Command: "/bin/taskenv", Args: []string{"/data/dabstep"}, Env: map[string]string{"LIMIT": "200"}},
			{Name: "notes", Command: "/bin/notes"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	args := env.Calls[0].Args
	if got := envtest.Values(args, "--mcp-config"); !slices.Equal(got, []string{"scratch/mcp.json"}) {
		t.Fatalf("--mcp-config %q", got)
	}
	if !slices.Contains(args, "--strict-mcp-config") {
		t.Errorf("args %q: want only the given servers loaded", args)
	}
	if got := envtest.Values(args, "--allowedTools"); !slices.Equal(got, []string{"mcp__taskenv,mcp__notes"}) {
		t.Errorf("--allowedTools %q", got)
	}
	var config struct {
		MCPServers map[string]struct {
			Type, Command string
			Args          []string
			Env           map[string]string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(env.Files["mcp.json"], &config); err != nil {
		t.Fatal(err)
	}
	s := config.MCPServers["taskenv"]
	if s.Type != "stdio" || s.Command != "/bin/taskenv" || !slices.Equal(s.Args, []string{"/data/dabstep"}) || s.Env["LIMIT"] != "200" {
		t.Errorf("taskenv server %+v", s)
	}
	if n := config.MCPServers["notes"]; n.Command != "/bin/notes" || n.Args == nil {
		t.Errorf("notes server %+v: want its command and an empty argument list", n)
	}
}

func TestNoToolsNoMCP(t *testing.T) {
	env := &envtest.Env{Stdout: []byte(`{"type":"result","result":"ok"}`)}
	if _, err := (Harness{Model: "m"}).Run(context.Background(), harness.Request{Env: env}); err != nil {
		t.Fatal(err)
	}
	if args := env.Calls[0].Args; slices.Contains(args, "--mcp-config") || slices.Contains(args, "--allowedTools") {
		t.Fatalf("args %q: a run without tools loads none", args)
	}
}

func TestMalformedToolsFail(t *testing.T) {
	for what, tools := range map[string][]harness.Tool{
		"bad name":  {{Name: "task env", Command: "x"}},
		"same name": {{Name: "a", Command: "x"}, {Name: "a", Command: "y"}},
	} {
		env := &envtest.Env{}
		_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{Env: env, Tools: tools})
		if !errors.Is(err, harness.ErrPermanent) || len(env.Calls) != 0 {
			t.Errorf("%s: %v after %d calls: want a permanent failure before running", what, err, len(env.Calls))
		}
	}
}

// TestExclusiveToolsTakeTheAgentsOwnAway: a run given its tools exclusively
// has none of Claude Code's built-in tools; one without keeps them.
func TestExclusiveToolsTakeTheAgentsOwnAway(t *testing.T) {
	for _, exclusive := range []bool{true, false} {
		env := &envtest.Env{Stdout: []byte(`{"type":"result","result":"ok"}`)}
		_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{
			Env: env, Tools: []harness.Tool{{Name: "kcp", Command: "/bin/kcp"}}, ExclusiveTools: exclusive,
		})
		if err != nil {
			t.Fatal(err)
		}
		got := envtest.Values(env.Calls[0].Args, "--tools")
		if exclusive && !slices.Equal(got, []string{""}) {
			t.Errorf("exclusive: --tools %q, want none of the built-in tools", got)
		}
		if !exclusive && got != nil {
			t.Errorf("not exclusive: --tools %q", got)
		}
	}
}
