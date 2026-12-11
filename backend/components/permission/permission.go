// Package permission decides what agents may do at run time: which paths of
// the workspace and of other agents' warehouses they may read or write, whom
// they may delegate to and how far. It only describes and decides; enforcing
// the decisions is up to the caller. It knows nothing about agents,
// workspaces, warehouses or scheduling.
//
// Access is denied unless granted, and authority only flows downward: a
// delegated task never gets more than its delegator holds.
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

// AccessTo returns the access g gives to path p, which must be clean.
func (g Grants) AccessTo(p string) Access {
	best := None
	for _, gr := range g {
		if within(p, gr.Path) {
			best = max(best, gr.Access)
		}
	}
	return best
}

// Covers reports whether g gives at least the access of every grant in sub, to
// the grant's whole subtree. Both must be normalized.
func (g Grants) Covers(sub Grants) bool {
	for _, s := range sub {
		if g.AccessTo(s.Path) < s.Access {
			return false
		}
	}
	return true
}

// Intersect returns the access that both a and b give: for every pair of
// overlapping grants, the deeper path at the weaker access.
func Intersect(a, b Grants) Grants {
	var out Grants
	for _, x := range a {
		for _, y := range b {
			deeper := ""
			switch {
			case within(x.Path, y.Path):
				deeper = x.Path
			case within(y.Path, x.Path):
				deeper = y.Path
			default:
				continue
			}
			out = append(out, Grant{Path: deeper, Access: min(x.Access, y.Access)})
		}
	}
	return out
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
