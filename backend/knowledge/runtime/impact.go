package runtime

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"knowledge/semantic"
)

// What a change affects (#14). Knowledge Runtime finds, deterministically,
// the objects that depend on what changed, directly or through others, with
// the path from the change to each; they are rechecked: waiting for the
// Semantic Agents to verify them again, which Knowledge Runner schedules. Being
// affected does not make an object wrong.

// Affected is an object a change affects: directly, when it depends on what
// changed itself, or through the objects on its path, from what changed to
// it.
type Affected struct {
	Ref
	Direct bool
	Path   []Ref
}

// Impact is what changes of the given objects would affect, as the semantic
// layer is at Version.
type Impact struct {
	Version  Version
	Affected []Affected
}

// Impact returns what a change of the given objects would affect, each once,
// nearest first.
func (rt *Runtime) Impact(ctx context.Context, changed []Ref) (Impact, error) {
	var im Impact
	err := rt.store.View(ctx, func(r Reader) error {
		var err error
		if im.Version, err = r.Version(); err != nil {
			return err
		}
		im.Affected, err = affected(r, changed)
		return err
	})
	return im, err
}

// affected walks from the changed objects to what depends on them, breadth
// first, each object once: a chain going round ends where it began.
func affected(r Reader, changed []Ref) ([]Affected, error) {
	seen := map[Ref]bool{}
	var queue []step
	for _, c := range changed {
		seen[c] = true
		queue = append(queue, step{c, []Ref{c}})
	}
	return walk(r, queue, seen)
}

// step is an object reached, along path.
type step struct {
	ref  Ref
	path []Ref
}

// walk goes on from the objects reached to what depends on them, but for
// those seen and those no longer in effect.
func walk(r Reader, queue []step, seen map[Ref]bool) ([]Affected, error) {
	var all []Affected
	for ; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		next, err := dependents(r, at.ref)
		if err != nil {
			return nil, err
		}
		for _, d := range next {
			if seen[d] {
				continue
			}
			seen[d] = true
			if in, _, err := standing(r, d); err != nil || !in {
				if err != nil {
					return nil, err
				}
				continue
			}
			path := append(append([]Ref(nil), at.path...), d)
			all = append(all, Affected{Ref: d, Direct: len(path) == 2, Path: path})
			queue = append(queue, step{d, path})
		}
	}
	return all, nil
}

// dependents are the objects that depend on an object: what is built on a
// domain, a concept or a relation type, merged nodes included; the evidence
// read from a data source; what evidence, or a link, is linked to; the
// relations and indexes resting on a node, the syntheses drawn from it,
// merged or not, and the node it was merged into; the To of a relation of a
// type that propagates.
func dependents(r Reader, ref Ref) ([]Ref, error) {
	var out []Ref
	switch ref.Kind {
	case semantic.KindDomain, semantic.KindConcept, semantic.KindRelationType:
		built, err := r.Built(ref.Kind, ref.ID)
		if err != nil {
			return nil, err
		}
		// An open item is about what it names, not resting on it; a concept
		// saying a relation type its members take part in, and a concept or
		// a relation type deprecated for one, do not rest on what it means.
		for _, b := range built {
			if b.Kind == semantic.KindUnresolved || (ref.Kind != semantic.KindDomain && (b.Kind == semantic.KindConcept || b.Kind == semantic.KindRelationType)) {
				continue
			}
			out = append(out, b)
		}
	case semantic.KindDataSource:
		read, err := r.EvidenceFrom(ref.ID)
		if err != nil {
			return nil, err
		}
		for _, e := range read {
			out = append(out, Ref{semantic.KindEvidence, e.ID})
		}
	case semantic.KindEvidenceLink:
		l, err := r.EvidenceLink(ref.ID)
		if err != nil {
			return nil, err
		}
		if l.Node != "" {
			out = append(out, Ref{semantic.KindNode, l.Node})
		} else {
			out = append(out, Ref{semantic.KindRelation, l.Relation})
		}
	case semantic.KindEvidence:
		links, err := r.LinksFrom(ref.ID)
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			switch {
			case !l.Live():
			case l.Node != "":
				out = append(out, Ref{semantic.KindNode, l.Node})
			default:
				out = append(out, Ref{semantic.KindRelation, l.Relation})
			}
		}
	case semantic.KindNode:
		refs, err := r.Referrers(semantic.KindNode, ref.ID)
		if err != nil {
			return nil, err
		}
		for _, x := range refs {
			// A link is what the node rests on, not what rests on it; a
			// synthesis merged into another rests on it still, through it.
			if x.Kind == semantic.KindRelation || x.Kind == semantic.KindIndex {
				out = append(out, x)
			}
		}
		drawn, err := r.Syntheses(ref.ID)
		if err != nil {
			return nil, err
		}
		for _, s := range drawn {
			out = append(out, Ref{semantic.KindNode, s})
		}
		n, err := r.Node(ref.ID)
		if err != nil {
			return nil, err
		}
		if n.MergedInto != "" {
			out = append(out, Ref{semantic.KindNode, n.MergedInto})
		}
	case semantic.KindRelation:
		rel, err := r.Relation(ref.ID)
		if err != nil {
			return nil, err
		}
		t, err := r.RelationType(rel.Type)
		if err != nil {
			return nil, err
		}
		if t.Propagates {
			out = append(out, Ref{semantic.KindNode, rel.To})
		}
	}
	return out, nil
}

