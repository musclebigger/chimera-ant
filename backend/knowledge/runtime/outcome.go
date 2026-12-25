package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"knowledge/runner"
	"knowledge/semantic"
)

// What a Semantic Run's layer made take effect, and what that calls for, as
// Knowledge Runner reads it after each layer: Version and Outcome are those
// of runner.Knowledge. Everything is told from the Semantic Change Log and the
// semantic layer at one version.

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
// run whatever it is, and what that and the state of the layer call for, all
// as the layer is at the version Outcome gives:
//
//   - the changes, each named change:<its ID>, of kind <object kind>.<change
//     type>, with its digest;
//   - their impacts: an object a change opened a recheck of (#14) is to be
//     verified again; the nodes left unclassified are to be classified once
//     a concept took effect; the relations of the node a node was merged
//     into are to be looked at again. Each is caused by the change it comes from;
//   - the signals of the state of the layer (blueprint relation 70): nodes
//     left unclassified while concepts exist, to classify; nodes no index
//     organizes, and relations between nodes of two concepts, to abstract;
//     the objects an open item is about, to the task its kind calls for,
//     but a rule, which is people's to judge. Each is named by the state
//     raising it, so that the same state does not raise it again;
//   - the items left open.
//
// What the Semantic Agents propose to organize next comes with their change
// requests, which have no way in yet: there are no proposals. Nothing in the
// layer calls for a check of all of it: Widen is never set.
func (rt *Runtime) Outcome(ctx context.Context, run, since string) (runner.Outcome, error) {
	if run == "" {
		return runner.Outcome{}, fmt.Errorf("%w: an outcome is of a run, named", semantic.ErrInvalid)
	}
	from, err := parseVersion(since)
	if err != nil {
		return runner.Outcome{}, err
	}
	var at Version
	var changes []Change
	err = rt.store.View(ctx, func(r Reader) error {
		if at, err = r.Version(); err != nil {
			return err
		}
		if from > at {
			return fmt.Errorf("%w: semantic version %d is not committed yet; the latest is %d", ErrNoVersion, from, at)
		}
		changes, err = runChanges(r, run, from, at)
		return err
	})
	if err != nil {
		return runner.Outcome{}, err
	}
	out := runner.Outcome{Version: formatVersion(at)}
	err = rt.store.Snapshot(ctx, at, func(s Snapshot) error {
		l, err := readLayer(s)
		if err != nil {
			return err
		}
		for _, c := range changes {
			out.Changes = append(out.Changes, runner.Change{ID: changeID(c), Object: runner.ObjectID(c.Object),
				Kind: string(c.Kind) + "." + string(c.Type), Digest: c.Digest()})
			impacts, err := l.impacts(c)
			if err != nil {
				return err
			}
			out.Impacts = append(out.Impacts, impacts...)
		}
		out.Signals = l.signals()
		open, err := s.OpenUnresolved()
		if err != nil {
			return err
		}
		for _, u := range open {
			out.Unresolved = append(out.Unresolved, runner.Unresolved{ID: u.ID, Note: u.Note})
			for _, sub := range u.Subjects {
				if sub.Kind == semantic.KindRule {
					continue // a rule is people's to judge, not the agents' to organize
				}
				out.Signals = append(out.Signals, runner.Item{Object: runner.ObjectID(sub.ID), Task: unresolvedTasks[u.Kind], Causes: []string{"unresolved:" + u.ID}})
			}
		}
		return nil
	})
	if err != nil {
		return runner.Outcome{}, err
	}
	return out, nil
}

// parseVersion reads a version as formatVersion writes it.
func parseVersion(s string) (Version, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < int64(InitialVersion) || strconv.FormatInt(n, 10) != s {
		return 0, fmt.Errorf("%w: %q is not a semantic version", semantic.ErrInvalid, s)
	}
	return Version(n), nil
}

