package runtime

import (
	"fmt"
	"testing"
)

// TestAConflictLoggedBeforeItWasFlaggedIsAConflict: a request rejected for
// a conflict before rejections were flagged as such, its result saying so,
// is a conflicting correction.
func TestAConflictLoggedBeforeItWasFlaggedIsAConflict(t *testing.T) {
	legacy := &Request{Kind: Correction, Status: Rejected, Result: fmt.Errorf("%w: node N1 was changed by version 4, after base version 2", ErrConflict).Error()}
	if got := correctionStatus(legacy, ""); got != CorrectionConflicting {
		t.Errorf("a conflict logged before it was flagged: %s", got)
	}
	if got := correctionStatus(&Request{Kind: Correction, Status: Rejected, Result: "semantic: invalid: no"}, ""); got != CorrectionRefused {
		t.Errorf("a refusal: %s", got)
	}
}
