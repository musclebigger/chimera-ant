package semantic

import (
	"fmt"
	"slices"
)

// NodeKind is what kind of statement a node makes. These are kinds of
// knowledge, not of any business: what the node is about is its concept.
type NodeKind string

const (
	// Fact: a statement with evidence.
	Fact NodeKind = "fact"
	// Entity: a thing in the world, such as an organization or a person.
	Entity NodeKind = "entity"
	// Claim: a statement put forward, which evidence may support or
	// contradict.
	Claim NodeKind = "claim"
	// Synthesis: a conclusion drawn from other nodes.
	Synthesis NodeKind = "synthesis"
)

// Verification is whether the Semantic Agents found a node's statement to
// hold. It is theirs to judge: evidence linked to a node does not make it hold,
// and a claim stays unverified until they verify it.
type Verification string

const (
	Unverified Verification = "unverified"
	Verified   Verification = "verified"
	Refuted    Verification = "refuted"
)

// Source is a candidate node of the knowledge production layer that a node
// comes from: a Worker's work, and the candidate in it.
type Source struct {
	Work      string
	Candidate string
}

// Node is a node of the semantic layer: a statement the Semantic Agents
// organized out of what the Workers produced. It is not a Worker's candidate
// node, which stays in the production layer as a fact of production; it
// traces back to the candidates it comes from, and its identity is stable.
type Node struct {
	ID        string
	Domain    string
	Kind      NodeKind
	Statement string
	// State is Unclassified, Classified, Merged or Invalidated.
	State State
	// Verification is Verified or Refuted once the Semantic Agents verify
	// it; empty, it is unverified, as nodes written before verification was
	// kept are. Verified tells it.
	Verification Verification `json:",omitempty"`
	// Concept is the concept the node is classified under.
	Concept string `json:",omitempty"`
	// MergedInto is the canonical node of a merged node.
	MergedInto string `json:",omitempty"`
	// Sources are the candidates the node comes from; DerivedFrom the nodes
	// a synthesis is drawn from.
	Sources     []Source `json:",omitempty"`
	DerivedFrom []string `json:",omitempty"`
	Created     Stamp
	Updated     Stamp
	Invalidated *Invalidation `json:",omitempty"`
}

// AskForWork is what a node no Work holds is refused with: the way to have it
// looked into, facts coming only from Work accepted.
const AskForWork = "what no Work holds, raise as an open item of weak evidence or of a conflict, for Task Agents to have it looked into"

// NewNode returns a new, unclassified node of domain. A fact, an entity or a
// claim comes from at least one candidate; a synthesis is drawn from at
// least two live nodes. Knowledge Runtime checks that the candidates exist.
func NewNode(id string, domain *Domain, kind NodeKind, statement string, sources []Source, derivedFrom []*Node, at Stamp) (*Node, error) {
	if err := firstError(required("a node's ID", id), required("a node's statement", statement)); err != nil {
		return nil, err
	}
	if !domain.Live() {
		return nil, fmt.Errorf("%w: domain %s is invalidated", ErrState, domain.ID)
	}
	n := &Node{ID: id, Domain: domain.ID, Kind: kind, Statement: statement, State: Unclassified, Created: at, Updated: at}
	for _, s := range sources {
		if s.Work == "" || s.Candidate == "" {
			return nil, fmt.Errorf("%w: a node's source names a work and a candidate", ErrInvalid)
		}
		if !slices.Contains(n.Sources, s) {
			n.Sources = append(n.Sources, s)
		}
	}
	for _, d := range derivedFrom {
		if !d.Live() {
			return nil, fmt.Errorf("%w: node %s is %s", ErrState, d.ID, d.State)
		}
		if !slices.Contains(n.DerivedFrom, d.ID) {
			n.DerivedFrom = append(n.DerivedFrom, d.ID)
		}
	}
	switch kind {
	case Fact, Entity, Claim:
		if len(n.Sources) == 0 {
			return nil, fmt.Errorf("%w: a %s node comes from at least one candidate; %s", ErrInvalid, kind, AskForWork)
		}
	case Synthesis:
		if len(n.DerivedFrom) < 2 {
			return nil, fmt.Errorf("%w: a synthesis is drawn from at least two nodes", ErrInvalid)
		}
	default:
		return nil, fmt.Errorf("%w: unknown node kind %q", ErrInvalid, kind)
	}
	return n, nil
}

