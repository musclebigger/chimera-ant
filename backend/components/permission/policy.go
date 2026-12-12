package permission

import (
	"fmt"
	"slices"
)

// Policy is what an agent may do: the ceiling for every task that runs on it.
type Policy struct {
	// Files is the workspace access. Paths not granted are invisible.
	Files Grants
	// Warehouses is the access to warehouses other than the agent's own: a
	// path's first element names a warehouse. An agent's own warehouse is
	// part of its assembly, not of its policy. Warehouses not granted are
	// invisible.
	Warehouses Grants
	// Contacts lists the agents this one may send messages to: give tasks,
	// answer, or hand work over. Agents always answer whoever gave them the
	// task they are working on.
	Contacts []string
}

// CheckContact reports whether the agent may send a message to agent to.
func (p Policy) CheckContact(to string) error {
	if !slices.Contains(p.Contacts, to) {
		return fmt.Errorf("%w: contacting %q", ErrDenied, to)
	}
	return nil
}
