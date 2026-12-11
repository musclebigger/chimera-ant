package permission

import (
	"fmt"
	"slices"
)

// Policy is what an agent may do. It is the ceiling for every task that runs
// on the agent; delegation can narrow it but never widen it.
type Policy struct {
	// Files is the workspace access. Paths not granted are invisible.
	Files Grants
	// Warehouses is the access to warehouses other than the agent's own: a
	// path's first element names a warehouse. An agent's own warehouse is
	// part of its assembly, not of its policy. Warehouses not granted are
	// invisible.
	Warehouses Grants
	// DelegateTo lists the agents a task of this agent may delegate to.
	DelegateTo []string
	// MaxChildren caps how many tasks a single task may delegate in total.
	// 0 means no cap.
	MaxChildren int
	// MaxDepth caps the delegation chain: a task at depth d (a task nobody
	// delegated has depth 0) may delegate only while d < MaxDepth. 0 means no
	// cap.
	MaxDepth int
}

// CheckDelegation reports whether a task of this agent, at the given depth and
// having already delegated `children` tasks, may delegate to agent `to`.
func (p Policy) CheckDelegation(to string, depth, children int) error {
	switch {
	case !slices.Contains(p.DelegateTo, to):
		return fmt.Errorf("%w: delegating to %q", ErrDenied, to)
	case p.MaxDepth > 0 && depth >= p.MaxDepth:
		return fmt.Errorf("%w: delegation depth %d reaches the limit %d", ErrDenied, depth, p.MaxDepth)
	case p.MaxChildren > 0 && children >= p.MaxChildren:
		return fmt.Errorf("%w: %d delegated tasks reach the limit %d", ErrDenied, children, p.MaxChildren)
	}
	return nil
}
