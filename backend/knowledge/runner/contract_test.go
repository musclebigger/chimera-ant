package runner

import (
	"errors"
	"testing"
)

// TestAResultIsOfItsTasksContract: a result submits only what its task's
// contract allows, and no task is done without a contract.
func TestAResultIsOfItsTasksContract(t *testing.T) {
	cs := Contracts{"classify": {Prompt: "tasks/classify", Ops: []string{"define concept", "classify node"}}}
	if err := cs.Check("classify", []string{"classify node", "define concept"}); err != nil {
		t.Errorf("a classification: %v", err)
	}
	for name, c := range map[string]struct {
		task  string
		verbs []string
	}{
		"merging, classifying": {"classify", []string{"classify node", "merge nodes"}},
		"of no contract":       {"dance", []string{"classify node"}},
	} {
		if err := cs.Check(c.task, c.verbs); !errors.Is(err, ErrBreachesContract) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
