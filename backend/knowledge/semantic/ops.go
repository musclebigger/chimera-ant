package semantic

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
)

// Op is an operation on the semantic layer. There is no generic create, read,
// update and delete: each kind of object has the operations below, each
// allowed to some callers only. Knowledge Runtime applies operations in
// batches, each batch at once or not at all.
type Op interface {
	// Verb says what the operation does.
	Verb() string
	// Allowed lists the roles that may perform it.
	Allowed() []Role
}

var (
	organizers = []Role{RoleSemanticAgents}
	correctors = []Role{RoleSemanticAgents, RoleHuman}
	// people alone set the rules later judgment keeps to (#13).
	people = []Role{RoleHuman}
)

// CreateDomain creates a semantic domain.
type CreateDomain struct{ ID, Name, Description string }

// DefineConcept defines a concept of a domain: its name, and its aliases,
// definition, scope, members' attributes and relation types, and source.
type DefineConcept struct {
	ID, Domain, Name, Definition string
	Scope                        string   `json:",omitempty"`
	Aliases                      []string `json:",omitempty"`
	Attributes                   []string `json:",omitempty"`
	Relations                    []string `json:",omitempty"`
	Source                       string   `json:",omitempty"`
}

// ReviseConcept says a concept anew, all of what it is said to be, at its
// next version.
type ReviseConcept struct {
	Concept, Name, Definition string
	Scope                     string   `json:",omitempty"`
	Aliases                   []string `json:",omitempty"`
	Attributes                []string `json:",omitempty"`
	Relations                 []string `json:",omitempty"`
	Source                    string   `json:",omitempty"`
}

// ReuseConcept records that what a term means is a concept already defined,
// rather than a new one: the term becomes an alias of it, if it is not its
// name or an alias already, which changes nothing.
type ReuseConcept struct{ Concept, Term string }

// Deprecate deprecates a concept or a relation type, which stays, for what it
// was: why, and what replaces it, if anything.
type Deprecate struct {
	Kind       ObjectKind
	ID, Reason string
	ReplacedBy string `json:",omitempty"`
}

// DefineRelationType defines a type of relation, which propagates a change
// from a relation's From to its To, or not.
type DefineRelationType struct {
	ID, Name, Definition string
	Propagates           bool   `json:",omitempty"`
	Source               string `json:",omitempty"`
}

// ReviseRelationType says a relation type anew, at its next version.
type ReviseRelationType struct {
	ID, Name, Definition string
	Propagates           bool `json:",omitempty"`
}

// AddNode adds a node, made out of the candidates it comes from or drawn
// from other nodes.
type AddNode struct {
	ID, Domain  string
	Kind        NodeKind
	Statement   string
	Sources     []Source
	DerivedFrom []string
}

// UnmergeNode undoes a merge made in error: the node is taken back out of the
// node it was merged into.
type UnmergeNode struct{ Node string }

// ClassifyNode classifies a node under a concept.
type ClassifyNode struct{ Node, Concept string }

// MergeNodes merges nodes standing for the same real entity into their
// canonical node.
type MergeNodes struct {
	Into  string
	Nodes []string
}

// Relate relates one node to another.
type Relate struct {
	ID, Type, From, To string
	Basis              []string
}

// VerifyNode records whether a node's statement holds.
type VerifyNode struct {
	Node         string
	Verification Verification
}

// RecordEvidence records evidence: a field the source candidate rests on. Its
// type and version, and its location unless Location says, are the work's.
type RecordEvidence struct {
	ID                    string
	Source                Source
	Field                 Field
	Location, Quote, Hash string
}

// LinkEvidence links evidence to a node or a relation, one of Node and
// Relation: whether it supports or contradicts it, and how much.
type LinkEvidence struct {
	ID, Evidence, Node, Relation string
	Stance                       Stance
	Degree                       Degree
}

// ReviewEvidence records what verifying evidence again found: Valid or
// Inapplicable.
type ReviewEvidence struct {
	Evidence string
	Validity Validity
}

// UpdateSource takes in that a data source changed and is now of a version,
// and whether the versions it was of before can still be read. Change says
// what changed: Updated, all of it, the default; Corrected, the records or
// places Locations names; Restructured, the fields Fields names; Gone, what
// they name, or all of it, can no longer be read. The evidence it touches
// is to be verified again, and what rests on it rechecked.
type UpdateSource struct {
	Source, Version string
	Historical      bool
	Change          SourceChange `json:",omitempty"`
	Fields          []string     `json:",omitempty"`
	Locations       []string     `json:",omitempty"`
}

// Identity identifies the change told by all it says, an update named or
// not alike: told again, the source not having moved since, it is nothing
// new.
func (op UpdateSource) Identity() string {
	op.Change = cmp.Or(op.Change, Updated)
	// Strings and booleans always encode.
	b, _ := json.Marshal(op)
	return string(b)
}

// ResolveRecheck records what verifying again an object a change affected
// found.
type ResolveRecheck struct {
	Kind    ObjectKind
	Object  string
	Outcome Outcome
}

// CreateIndex creates an index of a domain, under another or under none,
// covering concepts of the domain.
type CreateIndex struct {
	ID, Domain, Parent, Scope string
	Concepts                  []string `json:",omitempty"`
}