// Live reports whether the node is in effect: neither merged nor
// invalidated.
func (n *Node) Live() bool { return n.State == Unclassified || n.State == Classified }

// Classify classifies the node under concept, a live concept of its domain.
// Classifying it under the concept it is classified under changes nothing.
func (n *Node) Classify(c *Concept, at Stamp) error {
	switch {
	case !n.Live():
		return fmt.Errorf("%w: node %s is %s", ErrState, n.ID, n.State)
	case c.Domain != n.Domain:
		return fmt.Errorf("%w: concept %s is of domain %s, node %s of domain %s", ErrInvalid, c.ID, c.Domain, n.ID, n.Domain)
	case n.Concept == c.ID:
		return nil
	}
	if err := c.Usable(); err != nil {
		return err
	}
	n.State, n.Concept, n.Updated = Classified, c.ID, at
	return nil
}

// Verify records whether the node's statement holds, as the Semantic Agents,
// or a person correcting them, found. Verifying it as it is changes nothing.
func (n *Node) Verify(v Verification, at Stamp) error {
	switch {
	case !slices.Contains([]Verification{Unverified, Verified, Refuted}, v):
		return fmt.Errorf("%w: a node is verified, refuted or unverified, not %q", ErrInvalid, v)
	case !n.Live():
		return fmt.Errorf("%w: node %s is %s", ErrState, n.ID, n.State)
	case n.Verified() == v:
		return nil
	}
	// Unverified is kept one way, as it was before verification was kept.
	n.Verification, n.Updated = v, at
	if v == Unverified {
		n.Verification = ""
	}
	return nil
}

// Verified is the node's verification.
func (n *Node) Verified() Verification {
	if n.Verification == "" {
		return Unverified
	}
	return n.Verification
}

// MergeInto makes the node one with canonical, a live node standing for the
// same real entity: the node stays, with its sources and evidence, merged
// into canonical. Knowledge Runtime makes the indexes organizing the node
// organize canonical instead, or refuses the merge. New relations go to
// canonical; the relations made before stay as they were. A merge made in
// error is undone (Unmerge).
func (n *Node) MergeInto(canonical *Node, at Stamp) error {
	switch {
	case n.ID == canonical.ID:
		return fmt.Errorf("%w: node %s cannot be merged into itself", ErrInvalid, n.ID)
	case !n.Live():
		return fmt.Errorf("%w: node %s is %s", ErrState, n.ID, n.State)
	case !canonical.Live():
		return fmt.Errorf("%w: node %s is %s", ErrState, canonical.ID, canonical.State)
	}
	n.State, n.MergedInto, n.Updated = Merged, canonical.ID, at
	return nil
}

// Unmerge takes the node back out of the node it was merged into, as it was:
// classified under its concept, if it was, or not; its sources, evidence and
// relations it never lost.
func (n *Node) Unmerge(at Stamp) error {
	if n.State != Merged {
		return fmt.Errorf("%w: node %s is %s, not merged", ErrState, n.ID, n.State)
	}
	n.State, n.MergedInto, n.Updated = Unclassified, "", at
	if n.Concept != "" {
		n.State = Classified
	}
	return nil
}

// Invalidate ends the node. Knowledge Runtime refuses it while live
// relations or indexes refer to it.
func (n *Node) Invalidate(inv Invalidation) error {
	if err := required("the reason for invalidating node "+n.ID, inv.Reason); err != nil {
		return err
	}
	if n.State == Invalidated {
		return fmt.Errorf("%w: node %s is invalidated already", ErrState, n.ID)
	}
	n.State, n.Invalidated, n.Updated = Invalidated, &inv, inv.Stamp
	return nil
}
