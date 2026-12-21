package semantic

import (
	"fmt"
	"slices"
)

// The ontology is the concepts and the relation types in effect. The system
// presets none: the Semantic Agents draft them from what the Workers
// produced, and they take effect as the Semantic Agents judge, with no one to
// approve them (#7). The ontology evolves by version: a concept or a relation
// type revised is at its next version, and the Semantic Change Log keeps
// every version it was at; one deprecated stays, with what it was.

// Concept is a concept of the ontology, in a domain: its stable ID, the name
// it goes by and its aliases, what it means and where it applies, what its
// members are described by and the relation types they take part in, and
// where it came from.
type Concept struct {
	ID         string
	Domain     string
	Name       string
	Aliases    []string `json:",omitempty"`
	Definition string
	// Scope says where the concept applies, beyond its domain.
	Scope string `json:",omitempty"`
	// Attributes are what its members are described by. Relations, if any,
	// are the relation types its members take part in, and the only ones.
	Attributes []string `json:",omitempty"`
	Relations  []string `json:",omitempty"`
	// Source says where it came from: drafted from a run's work, or brought
	// in by an ontology package.
	Source string `json:",omitempty"`
	// Version is the concept's version, from 1.
	Version    int
	Deprecated *Deprecation `json:",omitempty"`
	lifecycle
	Updated Stamp
}

// ConceptTerms are what a concept is said to be: its name and aliases, its
// definition and scope, its members' attributes and relation types, and its
// source.
type ConceptTerms struct {
	Name, Definition, Scope, Source string
	Aliases, Attributes, Relations  []string
}

// Deprecation is a concept or a relation type no longer to be used: why,
// and what replaces it, if anything.
type Deprecation struct {
	Stamp
	Reason     string
	ReplacedBy string `json:",omitempty"`
}

// NewConcept returns a new concept of domain, at its first version, as
// terms say, its relation types relations.
func NewConcept(id string, domain *Domain, terms ConceptTerms, relations []*RelationType, at Stamp) (*Concept, error) {
	if err := required("a concept's ID", id); err != nil {
		return nil, err
	}
	if !domain.Live() {
		return nil, fmt.Errorf("%w: domain %s is invalidated", ErrState, domain.ID)
	}
	c := &Concept{ID: id, Domain: domain.ID, Version: 1, lifecycle: newLifecycle(at), Updated: at}
	if err := c.say(terms, relations); err != nil {
		return nil, err
	}
	return c, nil
}

// say makes the concept what terms say, its members taking part in the
// relation types relations, which are in use, or were said before.
func (c *Concept) say(terms ConceptTerms, relations []*RelationType) error {
	if err := firstError(required("a concept's name", terms.Name), required("a concept's definition", terms.Definition)); err != nil {
		return err
	}
	for _, t := range relations {
		// A relation type deprecated since the concept said it may stay.
		if err := t.Usable(); err != nil && (!t.Live() || !slices.Contains(c.Relations, t.ID)) {
			return err
		}
	}
	// What its members take part in are the relation types it was given.
	var said []string
	for _, t := range relations {
		said = append(said, t.ID)
	}
	c.Name, c.Definition, c.Scope, c.Source = terms.Name, terms.Definition, terms.Scope, terms.Source
	c.Aliases, c.Attributes, c.Relations = set(terms.Aliases, terms.Name), set(terms.Attributes, ""), set(said, "")
	return nil
}

