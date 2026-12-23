package pi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"harness"
	"harness/internal/envtest"
)

func TestConversation(t *testing.T) {
	sessions := (&envtest.Env{}).Path("pi/sessions")
	for _, tc := range []struct {
		conv harness.Conversation
		want []string // the session arguments
	}{
		{harness.Discard, []string{"--no-session"}},
		{harness.Keep, []string{"--session-dir", sessions}},
		{harness.Continue, []string{"--session-dir", sessions, "--continue"}},
	} {
		env := &envtest.Env{Stdout: []byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}`)}
		if _, err := (Harness{Model: "m"}).Run(context.Background(), harness.Request{Env: env, Conversation: tc.conv}); err != nil {
			t.Fatal(err)
		}
		var got []string
		for i, a := range env.Calls[0].Args {
			switch a {
			case "--no-session", "--continue":
				got = append(got, a)
			case "--session-dir":
				got = append(got, a, env.Calls[0].Args[i+1])
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("conversation %d: session arguments %q, want %q", tc.conv, got, tc.want)
		}
	}
}

// TestReport feeds the lines of a real run that called a tool, trimmed, and
// checks what is reported: the call, its result, then the reply. The tool's
// result is reported once, though it also comes as a message.
func TestReport(t *testing.T) {
	var got []string
	req := harness.Request{Events: func(ev harness.Event) { got = append(got, ev.Kind+" "+string(ev.Data)) }}
	for _, line := range []string{
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"run cat probe.txt"}]}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Need use bash tool."},{"type":"toolCall","id":"call_00_h","name":"bash","arguments":{"command":"cat probe.txt"}}],"stopReason":"toolUse"}}`,
		`{"type":"tool_execution_start","toolCallId":"call_00_h","toolName":"bash","args":{"command":"cat probe.txt"}}`,
		`{"type":"tool_execution_end","toolCallId":"call_00_h","toolName":"bash","result":{"content":[{"type":"text","text":"PROBE-CONTENT-42\n"}]},"isError":false}`,
		`{"type":"message_end","message":{"role":"toolResult","toolCallId":"call_00_h","toolName":"bash","content":[{"type":"text","text":"PROBE-CONTENT-42\n"}],"isError":false}}`,
		`{"type":"tool_execution_end","toolCallId":"call_01_w","toolName":"write","result":{"content":[{"type":"text","text":"EACCES"}]},"isError":true}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"PROBE-CONTENT-42"}],"stopReason":"stop"}}`,
		`not json`,
	} {
		report(req, []byte(line))
	}
	want := []string{
		`tool {"id":"call_00_h","name":"bash","input":{"command":"cat probe.txt"}}`,
		`tool.result {"id":"call_00_h","name":"bash","output":"PROBE-CONTENT-42\n"}`,
		`tool.result {"id":"call_01_w","name":"write","output":"EACCES","error":true}`,
		`text PROBE-CONTENT-42`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events:\n  got  %q\n  want %q", got, want)
	}
}

func TestModelsDeclareTheOutputCap(t *testing.T) {
	for maxTokens, want := range map[int]string{
		0:     `"models":[{"id":"m"}]`,
		65536: `"models":[{"id":"m","maxTokens":65536}]`,
	} {
		data, err := Harness{Model: "m", MaxTokens: maxTokens}.models()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("max tokens %d: models.json %s, want %s", maxTokens, data, want)
		}
	}
}

func TestFinalReply(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"session","version":3}`,
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"draft"}],"stopReason":"toolUse"}}`,
		`not json`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking"},{"type":"text","text":" PO"},{"type":"text","text":"NG "}],"stopReason":"stop"}}`,
		`{"type":"agent_end"}`,
	}, "\n")
	resp, err := finalReply([]byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.Output) != "PONG" {
		t.Fatalf("output %q, want PONG", resp.Output)
	}
}

func TestFinalReplyError(t *testing.T) {
	stream := `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"401 unauthorized"}}`
	if _, err := finalReply([]byte(stream)); err == nil || !strings.Contains(err.Error(), "401 unauthorized") {
		t.Fatalf("err %v, want the model error", err)
	}
}

func TestFinalReplyCutOff(t *testing.T) {
	stream := `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"half an ans"}],"stopReason":"length"}}`
	if _, err := finalReply([]byte(stream)); !errors.Is(err, harness.ErrPermanent) || !strings.Contains(err.Error(), "cut off") {
		t.Fatalf("err %v, want a permanent failure saying the reply was cut off", err)
	}
}

func TestFinalReplyMissing(t *testing.T) {
	if _, err := finalReply([]byte(`{"type":"agent_start"}`)); err == nil {
		t.Fatal("a stream without an assistant reply must fail")
	}
}

func TestDirectBypassesTheProxy(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	for _, direct := range []bool{false, true} {
		env := &envtest.Env{Stdout: []byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}`)}
		if _, err := (Harness{Model: "m", BaseURL: "https://ark.example.com/api", Direct: direct}).Run(context.Background(), harness.Request{Env: env}); err != nil {
			t.Fatal(err)
		}
		got, set := env.Calls[0].Vars["NO_PROXY"]
		if direct != set || direct && got != "ark.example.com" {
			t.Errorf("direct %v: NO_PROXY %q (set: %v)", direct, got, set)
		}
	}
}

func TestToolsAreRefused(t *testing.T) {
	env := &envtest.Env{}
	_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{Env: env, Tools: []harness.Tool{{Name: "taskenv", Command: "x"}}})
	if !errors.Is(err, harness.ErrToolsUnsupported) || !errors.Is(err, harness.ErrPermanent) || len(env.Calls) != 0 {
		t.Fatalf("%v after %d calls: want ErrToolsUnsupported, permanent, before running", err, len(env.Calls))
	}
}

// TestExclusiveToolsAreRefused: the agent's own tools cannot be taken away, so
// a run asking for that fails before running rather than keep them.
func TestExclusiveToolsAreRefused(t *testing.T) {
	env := &envtest.Env{}
	_, err := Harness{Model: "m"}.Run(context.Background(), harness.Request{Env: env, ExclusiveTools: true})
	if !errors.Is(err, harness.ErrToolsUnsupported) || !errors.Is(err, harness.ErrPermanent) || len(env.Calls) != 0 {
		t.Fatalf("%v after %d calls: want ErrToolsUnsupported, permanent, before running", err, len(env.Calls))
	}
}
