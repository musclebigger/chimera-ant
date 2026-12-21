package runtime

import (
	"context"
	"fmt"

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

// dependents are the live objects that depend on an object: what evidence is
// linked to; the relations, indexes and syntheses resting on a node, and the
// node it was merged into; the To of a relation of a type that propagates.
func dependents(r Reader, ref Ref) ([]Ref, error) {
	var out []Ref
	switch ref.Kind {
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
	case "", semantic.Updated, semantic.Corrected, semantic.Restructured, semantic.Gone:
	default:
		return fmt.Errorf("%w: unknown change of a source %q", semantic.ErrInvalid, op.Change)
	}
	switch d, err := tx.DataSource(op.Source); {
	case err == nil:
		if err := d.Update(op.Version, op.Historical, at); err != nil {
			return err
		}
		if err := tx.Save(d); err != nil {
			return err
		}
	case IsNotFound(err):
		d, err := semantic.NewDataSource(op.Source, op.Version, op.Historical, at)
		if err != nil {
			return err
		}
		if err := tx.Insert(d); err != nil {
			return err
		}
	default:
		return err
	}
	read, err := tx.EvidenceFrom(op.Source)
	if err != nil {
		return err
	}
	var touched []Ref
	for _, e := range read {
		if !e.Touched(op.Change, op.Fields, op.Locations) {
			continue
		}
		changed := false
		if op.Change == semantic.Gone {
			changed = e.Lost(op.Version)
		} else {
			changed = e.SourceChanged(op.Version, op.Historical)
		}
		if !changed {
			continue
		}
		if err := tx.Save(e); err != nil {
			return err
		}
		touched = append(touched, Ref{semantic.KindEvidence, e.ID})
	}
	cause := fmt.Sprintf("source %s %s to %s", op.Source, sourceChange(op.Change), op.Version)
	return recheck(tx, touched, cause, at)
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
