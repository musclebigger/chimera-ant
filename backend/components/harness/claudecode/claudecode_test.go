package claudecode

import (
	"strings"
	"testing"
)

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
