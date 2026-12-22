package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"knowledge/semantic"
)

// Objective facts (#19). What Knowledge Runtime tells of the semantic layer
// is counted from the Semantic Change Log, the one record of what was asked
// and what took effect; nothing is counted twice or kept apart from it. Three
// kinds of facts stay apart: what was asked, by Semantic Agents organizing or
// by people, operation by operation, and what came of it; what actually took
// effect, change by change; and people's corrections, by what came of them.
// Twenty merges asked for of which twelve took effect are twelve merges. The
// facts are of a window of versions, named, never the latest state taken for
// a past one; what they are good for, a measure of quality or not, is for
// whoever reads them to say.

// FactFilter selects the facts of a window of semantic versions, after From
// up to To, a committed version or Latest, and of a Semantic Run; an empty
// Run selects all, those of no run included. A request belongs to the window
// if it was made while a version from From on and before To was current; or
// To, while it is current: the window is open, and those requests are of the
// window from To once a later version is committed. Windows one after the
// other take in each request once.
type FactFilter struct {
	Run      string
	From, To Version
}

// Facts are the objective facts of a window: the versions it is from and to,
// To resolved when Latest, and whether it is open, To current and its
// requests still coming; the operations asked for, and what came of them;
// the changes that took effect; and people's corrections.
type Facts struct {
	Run         string `json:",omitempty"`
	From, To    Version
	Open        bool
	Requests    []RequestFacts
	Changes     []ChangeFacts
	Corrections []CorrectionFacts
}

// RequestFacts count the operations of one verb asked for by one kind of
// request, by what came of the requests they were in: committed, committing
// nothing, rejected (conflicting, of those, with a change made after their
// base) or failed.
type RequestFacts struct {
	Kind       RequestKind
	Verb       string
	Committed  int
	NoOp       int
	Rejected   int
	Conflicted int
	Failed     int
}

// ChangeFacts count the changes of one type to objects of one kind, in one
// domain, "" for an object of none, that one kind of request made.
type ChangeFacts struct {
	By     RequestKind
	Domain string `json:",omitempty"`
	Kind   semantic.ObjectKind
	Type   ChangeType
	Count  int
}

// CorrectionFacts count people's corrections of one type by what came of
// them, as it stands now: one taken back later counts as revoked.
type CorrectionFacts struct {
	Type   CorrectionType
	Status CorrectionStatus
	Count  int
}

// Facts returns the objective facts the filter selects.
func (rt *Runtime) Facts(ctx context.Context, f FactFilter) (Facts, error) {
	out := Facts{Run: f.Run, From: f.From, To: f.To}
	err := rt.store.View(ctx, func(r Reader) error {
		current, err := r.Version()
		if err != nil {
			return err
		}
		if out.To == Latest {
			out.To = current
		}
		if out.From < InitialVersion || out.From > out.To || out.To > current {
			return fmt.Errorf("%w: no window of versions from %d to %d, with %d current", semantic.ErrInvalid, out.From, out.To, current)
		}
		out.Open = out.To == current
		all, err := r.Requests(RequestFilter{Run: f.Run})
		if err != nil {
			return err
		}
		kinds := map[string]RequestKind{}
		var requests []*Request
		for _, q := range all {
			kinds[q.ID] = q.Kind
			// A request that committed made its version; any other was
			// made while its version was current.
			made := q.Version
			if q.Status == Committed {
				made--
			}
			if made >= out.From && (made < out.To || out.Open && made == out.To) {
				requests = append(requests, q)
			}
		}
		out.Requests = requestFacts(requests)
		if out.Changes, err = changeFacts(r, f.Run, out.From, out.To, kinds); err != nil {
			return err
		}
		records, err := correctionsOf(r, requests)
		if err != nil {
			return err
		}
		out.Corrections = correctionFacts(records)
		return nil
	})
	return out, err
}

func requestFacts(requests []*Request) []RequestFacts {
	byKey := map[[2]string]*RequestFacts{}
	for _, q := range requests {
		for _, op := range q.Ops {
			key := [2]string{string(q.Kind), op.Verb}
			c := byKey[key]
			if c == nil {
				c = &RequestFacts{Kind: q.Kind, Verb: op.Verb}
				byKey[key] = c
			}
			switch q.Status {
			case Committed:
				c.Committed++
			case NoOp:
				c.NoOp++
			case Rejected:
				c.Rejected++
				if q.conflicting() {
					c.Conflicted++
				}
			case Failed:
				c.Failed++
			}
		}
	}
	out := make([]RequestFacts, 0, len(byKey))
	for _, c := range byKey {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b RequestFacts) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Verb, b.Verb)) })
	return out
}

// changeFacts counts the changes of versions after from up to to, of run,
// each by the kind of the request that made it, of kinds.
func changeFacts(r Reader, run string, from, to Version, kinds map[string]RequestKind) ([]ChangeFacts, error) {
	changes, err := r.Changes(ChangeFilter{Since: from, Run: run})
	if err != nil {
		return nil, err
	}
	byKey := map[ChangeFacts]int{}
	for _, c := range changes {
		if c.Version > to {
			continue
		}
		// Objects are never deleted: every change has what it made.
		var in struct{ Domain string }
		if err := json.Unmarshal(c.After, &in); err != nil {
			return nil, fmt.Errorf("change %d: %w", c.ID, err)
		}
		byKey[ChangeFacts{By: kinds[c.Request], Domain: in.Domain, Kind: c.Kind, Type: c.Type}]++
	}
	out := make([]ChangeFacts, 0, len(byKey))
	for k, n := range byKey {
		k.Count = n
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b ChangeFacts) int {
		return cmp.Or(cmp.Compare(a.By, b.By), cmp.Compare(a.Domain, b.Domain), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Type, b.Type))
	})
	return out, nil
}

func correctionFacts(records []CorrectionRecord) []CorrectionFacts {
	byKey := map[CorrectionFacts]int{}
	for _, rec := range records {
		byKey[CorrectionFacts{Type: rec.Type, Status: rec.Status}]++
	}
	out := make([]CorrectionFacts, 0, len(byKey))
	for k, n := range byKey {
		k.Count = n
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b CorrectionFacts) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Status, b.Status))
	})
	return out
}