// runChanges returns the changes after version from, up to at, that the
// change requests of run, which is named, or people's corrections made: a
// baseline, of no run, is neither.
func runChanges(r Reader, run string, from, at Version) ([]Change, error) {
	all, err := r.Changes(ChangeFilter{Since: from})
	if err != nil {
		return nil, err
	}
	kept := map[string]bool{}
	var out []Change
	for _, c := range all {
		if c.Version > at {
			break
		}
		keep, seen := kept[c.Request]
		if !seen {
			reqs, err := r.Requests(RequestFilter{ID: c.Request})
			if err != nil {
				return nil, err
			}
			if len(reqs) != 1 {
				return nil, fmt.Errorf("runtime: change %d names request %s, which is not on record", c.ID, c.Request)
			}
			req := reqs[0]
			keep = req.Kind == Correction || req.Run == run
			kept[c.Request] = keep
		}
		if keep {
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

// layer is what of the semantic layer at a version its impacts and signals
// are told from: the nodes and relations in effect, the concepts, and the
// nodes the live indexes organize.
type layer struct {
	nodes     []*semantic.Node // in effect: unclassified or classified
	relations []*semantic.Relation
	concepts  int // in effect
	indexed   map[string]bool
	conceptOf map[string]string // of each node in effect
}

func readLayer(s Snapshot) (*layer, error) {
	l := &layer{indexed: map[string]bool{}, conceptOf: map[string]string{}}
	ids, err := s.IDs(semantic.KindNode)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		n, err := s.Node(id)
		if err != nil {
			return nil, err
		}
		if n.State == semantic.Unclassified || n.State == semantic.Classified {
			l.nodes = append(l.nodes, n)
			l.conceptOf[n.ID] = n.Concept
		}
	}
	if ids, err = s.IDs(semantic.KindConcept); err != nil {
		return nil, err
	}
	for _, id := range ids {
		c, err := s.Concept(id)
		if err != nil {
			return nil, err
		}
		if c.Usable() == nil {
			l.concepts++
		}
	}
	if ids, err = s.IDs(semantic.KindIndex); err != nil {
		return nil, err
	}
	for _, id := range ids {
		x, err := s.Index(id)
		if err != nil {
			return nil, err
		}
		if x.Live() {
			for _, n := range x.Nodes {
				l.indexed[n] = true
			}
		}
	}
	if ids, err = s.IDs(semantic.KindRelation); err != nil {
		return nil, err
	}
	for _, id := range ids {
		r, err := s.Relation(id)
		if err != nil {
			return nil, err
		}
		if r.Live() {
			l.relations = append(l.relations, r)
		}
	}
	return l, nil
}

// unclassified returns the nodes in effect left unclassified.
func (l *layer) unclassified() []string {
	var out []string
	for _, n := range l.nodes {
		if n.State == semantic.Unclassified {
			out = append(out, n.ID)
		}
	}
	return out
}

// impacts returns what change c calls for, each caused by it.
func (l *layer) impacts(c Change) ([]runner.Item, error) {
	cause := []string{changeID(c)}
	switch {
	case c.Kind == semantic.KindRecheck:
		var r semantic.Recheck
		if err := json.Unmarshal(c.After, &r); err != nil {
			return nil, fmt.Errorf("runtime: change %d: %w", c.ID, err)
		}
		if r.State == semantic.Open {
			return []runner.Item{{Object: runner.ObjectID(r.Object), Task: "verify", Causes: cause}}, nil
		}
	case c.Kind == semantic.KindConcept && c.Type == Created:
		var out []runner.Item
		for _, id := range l.unclassified() {
			out = append(out, runner.Item{Object: runner.ObjectID(id), Task: "classify", Causes: cause})
		}
		return out, nil
	case c.Kind == semantic.KindNode:
		// Merged by the change, whatever its type: a node made and merged by
		// one request is logged as made, merged already.
		into, err := mergedInto(c.After)
		if err != nil {
			return nil, fmt.Errorf("runtime: change %d: %w", c.ID, err)
		}
		was, err := mergedInto(c.Before)
		if err != nil {
			return nil, fmt.Errorf("runtime: change %d: %w", c.ID, err)
		}
		if into != "" && into != was {
			return []runner.Item{{Object: runner.ObjectID(into), Task: "relate", Causes: cause}}, nil
		}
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

// signals returns what the state of the layer calls for.
func (l *layer) signals() []runner.Item {
	var out []runner.Item
	if left := l.unclassified(); l.concepts > 0 && len(left) > 0 {
		out = append(out, runner.Item{Object: "index:unclassified", Task: "classify",
			Causes: []string{"signal:unclassified:" + strings.Join(left, ",")}})
	}
	var unindexed []string
	for _, n := range l.nodes {
		if !l.indexed[n.ID] {
			unindexed = append(unindexed, n.ID)
		}
	}
	if len(unindexed) > 0 {
		out = append(out, runner.Item{Object: "index:unindexed", Task: "abstract",
			Causes: []string{"signal:unindexed:" + strings.Join(unindexed, ",")}})
	}
	for _, r := range l.relations {
		if a, b := l.conceptOf[r.From], l.conceptOf[r.To]; a != "" && b != "" && a != b {
			out = append(out, runner.Item{Object: runner.ObjectID(r.ID), Task: "abstract", Causes: []string{"signal:cross-concept:" + r.ID}})
		}
	}
	return out
}
