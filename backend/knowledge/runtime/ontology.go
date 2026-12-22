package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	err = rt.store.View(ctx, func(r Reader) (err error) {
		o.Number, err = ontologyNumber(r, o.Version)
		return err
	})
	return o, err
}

// ontologyNumber returns the number of the version of the ontology in effect
// at semantic version v: how many commits up to it changed the ontology.
func ontologyNumber(r Reader, v Version) (int, error) {
	versions := map[Version]bool{}
	for _, kind := range []semantic.ObjectKind{semantic.KindConcept, semantic.KindRelationType} {
		changes, err := r.Changes(ChangeFilter{Kind: kind})
		if err != nil {
			return 0, err
		}
		for _, c := range changes {
			if c.Version <= v {
				versions[c.Version] = true
			}
		}
	}
	return len(versions), nil
}

// ExportOntology returns the ontology in use now, as a package named
// source: the live domains, the concepts neither invalidated nor deprecated,
// and the relation types in use, with those deprecated that a concept carried
// still says its members take part in, so that what it allows is told whole.
func (rt *Runtime) ExportOntology(ctx context.Context, source string) (semantic.OntologyPackage, error) {
	o, err := rt.Ontology(ctx, Latest)
	if err != nil {
		return semantic.OntologyPackage{}, err
	}
	p := semantic.OntologyPackage{Source: source, Number: o.Number}
	said := map[string]bool{}
	for _, c := range o.Concepts {
		if c.Usable() != nil {
			continue
		}
		p.Concepts = append(p.Concepts, semantic.PackagedConcept{ID: c.ID, Domain: c.Domain, ConceptTerms: c.Terms(), Version: c.Version})
		for _, id := range c.Relations {
			said[id] = true
		}
	}
	for _, t := range o.RelationTypes {
		if t.Live() && (t.Deprecated == nil || said[t.ID]) {
			p.RelationTypes = append(p.RelationTypes, semantic.PackagedRelationType{ID: t.ID, Name: t.Name, Definition: t.Definition,
				Propagates: t.Propagates, Source: t.Source, Deprecated: t.Deprecated != nil, Version: t.Version})
		}
	}
	err = rt.store.Snapshot(ctx, o.Version, func(snap Snapshot) error {
		ids, err := snap.IDs(semantic.KindDomain)
		if err != nil {
			return err
		}
		for _, id := range ids {
			d, err := snap.Domain(id)
			if err != nil {
				return err
			}
			if d.Live() {
				p.Domains = append(p.Domains, semantic.PackagedDomain{ID: d.ID, Name: d.Name, Description: d.Description})
			}
		}
		return nil
	})
	return p, err
}

// reviseConcept says a concept anew.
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
	return tx.Save(c)
}

// reuseConcept takes a term to mean a concept already defined: an alias of
// it, if it is not one yet.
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

// deprecate deprecates a concept or a relation type.
func deprecate(tx Tx, op semantic.Deprecate, at semantic.Stamp) error {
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
		return tx.Save(c)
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
		return tx.Save(t)
	}
	return fmt.Errorf("%w: concepts and relation types are deprecated, not a %s", semantic.ErrInvalid, op.Kind)
}

// reviseRelationType says a relation type anew.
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
	return tx.Save(t)
}

