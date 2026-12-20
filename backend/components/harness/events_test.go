package harness_test

import (
	"encoding/json"
	"strings"
	"testing"

	"harness"
)

func TestEmitToolResultCutsLongOutput(t *testing.T) {
	var data []byte
	req := harness.Request{Events: func(ev harness.Event) { data = ev.Data }}
	// Three-byte runes, so that the cap falls inside one.
	long := strings.Repeat("字", harness.MaxToolOutput)
	req.EmitToolResult(harness.ToolResult{ID: "1", Name: "read", Output: long})
	var got harness.ToolResult
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Output) > harness.MaxToolOutput || !strings.HasPrefix(long, got.Output) || got.Output == "" {
		t.Fatalf("output of %d bytes: want a whole-rune prefix of at most %d", len(got.Output), harness.MaxToolOutput)
	}
	if len(got.Output)+got.Truncated != len(long) {
		t.Fatalf("kept %d bytes and says %d were left out, of %d", len(got.Output), got.Truncated, len(long))
	}
}

func TestEmitToolEventsWithoutListener(t *testing.T) {
	harness.Request{}.EmitToolCall(harness.ToolCall{ID: "1", Name: "bash", Input: json.RawMessage(`{}`)})
	harness.Request{}.EmitToolResult(harness.ToolResult{ID: "1", Name: "bash"})
}

func TestUsage(t *testing.T) {
	u := harness.Usage{InputTokens: 1, OutputTokens: 2, CacheReadTokens: 30, CacheWriteTokens: 400}
	if u.Total() != 433 {
		t.Errorf("Total = %d, want every token counted", u.Total())
	}
	var got []harness.Event
	harness.Request{Events: func(e harness.Event) { got = append(got, e) }}.EmitUsage(u)
	if len(got) != 1 || got[0].Kind != harness.EventUsage ||
		string(got[0].Data) != `{"input_tokens":1,"output_tokens":2,"cache_read_tokens":30,"cache_write_tokens":400}` {
		t.Errorf("events %+v", got)
	}
}
