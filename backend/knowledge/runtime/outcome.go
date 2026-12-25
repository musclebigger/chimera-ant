package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"knowledge/production"
	"knowledge/runner"
	"knowledge/semantic"
)

// What a Semantic Run's layer made take effect, and what that calls for, as
// Knowledge Runner reads it after each layer: Version and Outcome are those
// of runner.Knowledge. Everything is told from the changes of the layer and
// the semantic layer at one version; nothing else is kept.

var _ runner.Knowledge = (*Runtime)(nil)

// Version returns the current semantic version, in decimal, as the first
// build and the backlog give versions.
func (rt *Runtime) Version(ctx context.Context) (string, error) {
	var v Version
	err := rt.store.View(ctx, func(r Reader) (err error) {
		v, err = r.Version()
		return err
	})
	return formatVersion(v), err
}

func formatVersion(v Version) string { return strconv.FormatInt(int64(v), 10) }

// Outcome returns what took effect after the semantic version since, by the
// change requests of the run and by people's corrections, which reach the
// run whatever it is, and what that calls for, as the layer is at the
// version Outcome gives. A run that changed nothing is given nothing more to
// do, whatever the rest of the layer leaves open, but what it was given and
// left.
//
// The changes are each named change:<its ID>, of kind <object kind>.<change
// type>, or corrected:<object kind>.<change type> for a person's.
//
// Their impacts are what they call for, each caused by its change and still
// to do at the version:
//
//   - a recheck the last change to it left open (#14), open still, as
//     another run may have resolved it: its object, to verify;
//   - a concept that took effect and can still be used: the nodes of its
//     domain left unclassified, to classify;
//   - a node the last change to it merged: the node it is merged into,
//     followed to the node in effect, to relate.
//
// The signals are what the state of what the changes touched raises
// (blueprint relation 70), each named by the object and the state, so that
// the same state does not raise it again:
//
//   - a node left unclassified where its domain has a concept: to classify;
//   - nodes no index organizes, a node taken out of an index included: their
//     domain, to abstract;
//   - relations between nodes of two concepts: the index organizing the node
//     they come from, to abstract;
//   - an open item about what was touched: its objects, a merged node
//     followed to the node in effect, to the task its kind calls for; a rule
//     is people's to judge.
//
// A candidate a layer of the run so far was given that is made no node
// standing yet is given again, its task left to the space, so that what the
// run was to organize is not dropped for the space having left it.
//
// The items left open are those of what the run's own requests touched since
// its first layer began, as its record says: raised or changed by them, or
// about an object they touched. One people's corrections touched is not the
// run's, though what they call for is given to it.
//
// The proposals are what the run's own requests committed after since
// proposed to organize next, each caused by its request, named
// proposal:<its ID>; a request that changed nothing proposes nothing, as it
// is of no layer.
//
// Nothing in the layer calls for a check of all of it: Widen is never set.
func (rt *Runtime) Outcome(ctx context.Context, run, since string) (runner.Outcome, error) {
	if run == "" {
		return runner.Outcome{}, fmt.Errorf("%w: an outcome is of a run, named", semantic.ErrInvalid)
	}
	from, err := ParseVersion(since)
	if err != nil {
		return runner.Outcome{}, err
	}
	var at Version
	var changes []runChange // since the layer began
	var own []Change        // of the run's own requests, since it began
	var given []semantic.Source
	var proposals []runner.Item
	err = rt.store.View(ctx, func(r Reader) error {
		if at, err = r.Version(); err != nil {
			return err
		}
		if from > at {
			return fmt.Errorf("%w: semantic version %d is not committed yet; the latest is %d", ErrNoVersion, from, at)
		}
		rec, err := r.Run(run)
		if err != nil && !IsNotFound(err) {
			return err
		}
		began := from
		if rec != nil && len(rec.Layers) > 0 {
			if began, err = ParseVersion(rec.Layers[0].Since); err != nil {
				return fmt.Errorf("runtime: run %s began at %w", run, err)
			}
			if given, err = candidatesGiven(r, rec); err != nil {
				return err
			}
		}
		q := &requests{r: r, read: map[string]*Request{}}
		if own, err = ownChanges(r, q, run, min(began, from)); err != nil {
			return err
		}
		if changes, err = runChanges(r, q, run, from); err != nil {
			return err
		}
		proposals, err = proposed(r, run, from)
		return err
	})
	if err != nil {
		return runner.Outcome{}, err
	}
	out := runner.Outcome{Version: formatVersion(at), Proposals: proposals}
	err = rt.store.Snapshot(ctx, at, func(s Snapshot) error {
		w := &window{s: s, touched: map[semantic.ObjectKind]map[string]bool{}, ranOver: map[semantic.ObjectKind]map[string]bool{}, unseated: map[string]bool{}, last: map[string]int64{}}
		for _, c := range own {
			if err := markTouched(w.ranOver, c); err != nil {
				return err
			}
		}
		for _, c := range changes {
			kind := string(c.Kind) + "." + string(c.Type)
			if c.corrected {
				kind = "corrected:" + kind
			}
			out.Changes = append(out.Changes, runner.Change{ID: changeID(c.Change), Object: runner.ObjectID(c.Object), Kind: kind, Digest: c.Digest()})
			if err := markTouched(w.touched, c.Change); err != nil {
				return err
			}
			if err := w.unseat(c.Change); err != nil {
				return err
			}
			w.last[string(c.Kind)+":"+c.Object] = c.ID
		}
		for _, c := range changes {
			impacts, err := w.impacts(c.Change)
			if err != nil {
				return err
			}
			out.Impacts = append(out.Impacts, impacts...)
		}
		var err error
		if out.Signals, out.Unresolved, err = w.signals(); err != nil {
			return err
		}
		left, err := w.unmade(given)
		if err != nil {
			return err
		}
		for _, c := range left {
			out.Signals = append(out.Signals, runner.Item{Object: CandidateObject(c), Causes: []string{"signal:unorganized:" + string(CandidateObject(c))}})
		}
		return nil
	})
	if err != nil {
		return runner.Outcome{}, err
	}
	return out, nil
}

