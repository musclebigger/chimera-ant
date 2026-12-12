package claudecode

import (
	"context"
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

func TestAssistantText(t *testing.T) {
	for line, want := range map[string]string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"hi "},{"type":"tool_use","name":"Read"},{"type":"text","text":"there"}]}}`: "hi there",
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`:                                                             "",
		`{"type":"user","message":{"content":[{"type":"text","text":"tool output"}]}}`:                                                               "",
		`not json`: "",
	} {
		if got := assistantText([]byte(line)); got != want {
			t.Errorf("assistantText(%s) = %q, want %q", line, got, want)
		}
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
	}
}
