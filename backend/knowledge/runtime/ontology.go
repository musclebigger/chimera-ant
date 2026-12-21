package runtime

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"knowledge/semantic"
)

// The ontology by version (#7). The Semantic Agents draft the ontology and
// it takes effect as they judge, checked, with no one to approve it. Each
// commit that changes a concept or a relation type is a version of the
// ontology, numbered from 1: the Semantic Change Log keeps what it changed
// and why, the request it was made by and the run. A concept revised or
// deprecated, or a relation type, has what rests on it rechecked (#14).

// OntologyRevision is a version of the ontology: its number, the semantic
// version it was committed at, the request and the run that made it, why,
// and the concepts and relation types it changed.
type OntologyRevision struct {
	Number  int
	Version Version
	Request string
	Run     string `json:",omitempty"`
	Reason  string `json:",omitempty"`
	Changes []Change
}

// OntologyHistory returns the versions of the ontology, oldest first.
func (rt *Runtime) OntologyHistory(ctx context.Context) ([]OntologyRevision, error) {
	var history []OntologyRevision
	err := rt.store.View(ctx, func(r Reader) error {
		var err error
		history, err = ontologyHistory(r)
		return err
	})
	return history, err
}

func ontologyHistory(r Reader) ([]OntologyRevision, error) {
	var changes []Change
	for _, kind := range []semantic.ObjectKind{semantic.KindConcept, semantic.KindRelationType} {
		of, err := r.Changes(ChangeFilter{Kind: kind})
		if err != nil {
			return nil, err
		}
		changes = append(changes, of...)
	}
	slices.SortFunc(changes, func(a, b Change) int { return int(a.ID - b.ID) })
	requests := map[string]*Request{}
	committed, err := r.Requests(RequestFilter{Status: Committed})
	if err != nil {
		return nil, err
	}
	for _, q := range committed {
		requests[q.ID] = q
	}
	var history []OntologyRevision
	for _, c := range changes {
		if n := len(history); n == 0 || history[n-1].Version != c.Version {
			rev := OntologyRevision{Number: n + 1, Version: c.Version, Request: c.Request}
			if q := requests[c.Request]; q != nil {
				rev.Run, rev.Reason = q.Run, q.Reason
			}
			history = append(history, rev)
		}
		history[len(history)-1].Changes = append(history[len(history)-1].Changes, c)
	}
	return history, nil
}

// Ontology is the ontology as it was at a semantic version: the number of
// the version of it in effect then, 0 before there was any, and the concepts
// and relation types, deprecated ones included.
type Ontology struct {
	Number        int
	Version       Version
	Concepts      []*semantic.Concept
	RelationTypes []*semantic.RelationType
}

// Ontology returns the ontology as it was at semantic version v, or as it
// is now at Latest.
func (rt *Runtime) Ontology(ctx context.Context, v Version) (Ontology, error) {
	var o Ontology
	err := rt.store.Snapshot(ctx, v, func(snap Snapshot) error {
		o.Version = snap.Version()
		ids, err := snap.IDs(semantic.KindConcept)
		if err != nil {
			return err
		}
		for _, id := range ids {
			c, err := snap.Concept(id)
			if err != nil {
				return err
			}
			o.Concepts = append(o.Concepts, c)
		}
		if ids, err = snap.IDs(semantic.KindRelationType); err != nil {
			return err
		}
		for _, id := range ids {
			t, err := snap.RelationType(id)
			if err != nil {
				return err
			}
			o.RelationTypes = append(o.RelationTypes, t)
		}
		return nil
	})
	if err != nil {
		return Ontology{}, err
	}
	history, err := rt.OntologyHistory(ctx)
	for _, rev := range history {
		if rev.Version <= o.Version {
			o.Number = rev.Number
		}
	}
	return o, err
}

// ExportOntology returns the ontology in use now, as a package named
// source: the live domains, and the concepts and relation types neither
// invalidated nor deprecated.
func (rt *Runtime) ExportOntology(ctx context.Context, source string) (semantic.OntologyPackage, error) {
	o, err := rt.Ontology(ctx, Latest)
	if err != nil {
		return semantic.OntologyPackage{}, err
	}
	p := semantic.OntologyPackage{Source: source, Number: o.Number}
	domains := map[string]bool{}
	for _, c := range o.Concepts {
		if c.Usable() != nil {
			continue
		}
		p.Concepts = append(p.Concepts, semantic.PackagedConcept{ID: c.ID, Domain: c.Domain, ConceptTerms: c.Terms(), Version: c.Version})
		domains[c.Domain] = true
	}
	for _, t := range o.RelationTypes {
		if t.Live() && t.Deprecated == nil {
			p.RelationTypes = append(p.RelationTypes, semantic.PackagedRelationType{ID: t.ID, Name: t.Name, Definition: t.Definition,
				Propagates: t.Propagates, Version: t.Version})
		}
	}
	err = rt.store.View(ctx, func(r Reader) error {
		for _, id := range slices.Sorted(maps.Keys(domains)) {
			d, err := r.Domain(id)
			if err != nil {
				return err
			}
			p.Domains = append(p.Domains, semantic.PackagedDomain{ID: d.ID, Name: d.Name, Description: d.Description})
		}
		return nil
	})
	return p, err
}

