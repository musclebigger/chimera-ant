// Package kcp is Knowledge Control Plane (blueprint object 32, #12): the panel
// people see the semantic layer through, to understand, find and correct what
// the Semantic Agents judged wrong. It is not a store of its own and not a
// general editor of the knowledge base: it reads the Knowledge Runtime it is
// given, at its versions, and a person's correction goes through the one
// constrained way Knowledge Runtime takes corrections (#13).
//
// People observe in the loop; they are no gate. What the Semantic Agents
// submit takes effect without waiting for anyone, and nothing here holds it
// back. The panel sees only semantics: it observes Semantic Runs, what they
// organized and left, but dispatches no work, moves no evaluation on and ends
// none, which is Task Agents' and Agent Runtime's.
//
// Every read is of one semantic version, the latest unless another is asked
// for, and says which: a version is read as it was committed (#11), so
// what is read of an earlier one is history, read only, and a correction is
// always made against the version current when it is made, checked for
// conflicts by Knowledge Runtime.
package kcp

import (
	"context"
	"errors"

	"knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// ErrInvalid is wrapped by the error of a query or a correction that is not
// well formed.
var ErrInvalid = errors.New("kcp: invalid")

// Panel is Knowledge Control Plane over a Knowledge Runtime.
type Panel struct {
	rt *runtime.Runtime
}

// New returns the panel over rt.
func New(rt *runtime.Runtime) *Panel { return &Panel{rt: rt} }

// Overview is where the semantic layer stands now: its version, the version
// of the ontology it is bound to, how many objects of each kind are in each
// state, the domains to navigate by, what is left open, what waits to be
// organized, and the Semantic Runs and corrections there have been.
type Overview struct {
	Version  runtime.Version
	Ontology int
	// Objects counts the objects of each kind by state.
	Objects map[semantic.ObjectKind]map[string]int
	Domains []*semantic.Domain
	// Unresolved and Rechecks count the items the live indexes leave open
	// and the objects waiting to be verified again.
	Unresolved int
	Rechecks   int
	// Backlog is what waits to be organized beside the main line (#10).
	Backlog runner.Backlogged
	// Runs counts the Semantic Runs by state; Corrections, people's
	// corrections by status.
	Runs        map[runner.State]int
	Corrections map[runtime.CorrectionStatus]int
	// Now is the version current once the backlog, runs and corrections
	// were read, after the objects: Version, unless the layer kept moving
	// while the overview was read again and again.
	Now runtime.Version
}

// overviewTries is how many times Overview reads again while the layer
// moves under it.
const overviewTries = 5

// counted are the kinds the overview counts.
var counted = []semantic.ObjectKind{
	semantic.KindDomain, semantic.KindConcept, semantic.KindRelationType, semantic.KindIndex,
	semantic.KindNode, semantic.KindRelation, semantic.KindEvidence, semantic.KindRule,
}

// Overview returns where the semantic layer stands now. Its objects are read
// at one version, and the backlog, runs and corrections each on their own
// after it; it is read again while a commit falls in between, so that what
// it counts is of the version it reports, and Now says the version they were
// read at if the layer never stood still long enough.
func (p *Panel) Overview(ctx context.Context) (Overview, error) {
	for try := 1; ; try++ {
		o, err := p.overview(ctx)
		if err != nil {
			return Overview{}, err
		}
		err = p.rt.View(ctx, func(r runtime.Reader) (err error) {
			o.Now, err = r.Version()
			return err
		})
		if err != nil || o.Now == o.Version || try == overviewTries {
			return o, err
		}
	}
}

func (p *Panel) overview(ctx context.Context) (Overview, error) {
	o := Overview{Objects: map[semantic.ObjectKind]map[string]int{}, Runs: map[runner.State]int{},
		Corrections: map[runtime.CorrectionStatus]int{}}
	err := p.rt.At(ctx, runtime.Latest, func(s runtime.Snapshot) error {
		o.Version = s.Version()
		for _, kind := range counted {
			items, err := all(s, kind)
			if err != nil {
				return err
			}
			states := map[string]int{}
			for _, it := range items {
				states[it.State]++
				if d, ok := it.Object.(*semantic.Domain); ok && d.Live() {
					o.Domains = append(o.Domains, d)
				}
			}
			o.Objects[kind] = states
		}
		var err error
		o.Unresolved, err = openUnresolved(s)
		if err != nil {
			return err
		}
		o.Rechecks, err = openRechecks(s)
		return err
	})
	if err != nil {
		return Overview{}, err
	}
	ontology, err := p.rt.Ontology(ctx, o.Version)
	if err != nil {
		return Overview{}, err
	}
	o.Ontology = ontology.Number
	if o.Backlog, err = p.rt.Waiting(ctx); err != nil {
		return Overview{}, err
	}
	runs, err := p.rt.Runs(ctx, "")
	if err != nil {
		return Overview{}, err
	}
	for _, r := range runs {
		o.Runs[r.State]++
	}
	corrections, err := p.rt.Corrections(ctx, runtime.CorrectionFilter{})
	if err != nil {
		return Overview{}, err
	}
	for _, c := range corrections {
		o.Corrections[c.Status]++
	}
	return o, nil
}

// openUnresolved counts the items left open on the live indexes at the
// snapshot.
func openUnresolved(s runtime.Snapshot) (int, error) {
	items, err := all(s, semantic.KindUnresolved)
	if err != nil {
		return 0, err
	}
	indexes := map[string]*semantic.Index{}
	open := 0
	for _, it := range items {
		u := it.Object.(*semantic.Unresolved)
		if u.State != semantic.ItemOpen {
			continue
		}
		x, ok := indexes[u.Index]
		if !ok {
			if x, err = s.Index(u.Index); err != nil {
				return 0, err
			}
			indexes[u.Index] = x
		}
		if x.Live() {
			open++
		}
	}
	return open, nil
}

// openRechecks counts the objects waiting to be verified again at the
// snapshot.
func openRechecks(s runtime.Snapshot) (int, error) {
	items, err := all(s, semantic.KindRecheck)
	if err != nil {
		return 0, err
	}
	open := 0
	for _, it := range items {
		if it.Object.(*semantic.Recheck).State == semantic.Open {
			open++
		}
	}
	return open, nil
}

// Runs returns the records of the Semantic Runs, in the order they started:
// what each organized, what it changed, why it ended and what it left.
func (p *Panel) Runs(ctx context.Context) ([]runner.RunRecord, error) {
	return p.rt.Runs(ctx, "")
}

// Corrections returns the formal records of people's corrections the filter
// selects, in the order they were made (#13).
func (p *Panel) Corrections(ctx context.Context, f runtime.CorrectionFilter) ([]runtime.CorrectionRecord, error) {
	return p.rt.Corrections(ctx, f)
}
