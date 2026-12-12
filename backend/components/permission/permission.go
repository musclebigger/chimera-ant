// Package permission decides what agents may do at run time: which paths of
// the workspace and of other agents' warehouses they may read or write, and
// which agents they may send messages to. It only describes and decides;
// enforcing the decisions is up to the caller. It knows nothing about agents,
// workspaces, warehouses or scheduling.
//
// Access is denied unless granted.
package permission

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

var (
	// ErrDenied: the action is not permitted.
	ErrDenied = errors.New("permission: denied")
	// ErrConflict: the access overlaps another running task's write access.
	ErrConflict = errors.New("permission: conflicting access")
)

// Access is a level of access to a path in a tree.
type Access int

const (
	None  Access = iota
	Read         // see and read
	Write        // read, create, modify and delete
)

func (a Access) String() string {
	switch a {
	case Read:
		return "read"
	case Write:
		return "write"
	}
	return "none"
}

// Grant gives access to a path in a tree — the workspace, or the warehouses —
// and everything below it.
type Grant struct {
	// Path is slash-separated and relative to the root of the tree; "." is
	// the root itself.
	Path   string
	Access Access
}

// Grants is a set of grants. Where grants overlap, the strongest applies.
type Grants []Grant

// Normalize returns g with clean paths and without grants of no access. It
// fails on a path that is absolute or leaves its tree.
func (g Grants) Normalize() (Grants, error) {
	out := make(Grants, 0, len(g))
	for _, gr := range g {
		p, err := cleanPath(gr.Path)
		if err != nil {
			return nil, err
		}
		if gr.Access < None || gr.Access > Write {
			return nil, fmt.Errorf("permission: invalid access %d for %q", gr.Access, gr.Path)
		}
		if gr.Access != None {
			out = append(out, Grant{Path: p, Access: gr.Access})
		}
	}
	return out, nil
}

// Conflicts reports whether a and b both give write access to overlapping
// paths. Reading never conflicts.
func Conflicts(a, b Grants) bool {
	for _, x := range a {
		for _, y := range b {
			if x.Access == Write && y.Access == Write && (within(x.Path, y.Path) || within(y.Path, x.Path)) {
				return true
			}
		}
	}
	return false
}

// within reports whether clean path p is dir or below it.
func within(p, dir string) bool {
	return dir == "." || p == dir || strings.HasPrefix(p, dir+"/")
}

func cleanPath(p string) (string, error) {
	if strings.Contains(p, `\`) {
		return "", fmt.Errorf("permission: path %q: use forward slashes", p)
	}
	c := path.Clean(p)
	if path.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("permission: path %q leaves its tree", p)
	}
	return c, nil
}
