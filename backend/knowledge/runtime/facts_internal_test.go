package runtime

import (
	"fmt"
	"testing"
)

// TestFactsCountAConflictLoggedBeforeItWasFlagged: a request rejected for a
// conflict before rejections were flagged as such, its result saying so, is
// counted a conflict.
func TestFactsCountAConflictLoggedBeforeItWasFlagged(t *testing.T) {
	legacy := &Request{Kind: Organization, Status: Rejected, Ops: []LoggedOp{{Verb: "merge nodes"}},
		Result: fmt.Errorf("%w: node N1 was changed by version 4, after base version 2", ErrConflict).Error()}
	refused := &Request{Kind: Organization, Status: Rejected, Ops: []LoggedOp{{Verb: "merge nodes"}}, Result: "semantic: invalid: no"}
	got := requestFacts([]*Request{legacy, refused})
	if len(got) != 1 || got[0].Rejected != 2 || got[0].Conflicted != 1 {
		t.Errorf("facts %+v: want two rejected, one of them a conflict", got)
	}
}