// ontologyImpact rechecks what the ontology changes a request committed
// affect, as they are once it settled: what rests on a concept or a relation
// type revised or deprecated, a relation type's relations, and, of one that
// propagated, what its relations carried a change to. An alias added changes
// no meaning, and affects nothing.
func ontologyImpact(tx Tx, changes []Change, at semantic.Stamp) error {
	for _, c := range changes {
		if c.Type == Created || (c.Kind != semantic.KindConcept && c.Kind != semantic.KindRelationType) || !meaningChanged(c) {
			continue
		}
		ref := Ref{c.Kind, c.Object}
		all, err := affected(tx, []Ref{ref})
		if err != nil {
			return err
		}
		var before, after struct {
			Propagates bool
			Version    int
			Deprecated *semantic.Deprecation
		}
		if err := errors.Join(json.Unmarshal(c.Before, &before), json.Unmarshal(c.After, &after)); err != nil {
			return err
		}
		if c.Kind == semantic.KindRelationType && before.Propagates {
			carried, err := carriedTo(tx, ref, all)
			if err != nil {
				return err
			}
			all = append(all, carried...)
		}
		how := fmt.Sprintf("revised to version %d", after.Version)
		if after.Deprecated != nil && before.Deprecated == nil {
			how = "deprecated"
			if after.Deprecated.ReplacedBy != "" {
				how += ", replaced by " + after.Deprecated.ReplacedBy
			}
		}
		if err := reopen(tx, all, fmt.Sprintf("%s %s %s", c.Kind, c.Object, how), at); err != nil {
			return err
		}
	}
	return nil
}

// meaningChanged reports whether a change of a concept or a relation type
// changed more than adding aliases: one taken back says the term was taken
// wrongly to mean it.
func meaningChanged(c Change) bool {
	var before, after struct{ Aliases []string }
	if json.Unmarshal(c.Before, &before) != nil || json.Unmarshal(c.After, &after) != nil {
		return true
	}
	for _, a := range before.Aliases {
		if !slices.Contains(after.Aliases, a) {
			return true
		}
	}
	strip := func(obj json.RawMessage) []byte {
		var fields map[string]json.RawMessage
		if json.Unmarshal(content(c.Kind, obj), &fields) != nil {
			return obj
		}
		delete(fields, "Aliases")
		data, _ := json.Marshal(fields) // a map of raw values marshals
		return data
	}
	return !bytes.Equal(strip(c.Before), strip(c.After))
}

// carriedTo returns what the relations of the relation type ref carried a
// change to while it propagated, but for what affected holds already: their
// To nodes, and what rests on them. A request changing the type invalidates
// none of them (alone), so they are the relations in effect.
func carriedTo(tx Tx, ref Ref, affected []Affected) ([]Affected, error) {
	seen := map[Ref]bool{ref: true}
	for _, a := range affected {
		seen[a.Ref] = true
	}
	refs, err := tx.Referrers(ref.Kind, ref.ID)
	if err != nil {
		return nil, err
	}
	var queue []step
	for _, x := range refs {
		if x.Kind != semantic.KindRelation {
			continue
		}
		rel, err := tx.Relation(x.ID)
		if err != nil {
			return nil, err
		}
		to := Ref{semantic.KindNode, rel.To}
		if !seen[to] {
			seen[to] = true
			queue = append(queue, step{to, []Ref{ref, x, to}})
		}
	}
	var all []Affected
	for _, s := range queue {
		all = append(all, Affected{Ref: s.ref, Path: s.path})
	}
	rest, err := walk(tx, queue, seen)
	return append(all, rest...), err
}

// changedOnce returns what op changes that a request changes once: a
// concept, a relation type, a rule.
func changedOnce(op semantic.Op) (Ref, bool) {
	switch o := op.(type) {
	case semantic.SetRule:
		return Ref{semantic.KindRule, o.ID}, true
	case semantic.RevokeRule:
		return Ref{semantic.KindRule, o.ID}, true
	}
	return ontologyTarget(op)
}

// ontologyTarget returns the concept or the relation type op changes, if any.
func ontologyTarget(op semantic.Op) (Ref, bool) {
	switch o := op.(type) {
	case semantic.DefineConcept:
		return Ref{semantic.KindConcept, o.ID}, true
	case semantic.ReviseConcept:
		return Ref{semantic.KindConcept, o.Concept}, true
	case semantic.ReuseConcept:
		return Ref{semantic.KindConcept, o.Concept}, true
	case semantic.Deprecate:
		return Ref{o.Kind, o.ID}, true
	case semantic.DefineRelationType:
		return Ref{semantic.KindRelationType, o.ID}, true
	case semantic.ReviseRelationType:
		return Ref{semantic.KindRelationType, o.ID}, true
	case semantic.Invalidate:
		if o.Kind == semantic.KindConcept || o.Kind == semantic.KindRelationType {
			return Ref{o.Kind, o.ID}, true
		}
	}
	return Ref{}, false
}