// ParseVersion reads a version as Version writes it: in decimal.
func ParseVersion(s string) (Version, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < int64(InitialVersion) || strconv.FormatInt(n, 10) != s {
		return 0, fmt.Errorf("%w: %q is not a semantic version", semantic.ErrInvalid, s)
	}
	return Version(n), nil
}

// runChange is a change of the layer, and whether a person's correction
// made it.
type runChange struct {
	Change
	corrected bool
}

// runChanges returns the changes after version from that the change
// requests of run, which is named, or people's corrections made: a
// baseline, of no run, is neither.
func runChanges(r Reader, q *requests, run string, from Version) ([]runChange, error) {
	all, err := r.Changes(ChangeFilter{Since: from})
	if err != nil {
		return nil, err
	}
	var out []runChange
	for _, c := range all {
		req, err := q.of(c)
		if err != nil {
			return nil, err
		}
		if req.Kind == Correction || req.Run == run {
			out = append(out, runChange{c, req.Kind == Correction})
		}
	}
	return out, nil
}

// proposed returns what the run's requests committed after version from
// proposed to organize next.
func proposed(r Reader, run string, from Version) ([]runner.Item, error) {
	reqs, err := r.Requests(RequestFilter{Run: run, Status: Committed})
	if err != nil {
		return nil, err
	}
	var out []runner.Item
	for _, req := range reqs {
		if req.Version <= from || req.Kind == Correction {
			continue
		}
		for _, p := range req.Proposals {
			out = append(out, runner.Item{Object: runner.ObjectID(p.Object), Task: p.Task, Causes: []string{"proposal:" + req.ID}})
		}
	}
	return out, nil
}

// requests reads the change request each change was made by, once.
type requests struct {
	r    Reader
	read map[string]*Request
}

func (q *requests) of(c Change) (*Request, error) {
	if req, ok := q.read[c.Request]; ok {
		return req, nil
	}
	reqs, err := q.r.Requests(RequestFilter{ID: c.Request})
	if err != nil {
		return nil, err
	}
	if len(reqs) != 1 {
		return nil, fmt.Errorf("runtime: change %d names request %s, which is not on record", c.ID, c.Request)
	}
	q.read[c.Request] = reqs[0]
	return reqs[0], nil
}

