package production

import (
	"errors"
	"testing"

	"knowledge/semantic"
)

// TestCandidatesAreCheckedUnderTheNodeContract: candidates hold only as the
// Node Contract says, and work is made of none that do not.
func TestCandidatesAreCheckedUnderTheNodeContract(t *testing.T) {
	field := Field{Source: "payments", Type: semantic.Database, Name: "issuing_country", Version: "sha256:ab"}
	good := Candidate{ID: "c1", Kind: semantic.Fact, Statement: "NL issues the most", Fields: []Field{field}}
	if err := Check([]Candidate{good}); err != nil {
		t.Fatalf("a candidate under the Node Contract: %v", err)
	}
	with := func(f func(*Candidate)) []Candidate {
		c := good
		c.Fields = append([]Field(nil), good.Fields...)
		f(&c)
		return []Candidate{c}
	}
	document := Field{Source: "manual", Type: semantic.Document, Name: "fees", Version: "sha256:cd"}
	for name, candidates := range map[string][]Candidate{
		"none":                        nil,
		"one named twice":             {good, good},
		"of no kind":                  with(func(c *Candidate) { c.Kind = "opinion" }),
		"saying nothing":              with(func(c *Candidate) { c.Statement = "" }),
		"resting on no field":         with(func(c *Candidate) { c.Fields = nil }),
		"a field of no version":       with(func(c *Candidate) { c.Fields[0].Version = "" }),
		"a field of a source untyped": with(func(c *Candidate) { c.Fields[0].Type = "" }),
		"a field rested on twice":     with(func(c *Candidate) { c.Fields = append(c.Fields, field) }),
		"a document saying not where": with(func(c *Candidate) { c.Fields = []Field{document} }),
	} {
		if err := Check(candidates); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("candidates %s: %v", name, err)
		}
	}
	document.Locator = "section 5"
	if err := Check(with(func(c *Candidate) { c.Fields = []Field{document} })); err != nil {
		t.Errorf("a document saying where: %v", err)
	}
	if _, err := NewWork("W1", "T1", nil, Acceptance{Task: "T1", Worker: "worker-1", By: "lead"},
		semantic.Stamp{By: semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("work of no candidate: %v", err)
	}
}
