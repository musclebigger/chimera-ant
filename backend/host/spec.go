package main

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"permission"
	"prompt"
)

// spec describes an orchestration: the agent instances, each with its
// model, system prompt, warehouse and permissions, and how they collaborate.
// It says nothing of where the agents work: paths in it are relative to the
// workspace a run gives them.
type spec struct {
	// Concurrency caps how many rounds of a collaboration run at once,
	// MaxRounds how many it takes in all; 0 keeps the default.
	Concurrency   int                    `json:"concurrency,omitempty"`
	MaxRounds     int                    `json:"max_rounds,omitempty"`
	Collaboration collaborationSpec      `json:"collaboration"`
	Harnesses     map[string]harnessSpec `json:"harnesses"`
}

// harnessSpec is one agent instance.
type harnessSpec struct {
	Kind       string            `json:"kind"`
	Credential string            `json:"credential"`
	Model      string            `json:"model"`
	Options    map[string]string `json:"options,omitempty"`
	// Description says what the instance does, for the agents it works
	// with.
	Description string `json:"description,omitempty"`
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
	Warehouses []grantSpec `json:"warehouses,omitempty"`
}

type grantSpec struct {
	Path   string `json:"path"`
	Access string `json:"access"` // "read" or "write"
}

var accesses = map[string]permission.Access{"read": permission.Read, "write": permission.Write}

// warehouseName is what a warehouse may be called. A warehouse is a directory,
// and lower case keeps names distinct on case-insensitive file systems.
var warehouseName = regexp.MustCompile(`^[a-z0-9_-]+$`)

// policy converts p to a permission policy, letting the instance contact
// contacts. p must be valid.
func (p policySpec) policy(contacts []string) permission.Policy {
	return permission.Policy{
		Files:      grants(p.Files),
		Warehouses: grants(p.Warehouses),
		Contacts:   contacts,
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

// instance returns the instance the input of a run goes to: name, or the
// collaboration's entry for "". It fails for an unknown instance, and for ""
// when the collaboration has no entry.
func (s spec) instance(name string) (string, error) {
	if name == "" {
		name = s.Collaboration.Entry
	}
	if name == "" {
		return "", fmt.Errorf("%w: the collaboration has no entry: choose the instance the input goes to", errInvalid)
	}
	if _, ok := s.Harnesses[name]; !ok {
		return "", fmt.Errorf("%w: unknown instance %q", errInvalid, name)
	}
	return name, nil
}

// problems lists everything that keeps s from being assembled with the given
// agent kinds, credentials and prompt fragments; nothing means it is ready.
func problems(s spec, kinds map[string]kind, creds map[string]credential, lib *prompt.Library) []string {
	var out []string
	add := func(where, format string, args ...any) {
		out = append(out, where+": "+fmt.Sprintf(format, args...))
	}

	if s.Concurrency < 0 {
		add("concurrency", "must not be negative")
	}
	if s.MaxRounds < 0 {
		add("max_rounds", "must not be negative")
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
		switch {
		case strings.TrimSpace(name) == "":
			add("harnesses", "an instance has an empty name")
		case strings.ContainsAny(name, `"<>`):
			// Agents address each other by name in tags such as <send to="NAME">;
			// the collaboration guides list names too.
			add("harnesses", "%q: names must not contain \", < or >", name)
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
			switch {
			case !ok:
			case !slices.Contains(k.Options, opt):
				add(at+".options", "%q is not an option of %s", opt, h.Kind)
			case k.check != nil:
				if err := k.check(opt, h.Options[opt]); err != nil {
					add(at+".options."+opt, "%v", err)
				}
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
	}
	return append(out, s.Collaboration.problems(s)...)
}
