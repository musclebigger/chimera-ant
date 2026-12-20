package semantic

import (
	"errors"
	"fmt"
	"time"
)

// Role is who a caller of Knowledge Runtime is. A caller states its role and
// name with every write; what each role may do is checked against that.
// Whether the caller is who it says is not checked here.
type Role string

const (
	// RoleWorker is a Worker group: it writes its own place in the knowledge
	// production layer once Task Agents accepted its work, and nothing of the
	// semantic layer.
	RoleWorker Role = "worker"
	// RoleTaskAgents is Task Agents: they accept a Worker's work, which the
	// Worker shows when it writes; they write nothing themselves.
	RoleTaskAgents Role = "task_agents"
	// RoleSemanticAgents is Semantic Agents: they organize the semantic
	// layer.
	RoleSemanticAgents Role = "semantic_agents"
	// RoleHuman is a person correcting the semantic layer from Knowledge
	// Control Plane.
	RoleHuman Role = "human"
)

// Caller is who makes a call, as it states it.
type Caller struct {
	Role Role
	// Name is the caller within its role, such as a Worker group or an agent
	// instance.
	Name string
}

func (c Caller) validate() error {
	switch {
	case c.Name == "":
		return fmt.Errorf("%w: a caller needs a name", ErrInvalid)
	case c.Role != RoleWorker && c.Role != RoleTaskAgents && c.Role != RoleSemanticAgents && c.Role != RoleHuman:
		return fmt.Errorf("%w: unknown role %q", ErrInvalid, c.Role)
	}
	return nil
}

// Stamp is who did something to an object, and when.
type Stamp struct {
	By Caller
	At time.Time
}

// Invalidation is why and by whom an object was invalidated. Objects are
// never deleted: an invalidated object stays, with its references, so that
// history can be traced.
type Invalidation struct {
	Stamp
	Reason string
}

// The errors a write fails with, each wrapped with what failed.
var (
	// ErrInvalid: a field is missing or malformed.
	ErrInvalid = errors.New("semantic: invalid")
	// ErrForbidden: the caller's role may not do this.
	ErrForbidden = errors.New("semantic: not allowed for this caller")
	// ErrNotFound: an object referred to does not exist.
	ErrNotFound = errors.New("semantic: no such object")
	// ErrExists: an object with the ID exists already.
	ErrExists = errors.New("semantic: the object exists already")
	// ErrState: the object's state does not allow it, such as changing an
	// invalidated object or invalidating one others still refer to.
	ErrState = errors.New("semantic: not allowed in the object's state")
)

func required(what, v string) error {
	if v == "" {
		return fmt.Errorf("%w: %s is required", ErrInvalid, what)
	}
	return nil
}
