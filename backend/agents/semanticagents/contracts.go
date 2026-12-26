package semanticagents

import krunner "knowledge/runner"

// TaskContracts are the contracts of the organization tasks (#6): the prompt
// fragment each is done by, in Prompt management, and the operations a result
// of it may submit, by verb.
var TaskContracts = krunner.Contracts{
	"classify": {Prompt: "semantic/tasks/classify", Ops: []string{"create domain", "define concept", "revise concept", "reuse concept",
		"deprecate", "add node", "classify node", "record evidence", "link evidence", "raise unresolved", "settle unresolved"}},
	"consolidate": {Prompt: "semantic/tasks/consolidate", Ops: []string{"add node", "merge nodes", "unmerge node", "define relation type",
		"relate", "record evidence", "link evidence", "verify node", "raise unresolved", "settle unresolved"}},
	"relate": {Prompt: "semantic/tasks/relate", Ops: []string{"add node", "define relation type", "revise relation type", "relate",
		"record evidence", "link evidence", "verify node", "raise unresolved", "settle unresolved"}},
	"abstract": {Prompt: "semantic/tasks/abstract", Ops: []string{"add node", "define relation type", "relate", "create index",
		"set index nodes", "move index", "scope index", "record evidence", "link evidence", "verify node", "raise unresolved", "settle unresolved"}},
	"verify": {Prompt: "semantic/tasks/verify", Ops: []string{"resolve recheck", "review evidence", "verify node", "record evidence",
		"link evidence", "relate", "invalidate", "raise unresolved", "settle unresolved"}},
}
