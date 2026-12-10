package pi

import (
	"strings"
	"testing"
)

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
