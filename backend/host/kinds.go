package main

import (
	"harness"
	"harness/claudecode"
	"harness/codex"
	"harness/pi"
)

// kind is a type of agent the service can assemble: the options it accepts
// and how to build a configured instance of it.
type kind struct {
	Options []string `json:"options"`
	build   func(c credential, model string, options map[string]string) harness.Harness
}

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
			Options: []string{"api"},
			build: func(c credential, model string, o map[string]string) harness.Harness {
				return pi.Harness{BaseURL: c.BaseURL, Model: model, APIKey: c.APIKey, Direct: c.Direct, API: o["api"]}
			},
		},
	}
}
