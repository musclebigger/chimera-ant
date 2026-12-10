package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"permission"
	"prompt"
)

// spec describes an orchestration: the workspace its agents share and the
// agent instances, each with its model, system prompt and permissions.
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
	Prompt []string   `json:"prompt,omitempty"`
	Policy policySpec `json:"policy"`
}

type policySpec struct {
	Files       []fileSpec `json:"files,omitempty"`
	DelegateTo  []string   `json:"delegate_to,omitempty"`
	MaxChildren int        `json:"max_children,omitempty"`
	MaxDepth    int        `json:"max_depth,omitempty"`
}

type fileSpec struct {
	Path   string `json:"path"`
	Access string `json:"access"` // "read" or "write"
}

var accesses = map[string]permission.Access{"read": permission.Read, "write": permission.Write}

// policy converts p to a permission policy. p must be valid.
func (p policySpec) policy() permission.Policy {
	files := make(permission.Grants, 0, len(p.Files))
	for _, f := range p.Files {
		files = append(files, permission.Grant{Path: f.Path, Access: accesses[f.Access]})
	}
	return permission.Policy{Files: files, DelegateTo: p.DelegateTo, MaxChildren: p.MaxChildren, MaxDepth: p.MaxDepth}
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
		for i, f := range h.Policy.Files {
			where := fmt.Sprintf("%s.policy.files[%d]", at, i)
			if _, ok := accesses[f.Access]; !ok {
				add(where+".access", "must be \"read\" or \"write\"")
			}
			if _, err := (permission.Grants{{Path: f.Path, Access: permission.Read}}).Normalize(); err != nil {
				add(where+".path", "%v", err)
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