// reviseConcept says a concept anew; revised, what rests on it is rechecked.
func reviseConcept(tx Tx, id string, terms semantic.ConceptTerms, at semantic.Stamp) error {
	c, err := tx.Concept(id)
	if err != nil {
		return err
	}
	relations, err := relationTypesOf(tx, terms.Relations)
	if err != nil {
		return err
	}
	was := c.Version
	if err := c.Revise(terms, relations, at); err != nil {
		return err
	}
	if c.Version == was {
		return nil
	}
	if err := tx.Save(c); err != nil {
		return err
	}
	return recheck(tx, []Ref{{semantic.KindConcept, c.ID}}, fmt.Sprintf("concept %s revised to version %d", c.ID, c.Version), at)
}

// reuseConcept takes a term to mean a concept already defined: an alias of
// it, if it is not one yet. What the concept means is as it was, so nothing
// resting on it is rechecked.
func reuseConcept(tx Tx, op semantic.ReuseConcept, at semantic.Stamp) error {
	c, err := tx.Concept(op.Concept)
	if err != nil {
		return err
	}
	if op.Term == "" {
		return fmt.Errorf("%w: the term a concept is reused for is required", semantic.ErrInvalid)
	}
	if c.Known(op.Term) {
		return c.Usable()
	}
	terms := c.Terms()
	terms.Aliases = append(slices.Clone(terms.Aliases), op.Term)
	relations, err := relationTypesOf(tx, terms.Relations)
	if err != nil {
		return err
	}
	if err := c.Revise(terms, relations, at); err != nil {
		return err
	}
	return tx.Save(c)
}

// deprecate deprecates a concept or a relation type; what rests on it is
// rechecked, to be organized under what replaces it.
func deprecate(tx Tx, op semantic.Deprecate, at semantic.Stamp) error {
	cause := fmt.Sprintf("%s %s deprecated", op.Kind, op.ID)
	if op.ReplacedBy != "" {
		cause += ", replaced by " + op.ReplacedBy
	}
	switch op.Kind {
	case semantic.KindConcept:
		c, err := tx.Concept(op.ID)
		if err != nil {
			return err
		}
		var by *semantic.Concept
		if op.ReplacedBy != "" {
			if by, err = tx.Concept(op.ReplacedBy); err != nil {
				return err
			}
		}
		if err := c.Deprecate(op.Reason, by, at); err != nil {
			return err
		}
		if err := tx.Save(c); err != nil {
			return err
		}
	case semantic.KindRelationType:
		t, err := tx.RelationType(op.ID)
		if err != nil {
			return err
		}
		var by *semantic.RelationType
		if op.ReplacedBy != "" {
			if by, err = tx.RelationType(op.ReplacedBy); err != nil {
				return err
			}
		}
		if err := t.Deprecate(op.Reason, by, at); err != nil {
			return err
		}
		if err := tx.Save(t); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: concepts and relation types are deprecated, not a %s", semantic.ErrInvalid, op.Kind)
	}
	return recheck(tx, []Ref{{op.Kind, op.ID}}, cause, at)
}

// reviseRelationType says a relation type anew; revised, the relations of it
// are rechecked.
func reviseRelationType(tx Tx, op semantic.ReviseRelationType, at semantic.Stamp) error {
	t, err := tx.RelationType(op.ID)
	if err != nil {
		return err
	}
	was := t.Version
	if err := t.Revise(op.Name, op.Definition, op.Propagates, at); err != nil {
		return err
	}
	if t.Version == was {
		return nil
	}
	if err := tx.Save(t); err != nil {
		return err
	}
	return recheck(tx, []Ref{{semantic.KindRelationType, t.ID}}, fmt.Sprintf("relation type %s revised to version %d", t.ID, t.Version), at)
}

// relationTypesOf returns the relation types with ids.
func relationTypesOf(r Reader, ids []string) ([]*semantic.RelationType, error) {
	var out []*semantic.RelationType
	for _, id := range ids {
		t, err := r.RelationType(id)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}
