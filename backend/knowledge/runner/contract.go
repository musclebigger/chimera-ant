package runner

import (
	"errors"
	"fmt"
	"slices"
)

// The organization tasks' contracts (#6). One kind of Semantic Agent does
// every task: the contract it is given says which, not how the space was
// assembled. A contract names the prompt the task is done by, as Prompt
// management keeps it, and the operations a result of the task may submit;
// Knowledge Runtime checks what is submitted as it checks anything else.

// Contract is an organization task as the Semantic Agents are given it.
type Contract struct {
	// Prompt names the prompt the task is done by, in Prompt management.
	Prompt string
	// Ops are the operations a result of the task may submit, by verb.
	Ops []string
}

// Contracts are the contracts of the organization tasks, by task.
type Contracts map[string]Contract

// ErrBreachesContract is wrapped by the error of a result that submits an
// operation its task's contract does not allow.
var ErrBreachesContract = errors.New("runner: the result is not of its task's contract")

// Check reports whether a result of task may submit operations with verbs.
func (cs Contracts) Check(task string, verbs []string) error {
	c, ok := cs[task]
	if !ok {
		return fmt.Errorf("%w: no contract for task %q", ErrBreachesContract, task)
	}
	for _, v := range verbs {
		if !slices.Contains(c.Ops, v) {
			return fmt.Errorf("%w: a %s task does not %s", ErrBreachesContract, task, v)
		}
	}
	return nil
}