// candidatesGiven returns the candidates the layers of the run its record is
// of were given so far, each once, in order.
func candidatesGiven(r Reader, rec *runner.RunRecord) ([]semantic.Source, error) {
	seen := map[semantic.Source]bool{}
	works := map[string]*production.Work{} // read once each; nil for none kept
	var out []semantic.Source
	for _, l := range rec.Layers {
		for _, it := range l.Scope.Items {
			c, ok, err := candidateNamed(r, works, it.Object)
			if err != nil {
				return nil, err
			}
			if ok && !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out, nil
}

// candidateNamed returns the candidate of the work kept the object names, as
// CandidateObject names it, and whether it names one, keeping in works each
// work it reads.
func candidateNamed(r Reader, works map[string]*production.Work, object runner.ObjectID) (semantic.Source, bool, error) {
	src, ok := CandidateSource(object)
	if !ok {
		return semantic.Source{}, false, nil
	}
	w, read := works[src.Work]
	if !read {
		var err error
		if w, err = r.Work(src.Work); err != nil && !IsNotFound(err) {
			return semantic.Source{}, false, err
		}
		works[src.Work] = w // nil for none kept
	}
	if w == nil || !slices.ContainsFunc(w.Candidates, func(c production.Candidate) bool { return c.ID == src.Candidate }) {
		return semantic.Source{}, false, nil
	}
	return src, true, nil
}

// unmade returns those of the candidates no node that stands at the
// version was made of.
func (w *window) unmade(candidates []semantic.Source) ([]semantic.Source, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	nodes, err := w.allNodes()
	if err != nil {
		return nil, err
	}
	made := map[semantic.Source]bool{}
	for _, n := range nodes {
		ok, err := stands(w.s, n)
		if err != nil {
			return nil, err
		}
		if ok {
			for _, src := range n.Sources {
				made[src] = true
			}
		}
	}
	var out []semantic.Source
	for _, c := range candidates {
		if !made[c] {
			out = append(out, c)
		}
	}
	return out, nil
}

// ownChanges returns the changes after version from that the run's own
// requests made: not people's corrections, even those filed under the run.
func ownChanges(r Reader, q *requests, run string, from Version) ([]Change, error) {
	all, err := r.Changes(ChangeFilter{Since: from, Run: run})
	if err != nil {
		return nil, err
	}
	var out []Change
	for _, c := range all {
		req, err := q.of(c)
		if err != nil {
			return nil, err
		}
		if req.Kind != Correction {
			out = append(out, c)
		}
	}
	return out, nil
}

func changeID(c Change) string { return "change:" + strconv.FormatInt(c.ID, 10) }

// unresolvedTasks are the tasks the kinds of items an index leaves open call
// for.
var unresolvedTasks = map[semantic.UnresolvedKind]string{
	semantic.UnclassifiedNodes:   "classify",
	semantic.DuplicateCandidates: "consolidate",
	semantic.SemanticConflict:    "relate",
	semantic.WeakEvidence:        "verify",
	semantic.OtherUnresolved:     "abstract",
}

// window is what the changes of a layer touched, and of the run so far, and
// the semantic layer at the version they reach, which what they call for is
// told from.
type window struct {
	s       Snapshot
	touched map[semantic.ObjectKind]map[string]bool // by the layer
	ranOver map[semantic.ObjectKind]map[string]bool // by the run so far
	// unseated are the nodes the layer took out of an index, or whose index
	// it made fall: they may be in none now.
	unseated map[string]bool
	last     map[string]int64 // the ID of the last change to each object, by <kind>:<ID>
	// Read once asked for: every node, the domains with a concept in use,
	// and the live indexes organizing each node, in order.
	nodes    []*semantic.Node
	concepts map[string]bool
	indexes  map[string][]string
}

// allNodes returns every node at the version, in order.
func (w *window) allNodes() ([]*semantic.Node, error) {
	if w.nodes == nil {
		ids, err := w.s.IDs(semantic.KindNode)
		if err != nil {
			return nil, err
		}
		w.nodes = make([]*semantic.Node, 0, len(ids))
		for _, id := range ids {
			n, err := w.s.Node(id)
			if err != nil {
				return nil, err
			}
			w.nodes = append(w.nodes, n)
		}
	}
	return w.nodes, nil
}

// markTouched notes in set the object change c touched; not an index whose
// nodes alone it changed: a node put in an index is no word on the index
// itself, or on what was left open about it.
func markTouched(set map[semantic.ObjectKind]map[string]bool, c Change) error {
	if c.Kind == semantic.KindIndex && c.Before != nil {
		same, err := sameBut(c.Before, c.After, "Nodes", "Updated")
		if err != nil {
			return fmt.Errorf("runtime: change %d: %w", c.ID, err)
		}
		if same {
			return nil
		}
	}
	if set[c.Kind] == nil {
		set[c.Kind] = map[string]bool{}
	}
	set[c.Kind][c.Object] = true
	return nil
}

// unseat notes the nodes the index change c took out of its index: all it
// organized, if c made it fall.
func (w *window) unseat(c Change) error {
	if c.Kind != semantic.KindIndex || c.Before == nil {
		return nil
	}
	var before, after semantic.Index
	if err := errors.Join(json.Unmarshal(c.Before, &before), json.Unmarshal(c.After, &after)); err != nil {
		return fmt.Errorf("runtime: change %d: %w", c.ID, err)
	}
	for _, id := range before.Nodes {
		if !after.Live() || !slices.Contains(after.Nodes, id) {
			w.unseated[id] = true
		}
	}
	return nil
}

// sameBut reports whether the objects logged as a and b are the same but for
// the fields named.
func sameBut(a, b json.RawMessage, fields ...string) (bool, error) {
	var x, y map[string]json.RawMessage
	if err := json.Unmarshal(a, &x); err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, &y); err != nil {
		return false, err
	}
	for _, f := range fields {
		delete(x, f)
		delete(y, f)
	}
	return maps.EqualFunc(x, y, func(p, q json.RawMessage) bool { return string(p) == string(q) }), nil
}

// current returns the node in effect the node with id stands as: itself, or
// the node it was merged into, followed, as stands follows it; "" if that is
// invalidated.
func (w *window) current(id string) (string, error) {
	n, err := w.s.Node(id)
	for seen := map[string]bool{}; err == nil && n.State == semantic.Merged && !seen[n.ID]; {
		seen[n.ID] = true
		n, err = w.s.Node(n.MergedInto)
	}
	if err != nil || !n.Live() {
		return "", err
	}
	return n.ID, nil
}

// classifiable reports whether the domain has a concept in use to classify
// its nodes into.
func (w *window) classifiable(domain string) (bool, error) {
	if w.concepts == nil {
		w.concepts = map[string]bool{}
		ids, err := w.s.IDs(semantic.KindConcept)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			c, err := w.s.Concept(id)
			if err != nil {
				return false, err
			}
			if c.Usable() == nil {
				w.concepts[c.Domain] = true
			}
		}
	}
	return w.concepts[domain], nil
}

