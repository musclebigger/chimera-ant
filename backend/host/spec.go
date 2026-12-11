package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"permission"
	"prompt"
)

// spec describes an orchestration: the workspace its agents share and the
// agent instances, each with its model, system prompt, warehouse and
// permissions.
type spec struct {
	// Workspace is the absolute path of the directory the agents work in.
	Workspace string `json:"workspace"`
	// Concurrency and MaxAttempts are the engine's; 0 keeps its default.
	Concurrency int                    `json:"concurrency,omitempty"`
	MaxAttempts int                    `json:"max_attempts,omitempty"`
	Harnesses   map[string]harnessSpec `json:"harnesses"`
}

// harnessSpec is one agent instance.
type harnessSpec struct {
	Kind       string            `json:"kind"`
	Credential string            `json:"credential"`
	Model      string            `json:"model"`
	Options    map[string]string `json:"options,omitempty"`
	// Prompt lists the fragments composing the system prompt, in order.
	Prompt []string `json:"prompt,omitempty"`
	// Warehouse names the instance's own warehouse; empty for none.
	Warehouse string     `json:"warehouse,omitempty"`
	Policy    policySpec `json:"policy"`
}

type policySpec struct {
	Files []grantSpec `json:"files,omitempty"`
	// Warehouses grants access to other instances' warehouses, each path
	// naming a whole warehouse.
	Warehouses  []grantSpec `json:"warehouses,omitempty"`
	DelegateTo  []string    `json:"delegate_to,omitempty"`
	MaxChildren int         `json:"max_children,omitempty"`
	MaxDepth    int         `json:"max_depth,omitempty"`
}

type grantSpec struct {
	Path   string `json:"path"`
	Access string `json:"access"` // "read" or "write"
}

var accesses = map[string]permission.Access{"read": permission.Read, "write": permission.Write}

// warehouseName is what a warehouse may be called. A warehouse is a directory,
// and lower case keeps names distinct on case-insensitive file systems.
var warehouseName = regexp.MustCompile(`^[a-z0-9_-]+$`)

// policy converts p to a permission policy. p must be valid.
func (p policySpec) policy() permission.Policy {
	return permission.Policy{
		Files:       grants(p.Files),
		Warehouses:  grants(p.Warehouses),
		DelegateTo:  p.DelegateTo,
		MaxChildren: p.MaxChildren,
		MaxDepth:    p.MaxDepth,
	}
}

func grants(specs []grantSpec) permission.Grants {
	out := make(permission.Grants, 0, len(specs))
	for _, g := range specs {
		out = append(out, permission.Grant{Path: g.Path, Access: accesses[g.Access]})
	}
	return out
}

// warehouses returns every warehouse s refers to: owned or granted. Once s is
// ready, the granted ones are owned too.
func (s spec) warehouses() []string {
	var out []string
	for _, h := range s.Harnesses {
		if h.Warehouse != "" {
			out = append(out, h.Warehouse)
		}
		for _, g := range h.Policy.Warehouses {
			out = append(out, g.Path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// problems lists everything that keeps s from being assembled with the given
// agent kinds, credentials and prompt fragments; nothing means it is ready.
func problems(s spec, kinds map[string]kind, creds map[string]credential, lib *prompt.Library) []string {
	var out []string
	add := func(where, format string, args ...any) {
		out = append(out, where+": "+fmt.Sprintf(format, args...))
	}

	switch info, err := os.Stat(s.Workspace); {
	case s.Workspace == "":
		add("workspace", "required")
	case !filepath.IsAbs(s.Workspace):
		add("workspace", "must be an absolute path")
	case err != nil || !info.IsDir():
		add("workspace", "%q is not a directory", s.Workspace)
	}
	if s.Concurrency < 0 {
		add("concurrency", "must not be negative")
	}
	if s.MaxAttempts < 0 {
		add("max_attempts", "must not be negative")
	}
	if len(s.Harnesses) == 0 {
		add("harnesses", "at least one is required")
	}

	owners := map[string]string{} // warehouse -> the instance it belongs to
	for _, name := range slices.Sorted(maps.Keys(s.Harnesses)) {
		if w := s.Harnesses[name].Warehouse; w != "" {
			if owner, taken := owners[w]; taken {
				add("harnesses."+name+".warehouse", "%q is already the warehouse of %s", w, owner)
			} else {
				owners[w] = name
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Harnesses)) {
		h, at := s.Harnesses[name], "harnesses."+name
		if strings.TrimSpace(name) == "" {
			add("harnesses", "an instance has an empty name")
		}
		k, ok := kinds[h.Kind]
		if !ok {
			add(at+".kind", "unknown kind %q", h.Kind)
		}
		if _, ok := creds[h.Credential]; !ok {
			add(at+".credential", "unknown credential %q", h.Credential)
		}
		if h.Model == "" {
			add(at+".model", "required")
		}
		for _, opt := range slices.Sorted(maps.Keys(h.Options)) {
			if ok && !slices.Contains(k.Options, opt) {
				add(at+".options", "%q is not an option of %s", opt, h.Kind)
			}
		}
		for _, f := range h.Prompt {
			if _, ok := lib.Fragment(f); !ok {
				add(at+".prompt", "unknown fragment %q", f)
			}
		}
		if w := h.Warehouse; w != "" && !warehouseName.MatchString(w) {
			add(at+".warehouse", "%q must consist of a-z, 0-9, _ and -", w)
		}
		for i, f := range h.Policy.Files {
			where := fmt.Sprintf("%s.policy.files[%d]", at, i)
			if _, ok := accesses[f.Access]; !ok {
				add(where+".access", "must be \"read\" or \"write\"")
			}
			if _, err := (permission.Grants{{Path: f.Path, Access: permission.Read}}).Normalize(); err != nil {
				add(where+".path", "%v", err)
			}
		}
		for i, g := range h.Policy.Warehouses {
			where := fmt.Sprintf("%s.policy.warehouses[%d]", at, i)
			if _, ok := accesses[g.Access]; !ok {
				add(where+".access", "must be \"read\" or \"write\"")
			}
			switch _, owned := owners[g.Path]; {
			case !warehouseName.MatchString(g.Path):
				add(where+".path", "%q must name a whole warehouse: a-z, 0-9, _ and -", g.Path)
			case !owned:
				add(where+".path", "no instance here has the warehouse %q", g.Path)
			}
		}
		for _, to := range h.Policy.DelegateTo {
			if _, ok := s.Harnesses[to]; !ok {
				add(at+".policy.delegate_to", "unknown instance %q", to)
			}
		}
		if h.Policy.MaxChildren < 0 {
			add(at+".policy.max_children", "must not be negative")
		}
		if h.Policy.MaxDepth < 0 {
			add(at+".policy.max_depth", "must not be negative")
		}
	}
	return out
}
