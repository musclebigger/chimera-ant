package semantic

import "fmt"

// State is where an object of the semantic layer stands.
type State string

const (
	// Active: the object is in effect. Domains, concepts, relation types,
	// relations, evidence and indexes are active until invalidated.
	Active State = "active"
	// Invalidated: the object is no longer in effect; it stays, with its
	// references, for history.
	Invalidated State = "invalidated"
	// Unclassified and Classified: a node not yet mapped to a concept, and
	// one that is.
	Unclassified State = "unclassified"
	Classified   State = "classified"
	// Merged: a node whose real entity is another node's, its canonical
	// node; it stays, with its sources, under that node.
	Merged State = "merged"
)

// ObjectKind is one of the six kinds of objects of the semantic layer. A
// relation type is part of the ontology, as concepts are.
type ObjectKind string

const (
	KindDomain       ObjectKind = "domain"
	KindConcept      ObjectKind = "concept"
	KindRelationType ObjectKind = "relation_type"
	KindIndex        ObjectKind = "index"
	KindNode         ObjectKind = "node"
	KindRelation     ObjectKind = "relation"
	KindEvidence     ObjectKind = "evidence"
	// KindEvidenceLink is a piece of evidence linked to a node or a
	// relation, which belongs with Evidence.
	KindEvidenceLink ObjectKind = "evidence_link"
	// KindDataSource is what is told of a data source evidence is read
	// from, which belongs with Evidence.
	KindDataSource ObjectKind = "data_source"
	// KindRecheck is an object a change affected, waiting to be verified
	// again.
	KindRecheck ObjectKind = "recheck"
	// KindUnresolved is what an index leaves to organize later, which
	// belongs with Index.
	KindUnresolved ObjectKind = "unresolved"
	// KindRule is a rule a person set for later semantic judgment.
	KindRule ObjectKind = "rule"
)

// lifecycle is what the objects that are active until invalidated share.
type lifecycle struct {
	State       State
	Created     Stamp
	Invalidated *Invalidation `json:",omitempty"`
}

// Live reports whether the object is in effect.
func (l *lifecycle) Live() bool { return l.State == Active }

func (l *lifecycle) invalidate(what string, inv Invalidation) error {
	if err := required("the reason for invalidating "+what, inv.Reason); err != nil {
		return err
	}
	if l.State == Invalidated {
		return fmt.Errorf("%w: %s is invalidated already", ErrState, what)
	}
	l.State = Invalidated
	l.Invalidated = &inv
	return nil
}

func newLifecycle(at Stamp) lifecycle { return lifecycle{State: Active, Created: at} }

// Domain is a semantic domain: a space of knowledge that its concepts, nodes
// and indexes belong to.
type Domain struct {
	ID          string
	Name        string
	Description string
	lifecycle
}

// NewDomain returns a new domain.
func NewDomain(id, name, description string, at Stamp) (*Domain, error) {
	if err := firstError(required("a domain's ID", id), required("a domain's name", name)); err != nil {
		return nil, err
	}
	return &Domain{ID: id, Name: name, Description: description, lifecycle: newLifecycle(at)}, nil
}

// Invalidate ends the domain. Knowledge Runtime refuses it while live
// objects belong to it, so that nothing is left without its domain.
func (d *Domain) Invalidate(inv Invalidation) error { return d.invalidate("domain "+d.ID, inv) }

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