// updateSource takes in a change of a data source: what is known of the
// source, the evidence the change touches, to be verified again, and the
// objects resting on that evidence, rechecked.
func updateSource(tx Tx, op semantic.UpdateSource, at semantic.Stamp) error {
	// A change named or not is told alike: an update.
	op.Change = cmp.Or(op.Change, semantic.Updated)
	switch op.Change {
	case semantic.Updated, semantic.Gone:
	case semantic.Corrected:
		if len(op.Locations) == 0 || len(op.Fields) > 0 {
			return fmt.Errorf("%w: a correction of a source names its records or places, and only them", semantic.ErrInvalid)
		}
	case semantic.Restructured:
		if len(op.Fields) == 0 || len(op.Locations) > 0 {
			return fmt.Errorf("%w: a restructuring of a source names its fields, and only them", semantic.ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown change of a source %q", semantic.ErrInvalid, op.Change)
	}
	// A change told again, the source not having moved since, is nothing
	// new; told for the first time, it is an impact on all the evidence it
	// touches, whatever the evidence was.
	id := op.Identity()
	d, err := tx.DataSource(op.Source)
	known := err == nil
	switch {
	case known:
		// A source stored before its changes were remembered, which every
		// change leaves one of, was last told of a whole update to what it
		// is: the only change there was.
		if len(d.Changes) == 0 {
			d.Tell(semantic.UpdateSource{Source: d.ID, Version: d.Version, Historical: d.Historical}.Identity(), d.Updated)
		}
		err = d.Update(op.Version, op.Historical, at)
	case IsNotFound(err):
		d, err = semantic.NewDataSource(op.Source, op.Version, op.Historical, at)
	}
	if err != nil {
		return err
	}
	if d.Told(id) {
		return nil
	}
	d.Tell(id, at)
	switch op.Change {
	case semantic.Gone:
		d.Lose(op.Fields, op.Locations, at)
	case semantic.Corrected, semantic.Restructured:
		d.Amend(op.Fields, op.Locations, at)
	}
	if known {
		err = tx.Save(d)
	} else {
		err = tx.Insert(d)
	}
	if err != nil {
		return err
	}
	read, err := tx.EvidenceFrom(op.Source)
	if err != nil {
		return err
	}
	var touched []Ref
	for _, e := range read {
		was := *e
		touches := e.Touched(op.Change, op.Fields, op.Locations)
		if touches {
			// Each change touching it asks for it to be verified again,
			// whatever version it was read from, but for an update back to
			// that version, at which it holds as read unless it is gone or
			// was changed there.
			e.Touch()
			d.Settle(e)
			if op.Change != semantic.Updated || op.Version != e.SourceVersion {
				e.Doubt(op.Version)
			}
			touched = append(touched, Ref{semantic.KindEvidence, e.ID})
		}
		// The version its source is of, and whether the version it was read
		// from can be read, follow every change, touched or not; what was
		// said to be gone stays gone.
		e.Follow(op.Version, op.Historical, d.Gone(e))
		if *e != was {
			if err := tx.Save(e); err != nil {
				return err
			}
		}
	}
	return recheck(tx, touched, sourceCause(op), at)
}

// sourceCause tells, for people, a change of a source: what changed, where,
// the version it is now of, and whether older versions can be read. A change
// is identified by its operation, which this may tell alike for two.
func sourceCause(op semantic.UpdateSource) string {
	cause := fmt.Sprintf("source %s %s", op.Source, op.Change)
	if len(op.Fields) > 0 {
		cause += " fields " + strings.Join(op.Fields, ", ")
	}
	if len(op.Locations) > 0 {
		cause += " at " + strings.Join(op.Locations, ", ")
	}
	cause += " to " + op.Version
	if op.Historical {
		cause += ", older versions readable"
	}
	return cause
}

// RecheckPending rechecks what the evidence, to be verified again, affects:
// for a store whose evidence came to be so before rechecks were kept.
func RecheckPending(tx Tx, evidence []Ref, at semantic.Stamp) error {
	return recheck(tx, evidence, "evidence to be verified again before rechecks were kept", at)
}

// recheck rechecks what the changed objects affect, for cause.
func recheck(tx Tx, changed []Ref, cause string, at semantic.Stamp) error {
	all, err := affected(tx, changed)
	if err != nil {
		return err
	}
	return reopen(tx, all, cause, at)
}

// depend takes in that by comes to depend on the objects on: for each that
// waits to be verified again, as it did before, by and what depends on it are
// rechecked, which the change that affected it could not reach before.
func depend(tx Tx, by Ref, on []Ref, at semantic.Stamp) error {
	var waits []Ref
	for _, o := range on {
		w, err := waiting(tx, o)
		if err != nil {
			return err
		}
		if w {
			waits = append(waits, o)
		}
	}
	for _, o := range waits {
		path := []Ref{o, by}
		rest, err := walk(tx, []step{{by, path}}, map[Ref]bool{o: true, by: true})
		if err != nil {
			return err
		}
		all := append([]Affected{{Ref: by, Direct: true, Path: path}}, rest...)
		cause := fmt.Sprintf("%s %s, waiting to be verified again, now depended on by %s %s", o.Kind, o.ID, by.Kind, by.ID)
		if err := reopen(tx, all, cause, at); err != nil {
			return err
		}
	}
	return nil
}

// unrelated rechecks what an invalidated relation carried a change to: its
// To, and what rests on it, if its type propagates, for the To rested on its
// From through it.
func unrelated(tx Tx, rel *semantic.Relation, at semantic.Stamp) error {
	t, err := tx.RelationType(rel.Type)
	if err != nil || !t.Propagates {
		return err
	}
	from, to := Ref{semantic.KindRelation, rel.ID}, Ref{semantic.KindNode, rel.To}
	rest, err := walk(tx, []step{{to, []Ref{from, to}}}, map[Ref]bool{from: true, to: true})
	if err != nil {
		return err
	}
	all := append([]Affected{{Ref: to, Direct: true, Path: []Ref{from, to}}}, rest...)
	return reopen(tx, all, fmt.Sprintf("relation %s invalidated, which node %s rested on", rel.ID, rel.To), at)
}

// retire retires the recheck of an object no longer verified itself, if it
// has one.
func retire(tx Tx, ref Ref, at semantic.Stamp) error {
	r, err := tx.Recheck(semantic.RecheckID(ref.Kind, ref.ID))
	switch {
	case IsNotFound(err):
		return nil
	case err != nil:
		return err
	case r.State != semantic.Open:
		return nil
	}
	r.Retire(at)
	return tx.Save(r)
}

// unmerge takes a node back out of the node it was merged into, under the
// domain and the concept it was in, which must be in effect still: the node
// and what rests on it, and the node it was merged into, which lost what the
// node brought it, and what rests on that, are rechecked.
func unmerge(tx Tx, op semantic.UnmergeNode, at semantic.Stamp) error {
	n, err := tx.Node(op.Node)
	if err != nil {
		return err
	}
	in, err := inEffect(tx, Ref{semantic.KindDomain, n.Domain})
	if err != nil {
		return err
	}
	if !in {
		return fmt.Errorf("%w: node %s cannot be taken back into domain %s, which is no longer in effect", semantic.ErrState, n.ID, n.Domain)
	}
	if n.Concept != "" {
		// Taken back under it, it is classified under it again.
		c, err := tx.Concept(n.Concept)
		if err != nil {
			return err
		}
		if err := c.Usable(); err != nil {
			return fmt.Errorf("node %s cannot be taken back under concept %s: %w", n.ID, n.Concept, err)
		}
	}
	canonical := n.MergedInto
	if err := n.Unmerge(at); err != nil {
		return err
	}
	if err := tx.Save(n); err != nil {
		return err
	}
	from, to := Ref{semantic.KindNode, n.ID}, Ref{semantic.KindNode, canonical}
	queue := []step{{from, []Ref{to, from}}, {to, []Ref{from, to}}}
	rest, err := walk(tx, queue, map[Ref]bool{from: true, to: true})
	if err != nil {
		return err
	}
	all := append([]Affected{{Ref: to, Direct: true, Path: []Ref{from, to}}, {Ref: from, Direct: true, Path: []Ref{to, from}}}, rest...)
	return reopen(tx, all, fmt.Sprintf("node %s taken back out of node %s", n.ID, canonical), at)
}

// standing reports whether an object is in effect, and whether it is so
// itself: a node merged into another is in effect through that one only. What
// rests on a merged node rests on it still, whatever became of that one, so
// a change goes through it.
func standing(r Reader, ref Ref) (in, itself bool, err error) {
	o, err := load(r, ref)
	if err != nil {
		return false, false, err
	}
	if n, ok := o.(*semantic.Node); ok && n.State == semantic.Merged {
		return true, false, nil
	}
	if l, ok := o.(interface{ Live() bool }); ok && !l.Live() {
		return false, false, nil
	}
	return true, true, nil
}

// fallen reports whether an object no longer holds: invalidated, or a node
// refuted. A node merged into another holds or not as that one.
func fallen(r Reader, ref Ref) (bool, error) {
	in, itself, err := standing(r, ref)
	if err != nil || !in {
		return !in, err
	}
	if ref.Kind != semantic.KindNode || !itself {
		return false, nil
	}
	n, err := r.Node(ref.ID)
	return err == nil && n.Verification == semantic.Refuted, err
}

// waiting reports whether an object waits to be verified again: evidence to
// be verified again, or an object rechecked and not yet resolved.
func waiting(r Reader, ref Ref) (bool, error) {
	if ref.Kind == semantic.KindEvidence {
		e, err := r.Evidence(ref.ID)
		return err == nil && e.Validity == semantic.Pending, err
	}
	switch rc, err := r.Recheck(semantic.RecheckID(ref.Kind, ref.ID)); {
	case IsNotFound(err):
		return false, nil
	case err != nil:
		return false, err
	default:
		return rc.State == semantic.Open, nil
	}
}

// reopen rechecks the objects affected, for cause.
func reopen(tx Tx, all []Affected, cause string, at semantic.Stamp) error {
	for _, a := range all {
		// A node merged into another is verified as that one.
		if _, itself, err := standing(tx, a.Ref); err != nil || !itself {
			if err != nil {
				return err
			}
			continue
		}
		path := make([]string, len(a.Path))
		for i, p := range a.Path {
			path[i] = string(p.Kind) + " " + p.ID
		}
		switch r, err := tx.Recheck(semantic.RecheckID(a.Kind, a.ID)); {
		case err == nil:
			r.Affect(cause, path, at)
			if err := tx.Save(r); err != nil {
				return err
			}
		case IsNotFound(err):
			r, err := semantic.NewRecheck(a.Kind, a.ID, cause, path, at)
			if err != nil {
				return err
			}
			if err := tx.Insert(r); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return nil
}