// alone reports, as an error, whether ops change what the ontology means, a
// concept or a relation type revised, deprecated or invalidated, along with
// anything but the ontology. What every other operation does may depend on
// the ontology at the point it is applied (a relation type propagating or
// not, when a dependency is walked; a concept's constraints), while what the
// change affects is rechecked only once the request settled: in one request
// they would be judged against an ontology the request does not leave. They
// go in the requests before or after it.
func alone(ops []semantic.Op) error {
	meaning, other := -1, -1
	for i, op := range ops {
		switch o := op.(type) {
		case semantic.ReviseConcept, semantic.Deprecate, semantic.ReviseRelationType:
			meaning = i
			continue
		case semantic.Invalidate:
			if o.Kind == semantic.KindConcept || o.Kind == semantic.KindRelationType {
				meaning = i
				continue
			}
		case semantic.CreateDomain:
			continue
		}
		if _, ok := ontologyTarget(op); !ok {
			other = i
		}
	}
	if meaning >= 0 && other >= 0 {
		return fmt.Errorf("op %d (%s): %w: a request that changes what the ontology means, as op %d (%s) does, takes nothing but the ontology: send it in a request of its own",
			other+1, ops[other].Verb(), semantic.ErrInvalid, meaning+1, ops[meaning].Verb())
	}
	return nil
}

