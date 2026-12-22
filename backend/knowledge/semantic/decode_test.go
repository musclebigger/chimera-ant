package semantic_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"knowledge/semantic"
)

// TestEveryOperationDecodesAsLogged: every operation, logged as its verb and
// its fields, decodes as it was; a verb of none, or fields of another shape,
// is refused.
func TestEveryOperationDecodesAsLogged(t *testing.T) {
	ops := []semantic.Op{
		semantic.CreateDomain{},
		semantic.DefineConcept{},
		semantic.DefineRelationType{},
		semantic.ReviseConcept{},
		semantic.ReuseConcept{},
		semantic.Deprecate{},
		semantic.ReviseRelationType{},
		semantic.AddNode{},
		semantic.ClassifyNode{},
		semantic.VerifyNode{},
		semantic.MergeNodes{},
		semantic.UnmergeNode{},
		semantic.Relate{},
		semantic.RecordEvidence{},
		semantic.LinkEvidence{},
		semantic.ReviewEvidence{},
		semantic.UpdateSource{},
		semantic.ResolveRecheck{},
		semantic.CreateIndex{},
		semantic.SetIndexNodes{},
		semantic.MoveIndex{},
		semantic.ScopeIndex{},
		semantic.RaiseUnresolved{},
		semantic.SettleUnresolved{},
		semantic.SetRule{},
		semantic.RevokeRule{},
		semantic.Invalidate{},
	}
	ops[1] = semantic.DefineConcept{ID: "C-merchant", Domain: "D-pay", Name: "merchant", Definition: "who is paid", Relations: []string{"RT-about"}}
	verbs := map[string]bool{}
	for _, op := range ops {
		data, err := json.Marshal(op)
		if err != nil {
			t.Fatal(err)
		}
		got, err := semantic.Decode(op.Verb(), data)
		if err != nil || !reflect.DeepEqual(got, op) {
			t.Errorf("%s decoded as %#v, %v", op.Verb(), got, err)
		}
		verbs[op.Verb()] = true
	}
	if len(verbs) != len(ops) {
		t.Errorf("%d verbs for %d operations", len(verbs), len(ops))
	}
	if _, err := semantic.Decode("dance", []byte("{}")); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a verb of no operation: %v", err)
	}
	if _, err := semantic.Decode("merge nodes", []byte(`{"Nodes": "N1"}`)); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("fields of another shape: %v", err)
	}
	if _, err := semantic.Decode("merge nodes", []byte(`{"Unrelated": true}`)); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a field of no operation: %v", err)
	}
	for _, data := range []string{`null`, `{"Into": "N1"} {"Into": "N2"}`, `[]`} {
		if _, err := semantic.Decode("merge nodes", []byte(data)); !errors.Is(err, semantic.ErrInvalid) {
			t.Errorf("%s: %v", data, err)
		}
	}
}
