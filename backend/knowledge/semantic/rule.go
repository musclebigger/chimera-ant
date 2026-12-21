package semantic

import (
	"fmt"
	"slices"
)

// Rules people set for later semantic judgment (#13). A correction of a
// result corrects that result only; a rule says how judgment is to go from
// now on, within the scope it names, never beyond. A rule is a person's:
// the Semantic Agents read the rules that apply and keep to them, and may
// record that new evidence conflicts with one, but never overwrite or revoke
// it. One that says nodes stay apart is kept by Knowledge Runtime itself, at
// commit; any other the Semantic Agents apply, saying why.

// RuleScope is where a rule applies: in a domain, to a concept's members, to
// a task, from a semantic version on; an empty field limits nothing.
type RuleScope struct {
	Domain  string `json:",omitempty"`
	Concept string `json:",omitempty"`
	Task    string `json:",omitempty"`
	// From is the semantic version the rule applies from.
	From int `json:",omitempty"`
}

// RuleState is whether a rule is in effect.
type RuleState string

const (
	RuleActive  RuleState = "active"
	RuleRevoked RuleState = "revoked"
)

// Rule is what a person set for later judgment: what it says, where it
// applies, and, when it is one Knowledge Runtime keeps, the nodes it keeps
// apart. It is at a version, revised to the next, never overwritten.
type Rule struct {
	ID        string
	Statement string
	Scope     RuleScope
	// Apart, if any, are nodes no merge is to make one: two of them merged
	// into each other, or into one node, are refused.
	Apart   []string `json:",omitempty"`
	Version int
	State   RuleState
	// Revoked says why it was revoked.
	Revoked string `json:",omitempty"`
	Created Stamp
	Updated Stamp
}

// NewRule returns a rule in effect, at its first version.
func NewRule(id, statement string, scope RuleScope, apart []string, at Stamp) (*Rule, error) {
	r := &Rule{ID: id, Version: 1, State: RuleActive, Created: at, Updated: at}
	if err := firstError(required("a rule's ID", id), r.say(statement, scope, apart)); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Rule) say(statement string, scope RuleScope, apart []string) error {
	if err := required("what a rule says", statement); err != nil {
		return err
	}
	var nodes []string
	for _, n := range apart {
		if n != "" && !slices.Contains(nodes, n) {
			nodes = append(nodes, n)
		}
	}
	if len(apart) > 0 && len(nodes) < 2 {
		return fmt.Errorf("%w: a rule keeps two nodes or more apart", ErrInvalid)
	}
	slices.Sort(nodes)
	r.Statement, r.Scope, r.Apart = statement, scope, nodes
	return nil
}

// Revise makes the rule say statement, within scope, keeping apart the nodes
// apart, at its next version. Saying it as it is changes nothing.
func (r *Rule) Revise(statement string, scope RuleScope, apart []string, at Stamp) error {
	if r.State != RuleActive {
		return fmt.Errorf("%w: rule %s is %s", ErrState, r.ID, r.State)
	}
	was := *r
	if err := r.say(statement, scope, apart); err != nil {
		*r = was
		return err
	}
	if r.Statement != was.Statement || r.Scope != was.Scope || !slices.Equal(r.Apart, was.Apart) {
		r.Version, r.Updated = r.Version+1, at
	}
	return nil
}

// Revoke ends the rule, for reason; it stays, with what it said.
func (r *Rule) Revoke(reason string, at Stamp) error {
	if r.State != RuleActive {
		return fmt.Errorf("%w: rule %s is %s", ErrState, r.ID, r.State)
	}
	if err := required("why rule "+r.ID+" is revoked", reason); err != nil {
		return err
	}
	r.State, r.Revoked, r.Version, r.Updated = RuleRevoked, reason, r.Version+1, at
	return nil
}

// Live reports whether the rule is in effect: not revoked.
func (r *Rule) Live() bool { return r.State == RuleActive }

// Applies reports whether the rule is in effect where scope is: in its
// domain, for its concept and its task, at a version it applies from.
func (r *Rule) Applies(scope RuleScope) bool {
	return r.Live() &&
		(r.Scope.Domain == "" || r.Scope.Domain == scope.Domain) &&
		(r.Scope.Concept == "" || r.Scope.Concept == scope.Concept) &&
		(r.Scope.Task == "" || r.Scope.Task == scope.Task) &&
		r.Scope.From <= scope.From
}
