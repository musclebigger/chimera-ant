package tools

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestALongResultIsCutWhereTheAgentCanReadIt: a result over maxResult comes
// back cut on a character's boundary, saying how much is left out, so that
// Claude Code hands it to the agent instead of putting it in a file the
// assistant cannot read; one within it comes back whole.
func TestALongResultIsCutWhereTheAgentCanReadIt(t *testing.T) {
	if maxResult > 20<<10 {
		t.Errorf("maxResult %d: Claude Code files a result much over 10,000 tokens away from the agent", maxResult)
	}
	short := `{"ID":"N-03","Label":"欺诈统计"}`
	if got := fit([]byte(short)); got != short {
		t.Errorf("a short result: %q", got)
	}
	long := []byte(`{"Label":"` + strings.Repeat("欺", maxResult) + `"}`)
	got := fit(long)
	body, note, ok := strings.Cut(got, "\n…（结果太长")
	if !ok || !strings.Contains(note, "缩小范围再问") {
		t.Fatalf("no note of the cut: %q", got[len(got)-80:])
	}
	if len(body) > maxResult || len(body) < maxResult-utf8.UTFMax || !utf8.ValidString(body) {
		t.Errorf("cut to %d bytes, valid UTF-8 %v", len(body), utf8.ValidString(body))
	}
	if !strings.Contains(note, "后面 "+strconv.Itoa(len(long)-len(body))+" 字节") {
		t.Errorf("the note does not say what is left out: %q", note)
	}
}