// SetIndexNodes sets the nodes an index organizes.
type SetIndexNodes struct {
	Index string
	Nodes []string
}

// MoveIndex puts an index under another, or makes it a root if Parent is
// empty.
type MoveIndex struct{ Index, Parent string }

// ScopeIndex sets what an index covers: in words, and the concepts.
type ScopeIndex struct {
	Index, Scope string
	Concepts     []string `json:",omitempty"`
}

// SetRule sets a rule for later semantic judgment: what it says, where it
// applies, and the nodes it keeps apart, if any; set again, it is revised.
type SetRule struct {
	ID, Statement string
	Scope         RuleScope
	Apart         []string `json:",omitempty"`
}

// RevokeRule revokes a rule, which stays, with what it said.
type RevokeRule struct{ ID, Reason string }

// RaiseUnresolved records what an index leaves to organize later.
type RaiseUnresolved struct {
	ID, Index string
	Kind      UnresolvedKind
	Subjects  []Subject
	Note      string
}

// SettleUnresolved records what became of an open item, and why.
type SettleUnresolved struct {
	ID    string
	State UnresolvedState
	Basis string
}

// Invalidate invalidates an object, which stays for history.
type Invalidate struct {
	Kind   ObjectKind
	ID     string
	Reason string
}

func (CreateDomain) Verb() string       { return "create domain" }
func (DefineConcept) Verb() string      { return "define concept" }
func (DefineRelationType) Verb() string { return "define relation type" }
func (ReviseConcept) Verb() string      { return "revise concept" }
func (ReuseConcept) Verb() string       { return "reuse concept" }
func (Deprecate) Verb() string          { return "deprecate" }
func (ReviseRelationType) Verb() string { return "revise relation type" }
func (AddNode) Verb() string            { return "add node" }
func (ClassifyNode) Verb() string       { return "classify node" }
func (VerifyNode) Verb() string         { return "verify node" }
func (MergeNodes) Verb() string         { return "merge nodes" }
func (UnmergeNode) Verb() string        { return "unmerge node" }
func (Relate) Verb() string             { return "relate" }
func (RecordEvidence) Verb() string     { return "record evidence" }
func (LinkEvidence) Verb() string       { return "link evidence" }
func (ReviewEvidence) Verb() string     { return "review evidence" }
func (UpdateSource) Verb() string       { return "update source" }
func (ResolveRecheck) Verb() string     { return "resolve recheck" }
func (CreateIndex) Verb() string        { return "create index" }
func (SetIndexNodes) Verb() string      { return "set index nodes" }
func (MoveIndex) Verb() string          { return "move index" }
func (ScopeIndex) Verb() string         { return "scope index" }
func (RaiseUnresolved) Verb() string    { return "raise unresolved" }
func (SettleUnresolved) Verb() string   { return "settle unresolved" }
func (SetRule) Verb() string            { return "set rule" }
func (RevokeRule) Verb() string         { return "revoke rule" }
func (Invalidate) Verb() string         { return "invalidate" }

// Organizing the semantic layer is the Semantic Agents'; a person may correct
// what they organized. Workers and Task Agents may do none of it.
func (CreateDomain) Allowed() []Role       { return organizers }
func (DefineConcept) Allowed() []Role      { return organizers }
func (ReviseConcept) Allowed() []Role      { return correctors }
func (ReuseConcept) Allowed() []Role       { return organizers }
func (Deprecate) Allowed() []Role          { return correctors }
func (ReviseRelationType) Allowed() []Role { return correctors }
func (DefineRelationType) Allowed() []Role { return organizers }
func (AddNode) Allowed() []Role            { return organizers }
func (ClassifyNode) Allowed() []Role       { return correctors }
func (VerifyNode) Allowed() []Role         { return correctors }
func (MergeNodes) Allowed() []Role         { return correctors }
func (UnmergeNode) Allowed() []Role        { return correctors }
func (Relate) Allowed() []Role             { return correctors }
func (RecordEvidence) Allowed() []Role     { return organizers }
func (LinkEvidence) Allowed() []Role       { return correctors }
func (ReviewEvidence) Allowed() []Role     { return correctors }
func (UpdateSource) Allowed() []Role       { return correctors }
func (ResolveRecheck) Allowed() []Role     { return correctors }
func (CreateIndex) Allowed() []Role        { return organizers }
func (SetIndexNodes) Allowed() []Role      { return organizers }
func (MoveIndex) Allowed() []Role          { return correctors }
func (ScopeIndex) Allowed() []Role         { return correctors }
func (RaiseUnresolved) Allowed() []Role    { return correctors }
func (SettleUnresolved) Allowed() []Role   { return correctors }
func (SetRule) Allowed() []Role            { return people }
func (RevokeRule) Allowed() []Role         { return people }
func (Invalidate) Allowed() []Role         { return correctors }

// Permit checks that caller states who it is and may perform op.
func Permit(caller Caller, op Op) error {
	if err := caller.validate(); err != nil {
		return err
	}
	if !slices.Contains(op.Allowed(), caller.Role) {
		return fmt.Errorf("%w: %s %s may not %s", ErrForbidden, caller.Role, caller.Name, op.Verb())
	}
	return nil
}
