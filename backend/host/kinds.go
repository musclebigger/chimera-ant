package main

import (
	"errors"
	"strconv"

	"harness"
	"harness/claudecode"
	"harness/codex"
	"harness/pi"
)

// kind is a type of agent the service can assemble: the options it accepts
// and how to build a configured instance of it, whose options check found
// fine.
type kind struct {
	Options []string `json:"options"`
	// Space marks one of spaceKinds, which takes no credential, model,
	// options, prompt or policy. Only the listing of GET /api/kinds sets it.
	Space bool `json:"space,omitempty"`
	// check, if set, says what is wrong with the value of an option.
	check func(option, value string) error
	build func(c credential, model string, options map[string]string) harness.Harness
}

// positive reads a whole number above 0.
func positive(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, errors.New("must be a whole number above 0")
	}
	return n, nil
}

// spaceKinds are the instances the space an assembly runs as provides
// itself, calling no model: Knowledge Runner's entry and Knowledge Runtime's
// intake of Semantic Agents (agents/semanticagents). An assembly holding
// them runs only as that space, within an Evaluation, which gives it the
// Knowledge Runner and the Knowledge Runtime they stand for; the service
// runs no Evaluation yet.
var spaceKinds = []string{"knowledge-runner", "knowledge-runtime"}

// builtinKinds are the agent types backed by the harness adapters.
func builtinKinds() map[string]kind {
	return map[string]kind{
		"claude-code": {
			build: func(c credential, model string, _ map[string]string) harness.Harness {
				return claudecode.Harness{BaseURL: c.BaseURL, Model: model, APIKey: c.APIKey, Direct: c.Direct}
			},
		},
		"codex": {
			Options: []string{"sandbox", "wire_api"},
			build: func(c credential, model string, o map[string]string) harness.Harness {
				return codex.Harness{
					BaseURL: c.BaseURL, Model: model, APIKey: c.APIKey, Direct: c.Direct,
					WireAPI: o["wire_api"], Sandbox: o["sandbox"],
				}
			},
		},
		"pi": {
			Options: []string{"api", "max_tokens"},
			check: func(option, value string) error {
				if option == "max_tokens" {
					_, err := positive(value)
					return err
				}
				return nil
			},
			build: func(c credential, model string, o map[string]string) harness.Harness {
				h := pi.Harness{BaseURL: c.BaseURL, Model: model, APIKey: c.APIKey, Direct: c.Direct, API: o["api"]}
				if v, ok := o["max_tokens"]; ok {
					h.MaxTokens, _ = positive(v) // checked
				}
				return h
			},
		},
	}
}
