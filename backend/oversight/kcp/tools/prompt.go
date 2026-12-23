package tools

import _ "embed"

// Prompt is the assistant's system prompt: who it serves, how it answers from
// the tools, and that a correction it proposes is the person's to submit.
//
//go:embed assistant.md
var Prompt string
