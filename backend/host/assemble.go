package main

import (
	"fmt"

	"factory"
	"harness"
	"orchestrator"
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

// engine assembles the orchestration a describes, working in the workspace at
// root with the warehouses under warehouses, and sending its events to sink.
// a must be ready.
func (s *server) engine(a assembly, root, warehouses string, sink func(orchestrator.Event)) (*orchestrator.Engine, error) {
	creds, err := loadCredentials(s.credentialsPath())
	if err != nil {
		return nil, err
	}
	lib, err := s.libraryFor(a)
	if err != nil {
		return nil, err
	}
	reg := harness.NewRegistry()
	bind := map[string][]string{}
	owned := map[string]string{}
	policies := map[string]permission.Policy{}
	for name, h := range a.Spec.Harnesses {
		k, ok := s.kinds[h.Kind]
		if !ok {
			return nil, fmt.Errorf("unknown kind %q", h.Kind)
		}
		if err := reg.Register(name, k.build(creds[h.Credential], h.Model, h.Options)); err != nil {
			return nil, err
		}
		if len(h.Prompt) > 0 {
			bind[name] = h.Prompt
		}
		if h.Warehouse != "" {
			owned[name] = h.Warehouse
		}
		policies[name] = h.Policy.policy()
	}
	opts := []orchestrator.Option{orchestrator.WithEventSink(sink)}
	if a.Spec.Concurrency > 0 {
		opts = append(opts, orchestrator.WithConcurrency(a.Spec.Concurrency))
	}
	if a.Spec.MaxAttempts > 0 {
		opts = append(opts, orchestrator.WithMaxAttempts(a.Spec.MaxAttempts))
	}
	return factory.New(factory.Assembly{
		Workspace:  local.Workspace{Root: root, Trees: map[string]string{factory.WarehouseTree: warehouses}},
		Harnesses:  reg,
		Prompts:    lib,
		Bind:       bind,
		Warehouses: owned,
		Policies:   policies,
	}, opts...)
}