// organizing returns the live indexes organizing the node, in order.
func (w *window) organizing(node string) ([]string, error) {
	if w.indexes == nil {
		w.indexes = map[string][]string{}
		ids, err := w.s.IDs(semantic.KindIndex)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			x, err := w.s.Index(id)
			if err != nil {
				return nil, err
			}
			if x.Live() {
				for _, n := range x.Nodes {
					w.indexes[n] = append(w.indexes[n], x.ID)
				}
			}
		}
	}
	return w.indexes[node], nil
}

// impacts returns what change c calls for that is still to do, each caused
// by it.
func (w *window) impacts(c Change) ([]runner.Item, error) {
	cause := []string{changeID(c)}
	switch {
	case c.Kind == semantic.KindRecheck:
		// Only the last change to a recheck in the layer stands for it: one
		// resolved, then opened again, is open for what opened it again.
		if w.last[string(c.Kind)+":"+c.Object] != c.ID {
			return nil, nil
		}
		var r semantic.Recheck
		if err := json.Unmarshal(c.After, &r); err != nil {
			return nil, fmt.Errorf("runtime: change %d: %w", c.ID, err)
		}
		if r.State != semantic.Open {
			return nil, nil // resolved, or retired: its object fell, merged or invalidated
		}
		if now, err := w.s.Recheck(c.Object); err != nil || now.State != semantic.Open {
			return nil, err // resolved since, as by another run
		}
		return []runner.Item{{Object: runner.ObjectID(r.Object), Task: "verify", Causes: cause}}, nil
	case c.Kind == semantic.KindConcept && c.Type == Created:
		concept, err := w.s.Concept(c.Object)
		if err != nil || concept.Usable() != nil {
			return nil, err
		}
		nodes, err := w.allNodes()
		if err != nil {
			return nil, err
		}
		var out []runner.Item
		for _, n := range nodes {
			if n.State == semantic.Unclassified && n.Domain == concept.Domain {
				out = append(out, runner.Item{Object: runner.ObjectID(n.ID), Task: "classify", Causes: cause})
			}
		}
		return out, nil
	case c.Kind == semantic.KindNode:
		// Only the last change to the node in the layer stands for it, as it
		// is at the version: a merge undone is no merge. Merged by that
		// change, whatever its type: a node made and merged by one request
		// is logged as made, merged already.
		if w.last[string(c.Kind)+":"+c.Object] != c.ID {
			return nil, nil
		}
		into, err := mergedInto(c.After)
		if err != nil {
			return nil, fmt.Errorf("runtime: change %d: %w", c.ID, err)
		}
		was, err := mergedInto(c.Before)
		if err != nil {
			return nil, fmt.Errorf("runtime: change %d: %w", c.ID, err)
		}
		if into == "" || into == was {
			return nil, nil
		}
		if into, err = w.current(into); err != nil || into == "" {
			return nil, err
		}
		return []runner.Item{{Object: runner.ObjectID(into), Task: "relate", Causes: cause}}, nil
	}
	return nil, nil
}

