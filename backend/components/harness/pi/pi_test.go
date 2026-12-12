package pi

import (
	"context"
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
