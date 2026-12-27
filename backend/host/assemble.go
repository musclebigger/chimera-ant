package main

import (
	"fmt"
	"maps"
	"slices"

	"factory"
	"harness"
	"permission"
	"prompt"
	"workspace/local"
)

// check lists a's problems against the current credentials and, for a draft,
// the current prompt fragments.
func (s *server) check(a assembly) ([]string, error) {
	creds, err := loadCredentials(s.credentialsPath())
	if err != nil {
		return nil, err
	}
	lib, err := s.libraryFor(a)
	if err != nil {
		return []string{"prompts: " + err.Error()}, nil
	}
	return problems(a.Spec, s.kinds, creds, lib), nil
}

// ready fails with a *problemsError unless a can be assembled.
func (s *server) ready(a assembly) error {
	found, err := s.check(a)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		return &problemsError{problems: found}
	}
	return nil
}

// freeze checks a draft and returns the text of every fragment it uses, to be
// frozen with it on publishing.
func (s *server) freeze(a assembly) (map[string]string, error) {
	if err := s.ready(a); err != nil {
		return nil, err
	}
	lib, err := s.libraryFor(a)
	if err != nil {
		return nil, err
	}
	frozen := map[string]string{}
	for _, h := range a.Spec.Harnesses {
		for _, name := range h.Prompt {
			frozen[name], _ = lib.Fragment(name)
		}
	}
	return frozen, nil
}

// libraryFor returns the fragments a composes its prompts from: those frozen
// with it once published, the current ones while it is a draft.
func (s *server) libraryFor(a assembly) (*prompt.Library, error) {
	if a.Status == statusPublished {
		return prompt.NewLibrary(a.Fragments)
	}
	return s.fragments.library()
}

// places are the directories an orchestration keeps its data in.
type places struct {
	workspace     string // the agents work here
	conversations string // the agents' conversations, kept between their rounds
}

// unit assembles the unit a describes, keeping its data in the given places.
// a must be ready.
func (s *server) unit(a assembly, at places) (*factory.Unit, error) {
	fa, err := s.assembly(a, at, nil)
	if err != nil {
		return nil, err
	}
	return factory.Build(fa)
}

// assembly is what a describes, its agents keeping their data in the given
// places and given tools, by instance. The instances of spaceKinds are left
// out of its harnesses, for the space it runs as to register. a must be
// ready.
func (s *server) assembly(a assembly, at places, tools map[string][]harness.Tool) (factory.Assembly, error) {
	creds, err := loadCredentials(s.credentialsPath())
	if err != nil {
		return factory.Assembly{}, err
	}
	lib, err := s.libraryFor(a)
	if err != nil {
		return factory.Assembly{}, err
	}
	reg := harness.NewRegistry()
	bind := map[string][]string{}
	descriptions := map[string]string{}
	policies := map[string]permission.Policy{}
	contacts := a.Spec.Collaboration.contacts(slices.Collect(maps.Keys(a.Spec.Harnesses)))
	style, topics := a.Spec.Collaboration.style()
	for name, h := range a.Spec.Harnesses {
		policies[name] = h.Policy.policy(contacts[name])
		if h.Description != "" {
			descriptions[name] = h.Description
		}
		if slices.Contains(spaceKinds, h.Kind) {
			continue
		}
		k, ok := s.kinds[h.Kind]
		if !ok {
			return factory.Assembly{}, fmt.Errorf("unknown kind %q", h.Kind)
		}
		if err := reg.Register(name, k.build(creds[h.Credential], h.Model, h.Options)); err != nil {
			return factory.Assembly{}, err
		}
		if len(h.Prompt) > 0 {
			bind[name] = h.Prompt
		}
	}
	return factory.Assembly{
		Workspace:    local.Workspace{Root: at.workspace, Homes: at.conversations},
		Harnesses:    reg,
		Prompts:      lib,
		Bind:         bind,
		Descriptions: descriptions,
		Policies:     policies,
		Tools:        tools,
		Style:        style,
		Topics:       topics,
		MaxRounds:    a.Spec.MaxRounds,
	}, nil
}
