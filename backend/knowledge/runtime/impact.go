package runtime

import (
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
	type step struct {
		ref  Ref
		path []Ref
	}
	var queue []step
	for _, c := range changed {
		seen[c] = true
		queue = append(queue, step{c, []Ref{c}})
	}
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
			path := append(append([]Ref(nil), at.path...), d)
			all = append(all, Affected{Ref: d, Direct: len(path) == 2, Path: path})
			queue = append(queue, step{d, path})
		}
	}
	return all, nil
}

// dependents are the live objects that depend on an object: the evidence read
// from a data source; what evidence, or a link, is linked to; the relations, indexes and syntheses resting on a node, and the
// node it was merged into; the To of a relation of a type that propagates.
func dependents(r Reader, ref Ref) ([]Ref, error) {
	var out []Ref
	switch ref.Kind {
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
			// A link is what the node rests on, not what rests on it.
			if x.Kind != semantic.KindEvidenceLink {
				out = append(out, x)
			}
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
		if t.Propagates && rel.Live() {
			out = append(out, Ref{semantic.KindNode, rel.To})
		}
	}
	return out, nil
}

// updateSource takes in a change of a data source: what is known of the
// source, the evidence the change touches, to be verified again, and the
// objects resting on that evidence, rechecked.
func updateSource(tx Tx, op semantic.UpdateSource, at semantic.Stamp) error {
	switch op.Change {
	case "", semantic.Updated, semantic.Gone:
	case semantic.Corrected:
		if len(op.Locations) == 0 {
			return fmt.Errorf("%w: a correction of a source names its records or places", semantic.ErrInvalid)
		}
	case semantic.Restructured:
		if len(op.Fields) == 0 {
			return fmt.Errorf("%w: a restructuring of a source names its fields", semantic.ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown change of a source %q", semantic.ErrInvalid, op.Change)
	}
	d, err := tx.DataSource(op.Source)
	known := err == nil
	switch {
	case known:
		err = d.Update(op.Version, op.Historical, at)
	case IsNotFound(err):
		d, err = semantic.NewDataSource(op.Source, op.Version, op.Historical, at)
	}
	if err != nil {
		return err
	}
	before := *d // what was gone before
	if op.Change == semantic.Gone {
		d.Lose(op.Fields, op.Locations, at)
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
		// A loss newly told is an impact, even of evidence already
		// unreadable; told again, it is none.
		lost := d.Gone(e) && !(known && before.Gone(e))
		if !lost && (op.Change == semantic.Gone || !e.Touched(op.Change, op.Fields, op.Locations)) {
			continue
		}
		was := *e
		if op.Change != semantic.Gone {
			e.SourceChanged(op.Version, op.Historical)
		}
		// What was said to be gone stays gone, whatever is said since.
		if d.Gone(e) {
			e.Lost(op.Version)
		}
		changed := e.Validity != was.Validity || e.SourceNow != was.SourceNow || e.Access != was.Access
		if changed {
			if err := tx.Save(e); err != nil {
				return err
			}
		}
		if changed || lost {
			touched = append(touched, Ref{semantic.KindEvidence, e.ID})
		}
	}
	return recheck(tx, touched, sourceCause(op), at)
}

// sourceCause names a change of a source: what changed, where, and the
// version it is now of. Two changes of different places are two causes.
func sourceCause(op semantic.UpdateSource) string {
	cause := fmt.Sprintf("source %s %s", op.Source, sourceChange(op.Change))
	if len(op.Fields) > 0 {
		cause += " fields " + strings.Join(op.Fields, ", ")
	}
	if len(op.Locations) > 0 {
		cause += " at " + strings.Join(op.Locations, ", ")
	}
	return cause + " to " + op.Version
}

func sourceChange(c semantic.SourceChange) semantic.SourceChange {
	if c == "" {
		return semantic.Updated
	}
	return c
}

// recheck rechecks what the changed objects affect, for cause.
func recheck(tx Tx, changed []Ref, cause string, at semantic.Stamp) error {
	all, err := affected(tx, changed)
	if err != nil {
		return err
	}
	for _, a := range all {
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