// judgedSince reports, as an error wrapping ErrConflict, whether a concept
// or a relation type ops judge by changed what it means after base: the
// concept a node is classified under, or taken back under, out of a merge; a
// concept reused; a relation's type,
// and the concepts of its ends, whose members take part in the relations they
// allow, and under which the ends were when it was judged; the concepts
// an index covers; the relation types a concept says its members take part
// in; what replaces one deprecated. The judgment was made on what it no
// longer is, and is told so before anything else it now trips; one made,
// or given an alias, since changed no meaning.
func judgedSince(r Reader, base Version, ops []semantic.Op) error {
	var refs []Ref
	add := func(kind semantic.ObjectKind, ids ...string) {
		for _, id := range ids {
			if ref := (Ref{kind, id}); id != "" && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	// The nodes the request classifies before relating them are judged by
	// what it classifies them under; that, and the node, by the base.
	classified := map[string]bool{}
	for _, op := range ops {
		switch o := op.(type) {
		case semantic.ClassifyNode:
			add(semantic.KindConcept, o.Concept)
			classified[o.Node] = true
		case semantic.Relate:
			add(semantic.KindRelationType, o.Type)
			for _, end := range []string{o.From, o.To} {
				if classified[end] {
					continue
				}
				n, err := r.Node(end)
				switch {
				case IsNotFound(err):
					continue
				case err != nil:
					return err
				}
				add(semantic.KindConcept, n.Concept)
				if err := classifiedSince(r, base, end); err != nil {
					return err
				}
			}
		case semantic.ReuseConcept:
			add(semantic.KindConcept, o.Concept)
		case semantic.UnmergeNode:
			// Taken back, it is classified again under its concept.
			n, err := r.Node(o.Node)
			switch {
			case IsNotFound(err):
			case err != nil:
				return err
			default:
				add(semantic.KindConcept, n.Concept)
			}
		case semantic.CreateIndex:
			add(semantic.KindConcept, o.Concepts...)
		case semantic.ScopeIndex:
			add(semantic.KindConcept, o.Concepts...)
		case semantic.DefineConcept:
			add(semantic.KindRelationType, o.Relations...)
		case semantic.ReviseConcept:
			add(semantic.KindRelationType, o.Relations...)
		case semantic.Deprecate:
			add(o.Kind, o.ReplacedBy)
		}
	}
	for _, ref := range refs {
		later, err := r.Changes(ChangeFilter{Since: base, Kind: ref.Kind, Object: ref.ID})
		if err != nil {
			return err
		}
		// One made since had no meaning the judgment could have missed.
		changed := func(c Change) bool { return c.Type != Created && meaningChanged(c) }
		if i := slices.IndexFunc(later, changed); i >= 0 {
			return fmt.Errorf("%w: %s %s, which the request judges by, changed what it means by version %d, after base version %d",
				ErrConflict, ref.Kind, ref.ID, later[i].Version, base)
		}
	}
	return nil
}

// classifiedSince reports, as an error wrapping ErrConflict, whether the
// node came under another concept after base: what is judged of it as a
// member of the concept it was under no longer holds of it.
func classifiedSince(r Reader, base Version, node string) error {
	later, err := r.Changes(ChangeFilter{Since: base, Kind: semantic.KindNode, Object: node})
	if err != nil {
		return err
	}
	for _, c := range later {
		var before, after struct{ Concept string }
		if c.Before != nil {
			if err := json.Unmarshal(c.Before, &before); err != nil {
				return err
			}
		}
		if err := json.Unmarshal(c.After, &after); err != nil {
			return err
		}
		if c.Type != Created && before.Concept != after.Concept {
			return fmt.Errorf("%w: node %s, which the request judges by, came under concept %q by version %d, after base version %d",
				ErrConflict, node, after.Concept, c.Version, base)
		}
	}
	return nil
}

// keepsTo reports, as an error, whether the node's live relations are of the
// relation types the concept's members take part in, for it to be classified
// under it.
func keepsTo(r Reader, n *semantic.Node, c *semantic.Concept) error {
	if len(c.Relations) == 0 {
		return nil
	}
	refs, err := r.Referrers(semantic.KindNode, n.ID)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if ref.Kind != semantic.KindRelation {
			continue
		}
		rel, err := r.Relation(ref.ID)
		if err != nil {
			return err
		}
		t, err := r.RelationType(rel.Type)
		if err != nil {
			return err
		}
		if err := c.Allows(t); err != nil {
			return fmt.Errorf("node %s, in relation %s: %w", n.ID, rel.ID, err)
		}
	}
	return nil
}

// conforms reports, as an error, whether a node or a relation in effect keeps
// to the relation types the concepts of the nodes in it say their members
// take part in.
func conforms(r Reader, ref Ref) error {
	switch ref.Kind {
	case semantic.KindNode:
		// A node refuted no longer holds, to keep to anything.
		n, err := r.Node(ref.ID)
		if err != nil || n.Concept == "" || !n.Live() || n.Verification == semantic.Refuted {
			return err
		}
		c, err := r.Concept(n.Concept)
		if err != nil {
			return err
		}
		return keepsTo(r, n, c)
	case semantic.KindRelation:
		rel, err := r.Relation(ref.ID)
		if err != nil || !rel.Live() {
			return err
		}
		t, err := r.RelationType(rel.Type)
		if err != nil {
			return err
		}
		for _, end := range []string{rel.From, rel.To} {
			n, err := r.Node(end)
			if err != nil {
				return err
			}
			if n.Concept == "" {
				continue
			}
			c, err := r.Concept(n.Concept)
			if err != nil {
				return err
			}
			if err := c.Allows(t); err != nil {
				return fmt.Errorf("relation %s, node %s: %w", rel.ID, end, err)
			}
		}
	}
	return nil
}

// keepsToOntology reports, as an error, whether what a request committed
// keeps to the ontology as the request leaves it: its nodes and relations in
// effect, a node it classified, a concept an index came to cover and a
// relation type a concept came to say in use, a relation it made of a type in
// use, and what a recheck it resolved found to hold. What replaces a
// deprecated concept or relation type stays, as what refers to it.
func keepsToOntology(r Reader, changes []Change) error {
	for _, c := range changes {
		ref := Ref{c.Kind, c.Object}
		switch c.Kind {
		case semantic.KindNode:
			if err := conforms(r, ref); err != nil {
				return err
			}
			// A node classified by the request is under a concept in use.
			var before, after struct{ Concept string }
			if c.Before != nil {
				if err := json.Unmarshal(c.Before, &before); err != nil {
					return err
				}
			}
			if err := json.Unmarshal(c.After, &after); err != nil {
				return err
			}
			if after.Concept != "" && after.Concept != before.Concept {
				concept, err := r.Concept(after.Concept)
				if err != nil {
					return err
				}
				if err := concept.Usable(); err != nil {
					return fmt.Errorf("node %s: %w", c.Object, err)
				}
			}
		case semantic.KindRelation:
			if err := conforms(r, ref); err != nil {
				return err
			}
			if c.Type != Created {
				continue
			}
			rel, err := r.Relation(c.Object)
			if err != nil {
				return err
			}
			t, err := r.RelationType(rel.Type)
			if err != nil {
				return err
			}
			if err := t.Usable(); err != nil {
				return fmt.Errorf("relation %s: %w", rel.ID, err)
			}
		case semantic.KindConcept, semantic.KindRelationType:
			if err := replacedInUse(r, c); err != nil {
				return err
			}
			if c.Kind == semantic.KindRelationType {
				continue
			}
			// What a concept came to say its members take part in is in use.
			var before, after struct{ Relations []string }
			if c.Before != nil {
				if err := json.Unmarshal(c.Before, &before); err != nil {
					return err
				}
			}
			if err := json.Unmarshal(c.After, &after); err != nil {
				return err
			}
			for _, id := range after.Relations {
				if slices.Contains(before.Relations, id) {
					continue
				}
				t, err := r.RelationType(id)
				if err != nil {
					return err
				}
				if err := t.Usable(); err != nil {
					return fmt.Errorf("concept %s: %w", c.Object, err)
				}
			}
		case semantic.KindIndex:
			// What an index came to cover in the request is in use.
			var before, after struct{ Concepts []string }
			if c.Before != nil {
				if err := json.Unmarshal(c.Before, &before); err != nil {
					return err
				}
			}
			if err := json.Unmarshal(c.After, &after); err != nil {
				return err
			}
			for _, id := range after.Concepts {
				if slices.Contains(before.Concepts, id) {
					continue
				}
				concept, err := r.Concept(id)
				if err != nil {
					return err
				}
				if err := concept.Usable(); err != nil {
					return fmt.Errorf("index %s: %w", c.Object, err)
				}
			}
		case semantic.KindRecheck:
			var rc semantic.Recheck
			if err := json.Unmarshal(c.After, &rc); err != nil {
				return err
			}
			if rc.State == semantic.Resolved && rc.Outcome != semantic.Invalid {
				if err := conforms(r, Ref{rc.Kind, rc.Object}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// replacedInUse reports, as an error, whether what a concept or a relation
// type was deprecated for in the change is in use, as the request leaves it.
func replacedInUse(r Reader, c Change) error {
	var before, after struct{ Deprecated *semantic.Deprecation }
	if c.Before != nil {
		if err := json.Unmarshal(c.Before, &before); err != nil {
			return err
		}
	}
	if err := json.Unmarshal(c.After, &after); err != nil {
		return err
	}
	if after.Deprecated == nil || after.Deprecated.ReplacedBy == "" || before.Deprecated != nil {
		return nil
	}
	var err error
	if c.Kind == semantic.KindConcept {
		var by *semantic.Concept
		if by, err = r.Concept(after.Deprecated.ReplacedBy); err == nil {
			err = by.Usable()
		}
	} else {
		var by *semantic.RelationType
		if by, err = r.RelationType(after.Deprecated.ReplacedBy); err == nil {
			err = by.Usable()
		}
	}
	if err != nil {
		return fmt.Errorf("%s %s, replaced: %w", c.Kind, c.Object, err)
	}
	return nil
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