// set returns values each once, in order, but for none.
func set(values []string, none string) []string {
	var out []string
	for _, v := range values {
		if v != "" && v != none && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

// Terms returns what the concept is said to be.
func (c *Concept) Terms() ConceptTerms {
	return ConceptTerms{Name: c.Name, Definition: c.Definition, Scope: c.Scope, Source: c.Source,
		Aliases: c.Aliases, Attributes: c.Attributes, Relations: c.Relations}
}

// Revise makes the concept what terms say, its relation types relations, at
// its next version. Saying it as it is changes nothing.
func (c *Concept) Revise(terms ConceptTerms, relations []*RelationType, at Stamp) error {
	if err := c.Usable(); err != nil {
		return err
	}
	was := *c
	if err := c.say(terms, relations); err != nil {
		*c = was
		return err
	}
	if !slices.Equal(c.Aliases, was.Aliases) || !slices.Equal(c.Attributes, was.Attributes) || !slices.Equal(c.Relations, was.Relations) ||
		c.Name != was.Name || c.Definition != was.Definition || c.Scope != was.Scope || c.Source != was.Source {
		c.Version, c.Updated = c.Version+1, at
	}
	return nil
}

// Known reports whether the concept goes by term: its name or an alias.
func (c *Concept) Known(term string) bool { return term == c.Name || slices.Contains(c.Aliases, term) }

// Deprecate takes in that the concept is no longer to be used, for reason,
// replaced by replacement, a usable concept of its domain, or by none.
func (c *Concept) Deprecate(reason string, replacement *Concept, at Stamp) error {
	if err := c.Usable(); err != nil {
		return err
	}
	d := &Deprecation{Stamp: at, Reason: reason}
	if replacement != nil {
		switch err := replacement.Usable(); {
		case err != nil:
			return err
		case replacement.ID == c.ID:
			return fmt.Errorf("%w: concept %s cannot replace itself", ErrInvalid, c.ID)
		case replacement.Domain != c.Domain:
			return fmt.Errorf("%w: concept %s is of domain %s, concept %s of domain %s", ErrInvalid, replacement.ID, replacement.Domain, c.ID, c.Domain)
		}
		d.ReplacedBy = replacement.ID
	}
	if err := required("why concept "+c.ID+" is deprecated", reason); err != nil {
		return err
	}
	c.Deprecated, c.Version, c.Updated = d, c.Version+1, at
	return nil
}

// Usable reports, as an error, whether the concept may be used: live and not
// deprecated.
func (c *Concept) Usable() error {
	switch {
	case !c.Live():
		return fmt.Errorf("%w: concept %s is invalidated", ErrState, c.ID)
	case c.Deprecated != nil:
		return fmt.Errorf("%w: concept %s is deprecated", ErrState, c.ID)
	}
	return nil
}

// Allows reports, as an error, whether a member of the concept may take part
// in a relation of type t.
func (c *Concept) Allows(t *RelationType) error {
	if len(c.Relations) > 0 && !slices.Contains(c.Relations, t.ID) {
		return fmt.Errorf("%w: members of concept %s take part in relations of %v, not of %s", ErrInvalid, c.ID, c.Relations, t.ID)
	}
	return nil
}

// Invalidate ends the concept. Knowledge Runtime refuses it while live nodes
// are classified under it.
func (c *Concept) Invalidate(inv Invalidation) error { return c.invalidate("concept "+c.ID, inv) }

// RelationType is a type of relation the ontology defines, such as one
// thing supporting or contradicting another: the system presets none.
// Propagates says that a relation of it makes its To depend on its From, as
// one thing derived from another does: a change of the From affects the To.
// A relation of any other type carries no change between its ends.
type RelationType struct {
	ID         string
	Name       string
	Definition string
	Propagates bool `json:",omitempty"`
	// Source says where it came from, as a concept's does.
	Source     string `json:",omitempty"`
	Version    int
	Deprecated *Deprecation `json:",omitempty"`
	lifecycle
	Updated Stamp
}

// NewRelationType returns a new relation type, at its first version.
func NewRelationType(id, name, definition string, propagates bool, source string, at Stamp) (*RelationType, error) {
	if err := firstError(required("a relation type's ID", id), required("a relation type's name", name),
		required("a relation type's definition", definition)); err != nil {
		return nil, err
	}
	return &RelationType{ID: id, Name: name, Definition: definition, Propagates: propagates, Source: source, Version: 1,
		lifecycle: newLifecycle(at), Updated: at}, nil
}

// Revise makes the relation type what name, definition and propagates say,
// at its next version. Saying it as it is changes nothing.
func (t *RelationType) Revise(name, definition string, propagates bool, at Stamp) error {
	if err := t.Usable(); err != nil {
		return err
	}
	if err := firstError(required("a relation type's name", name), required("a relation type's definition", definition)); err != nil {
		return err
	}
	if name == t.Name && definition == t.Definition && propagates == t.Propagates {
		return nil
	}
	t.Name, t.Definition, t.Propagates, t.Version, t.Updated = name, definition, propagates, t.Version+1, at
	return nil
}

// Deprecate takes in that the relation type is no longer to be used, for
// reason, replaced by replacement, a usable relation type, or by none.
func (t *RelationType) Deprecate(reason string, replacement *RelationType, at Stamp) error {
	if err := t.Usable(); err != nil {
		return err
	}
	d := &Deprecation{Stamp: at, Reason: reason}
	if replacement != nil {
		if err := replacement.Usable(); err != nil {
			return err
		}
		if replacement.ID == t.ID {
			return fmt.Errorf("%w: relation type %s cannot replace itself", ErrInvalid, t.ID)
		}
		d.ReplacedBy = replacement.ID
	}
	if err := required("why relation type "+t.ID+" is deprecated", reason); err != nil {
		return err
	}
	t.Deprecated, t.Version, t.Updated = d, t.Version+1, at
	return nil
}

// Usable reports, as an error, whether the relation type may be used: live
// and not deprecated.
func (t *RelationType) Usable() error {
	switch {
	case !t.Live():
		return fmt.Errorf("%w: relation type %s is invalidated", ErrState, t.ID)
	case t.Deprecated != nil:
		return fmt.Errorf("%w: relation type %s is deprecated", ErrState, t.ID)
	}
	return nil
}

// Invalidate ends the relation type. Knowledge Runtime refuses it while live
// relations are of it.
func (t *RelationType) Invalidate(inv Invalidation) error {
	return t.invalidate("relation type "+t.ID, inv)
}
