package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"knowledge/semantic"
)

// Submission is a change request as Semantic Agents write it (#53): the
// semantic version they read, why they ask, what they rest on, the
// operations, each as the log keeps it, a verb and its fields, and what they
// propose to organize next.
type Submission struct {
	Base      string
	Reason    string
	Evidence  []string
	Ops       []LoggedOp
	Proposals []Proposal
}

// ParseSubmissions reads text as Semantic Agents write their change
// requests: a JSON array of submissions, and nothing else. A field no
// submission has is refused, so that a misspelt one is not lost.
func ParseSubmissions(text string) ([]Submission, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.DisallowUnknownFields()
	var subs []Submission
	if err := dec.Decode(&subs); err != nil {
		return nil, fmt.Errorf("%w: change requests are a JSON array of them: %v", semantic.ErrInvalid, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("%w: change requests are a JSON array of them, and nothing follows it", semantic.ErrInvalid)
	}
	return subs, nil
}

// Request returns the change request s is, of run, with no key yet: its
// submitter keys it. A request
// with no operation is refused: what it proposes comes with the changes it
// follows from.
func (s Submission) Request(run string) (ChangeRequest, error) {
	base, err := ParseVersion(s.Base)
	if err != nil {
		return ChangeRequest{}, fmt.Errorf("base: %w", err)
	}
	if len(s.Ops) == 0 {
		return ChangeRequest{}, fmt.Errorf("%w: a change request has operations; what it proposes comes with the changes it follows from", semantic.ErrInvalid)
	}
	ops := make([]semantic.Op, len(s.Ops))
	var bad []error
	for i, o := range s.Ops {
		if ops[i], err = semantic.Decode(o.Verb, o.Op); err != nil {
			bad = append(bad, fmt.Errorf("operation %d: %w", i+1, err))
		}
	}
	if err := errors.Join(bad...); err != nil {
		return ChangeRequest{}, err
	}
	return ChangeRequest{Run: run, Base: base, Reason: s.Reason, Evidence: s.Evidence, Ops: ops, Proposals: s.Proposals}, nil
}
