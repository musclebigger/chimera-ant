package runtime_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"knowledge/runtime"
	"knowledge/semantic"
)

// TestSubmissionsAreReadAsSemanticAgentsWriteThem: a JSON array of change
// requests, each operation a verb and its fields as the log keeps them, makes
// the change requests it says.
func TestSubmissionsAreReadAsSemanticAgentsWriteThem(t *testing.T) {
	subs, err := runtime.ParseSubmissions(`[{"base": "7", "reason": "N8 counts gyms", "evidence": ["W1/c2"],
		"ops": [{"verb": "add node", "op": {"ID": "N8", "Domain": "D-pay", "Kind": "fact", "Statement": "a count",
			"Sources": [{"Work": "W1", "Candidate": "c2"}]}},
			{"verb": "classify node", "op": {"Node": "N8", "Concept": "C-gym"}}],
		"proposals": [{"object": "N2", "task": "consolidate", "reason": "N2 counts the same"}]}]`)
	must(t, err)
	if len(subs) != 1 {
		t.Fatalf("%d submissions", len(subs))
	}
	req, err := subs[0].Request("run-1", "classifier/k")
	must(t, err)
	want := runtime.ChangeRequest{Run: "run-1", Key: "classifier/k", Base: 7, Reason: "N8 counts gyms", Evidence: []string{"W1/c2"},
		Ops: []semantic.Op{
			semantic.AddNode{ID: "N8", Domain: "D-pay", Kind: semantic.Fact, Statement: "a count", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
			semantic.ClassifyNode{Node: "N8", Concept: "C-gym"}},
		Proposals: []runtime.Proposal{{Object: "N2", Task: "consolidate", Reason: "N2 counts the same"}}}
	if fmt.Sprintf("%+v", req) != fmt.Sprintf("%+v", want) {
		t.Errorf("request %+v, want %+v", req, want)
	}
}

// TestASubmissionNotWrittenSoIsRefused: what is not a JSON array of change
// requests, a field none has, a base that is no version, a verb no operation
// has and fields not the operation's are refused, saying which.
func TestASubmissionNotWrittenSoIsRefused(t *testing.T) {
	for name, text := range map[string]string{
		"no array":        `{"base": "7"}`,
		"prose after":     `[{"base": "7"}] and that is all`,
		"unknown field":   `[{"base": "7", "reasons": "typo"}]`,
		"fenced":          "```json\n[{\"base\": \"7\"}]\n```",
		"unknown op form": `[{"base": "7", "ops": [{"verb": "relate", "fields": {}}]}]`,
	} {
		if _, err := runtime.ParseSubmissions(text); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s: %v, want it refused", name, err)
		}
	}
	for name, tc := range map[string]struct {
		sub  runtime.Submission
		says string
	}{
		"no base":         {runtime.Submission{Ops: []runtime.LoggedOp{{Verb: "relate", Op: []byte(`{}`)}}}, "base"},
		"base no version": {runtime.Submission{Base: "v7"}, "base"},
		"no operation":    {runtime.Submission{Base: "7", Proposals: []runtime.Proposal{{Object: "N1", Task: "relate"}}}, "has operations"},
		"no such verb":    {runtime.Submission{Base: "7", Ops: []runtime.LoggedOp{{Verb: "classify", Op: []byte(`{"Node": "N1"}`)}}}, `operation 1: `},
		"not its fields": {runtime.Submission{Base: "7", Ops: []runtime.LoggedOp{
			{Verb: "verify node", Op: []byte(`{"Node": "N1", "Verification": "verified"}`)},
			{Verb: "classify node", Op: []byte(`{"Node": "N1", "Domain": "D-pay"}`)}}}, "operation 2: "},
	} {
		_, err := tc.sub.Request("run-1", "k")
		if !errors.Is(err, semantic.ErrInvalid) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want it refused saying %q", name, err, tc.says)
		}
	}
}