// mergedInto returns the node the node logged as raw is merged into; "" for
// none, or for no node, as before a change that made it.
func mergedInto(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", nil
	}
	var n semantic.Node
	if err := json.Unmarshal(raw, &n); err != nil {
		return "", err
	}
	return n.MergedInto, nil
}

// about reports whether the open item is about what set holds: the item
// itself, or an object it is about. Its index is not enough: a node put in
// an index is no word on what was left open there before.
func about(set map[semantic.ObjectKind]map[string]bool, u *semantic.Unresolved) bool {
	if set[semantic.KindUnresolved][u.ID] {
		return true
	}
	return slices.ContainsFunc(u.Subjects, func(sub semantic.Subject) bool { return set[sub.Kind][sub.ID] })
}

// signals returns what the state of what the layer's changes touched raises,
// and the items left open of what the run touched so far. The nodes the
// layer took out of an index count as touched for being in none, and only
// for that.
func (w *window) signals() ([]runner.Item, []runner.Unresolved, error) {
	var out []runner.Item
	unindexed := map[string]*runner.Item{} // by domain
	var domains []string
	nodes := maps.Clone(w.unseated)
	maps.Copy(nodes, w.touched[semantic.KindNode])
	for _, id := range slices.Sorted(maps.Keys(nodes)) {
		n, err := w.s.Node(id)
		if err != nil {
			return nil, nil, err
		}
		if !n.Live() {
			continue
		}
		if w.touched[semantic.KindNode][id] && n.State == semantic.Unclassified {
			ok, err := w.classifiable(n.Domain)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				out = append(out, runner.Item{Object: runner.ObjectID(id), Task: "classify", Causes: []string{"signal:unclassified:" + id}})
			}
		}
		in, err := w.organizing(id)
		if err != nil {
			return nil, nil, err
		}
		if len(in) == 0 {
			if unindexed[n.Domain] == nil {
				unindexed[n.Domain] = &runner.Item{Object: runner.ObjectID(n.Domain), Task: "abstract"}
				domains = append(domains, n.Domain)
			}
			unindexed[n.Domain].Causes = append(unindexed[n.Domain].Causes, "signal:unindexed:"+id)
		}
	}
	for _, d := range domains {
		out = append(out, *unindexed[d])
	}
	across := map[string]*runner.Item{} // by index
	var indexes []string
	for _, id := range slices.Sorted(maps.Keys(w.touched[semantic.KindRelation])) {
		r, err := w.s.Relation(id)
		if err != nil {
			return nil, nil, err
		}
		if !r.Live() {
			continue
		}
		from, err := w.s.Node(r.From)
		if err != nil {
			return nil, nil, err
		}
		to, err := w.s.Node(r.To)
		if err != nil {
			return nil, nil, err
		}
		if from.Concept == "" || to.Concept == "" || from.Concept == to.Concept {
			continue
		}
		in, err := w.organizing(r.From)
		if err != nil {
			return nil, nil, err
		}
		if len(in) == 0 {
			continue // its node is organized by no index yet, which is signalled
		}
		if across[in[0]] == nil {
			across[in[0]] = &runner.Item{Object: runner.ObjectID(in[0]), Task: "abstract"}
			indexes = append(indexes, in[0])
		}
		across[in[0]].Causes = append(across[in[0]].Causes, "signal:cross-concept:"+id)
	}
	for _, x := range indexes {
		out = append(out, *across[x])
	}
	open, err := w.s.OpenUnresolved()
	if err != nil {
		return nil, nil, err
	}
	var left []runner.Unresolved
	for _, u := range open {
		if about(w.ranOver, u) {
			left = append(left, runner.Unresolved{ID: u.ID, Note: u.Note})
		}
		if !about(w.touched, u) {
			continue
		}
		for _, sub := range u.Subjects {
			object := sub.ID
			switch sub.Kind {
			case semantic.KindRule:
				continue // people's to judge, not the agents' to organize
			case semantic.KindNode:
				if object, err = w.current(sub.ID); err != nil {
					return nil, nil, err
				}
				if object == "" {
					continue
				}
			}
			out = append(out, runner.Item{Object: runner.ObjectID(object), Task: unresolvedTasks[u.Kind], Causes: []string{"unresolved:" + u.ID}})
		}
	}
	return out, left, nil
}
