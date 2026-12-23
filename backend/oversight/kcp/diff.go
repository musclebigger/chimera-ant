package kcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"knowledge/runtime"
	"knowledge/semantic"
)

// Semantic Diff, the way in to what changed: every proposal, by the Semantic
// Agents or a person, with what it asked for and why, what came of it, and
// the changes it actually made, before and after, as Knowledge Runtime
// compared them (#18). A proposal that changed nothing, such as judging a
// name to be a concept already there, is a proposal too, and shown, so that a
// person sees what was decided without walking the whole knowledge base.

// DiffQuery selects proposals: of a Semantic Run, with a status, within the
// versions From to Until, both included (Until Latest for the latest; a
// proposal that committed nothing is at the version that was current), and
// with changes of objects of a kind, of an object, of a type. Asked of an
// object alone, a proposal whose operations name it is selected too, though
// it changed nothing: object IDs are of a kind, and only changes say which.
// Zero fields select all. Limit, if not 0, keeps the latest Limit selected.
type DiffQuery struct {
	Run    string
	Status runtime.Status
	From   runtime.Version
	Until  runtime.Version
	Kind   semantic.ObjectKind
	Object string
	Type   runtime.ChangeType
	Limit  int
}

// Proposal is a change request and the changes it made.
type Proposal struct {
	Request *runtime.Request
	Changes []runtime.Change
}

// Diff is the proposals a query selects, latest first, read at the version
// current then; More says the limit left earlier ones out.
type Diff struct {
	Version   runtime.Version
	Proposals []Proposal
	More      bool
}

// Diff returns the proposals q selects.
func (p *Panel) Diff(ctx context.Context, q DiffQuery) (Diff, error) {
	if q.Limit < 0 || q.From < 0 || q.Until < runtime.Latest {
		return Diff{}, fmt.Errorf("%w: a limit, and the versions a diff is between, are not negative", ErrInvalid)
	}
	var d Diff
	err := p.rt.View(ctx, func(r runtime.Reader) error {
		var err error
		if d.Version, err = r.Version(); err != nil {
			return err
		}
		until := q.Until
		if until == runtime.Latest {
			until = d.Version
		}
		requests, err := r.Requests(runtime.RequestFilter{Run: q.Run, Status: q.Status})
		if err != nil {
			return err
		}
		since := max(q.From-1, 0)
		changes, err := r.Changes(runtime.ChangeFilter{Since: since, Run: q.Run})
		if err != nil {
			return err
		}
		byRequest := map[string][]runtime.Change{}
		for _, c := range changes {
			byRequest[c.Request] = append(byRequest[c.Request], c)
		}
		for _, req := range slices.Backward(requests) {
			if req.Version < q.From || req.Version > until {
				continue
			}
			p := Proposal{Request: req, Changes: byRequest[req.ID]}
			ok, err := q.bears(p)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if q.Limit != 0 && len(d.Proposals) == q.Limit {
				d.More = true
				break
			}
			d.Proposals = append(d.Proposals, p)
		}
		return nil
	})
	return d, err
}

// bears reports whether the proposal bears on what q asks about.
func (q DiffQuery) bears(p Proposal) (bool, error) {
	if q.Kind == "" && q.Object == "" && q.Type == "" {
		return true, nil
	}
	if slices.ContainsFunc(p.Changes, func(c runtime.Change) bool {
		return (q.Kind == "" || c.Kind == q.Kind) && (q.Object == "" || c.Object == q.Object) && (q.Type == "" || c.Type == q.Type)
	}) {
		return true, nil
	}
	if q.Object == "" || q.Kind != "" || q.Type != "" {
		return false, nil
	}
	for _, op := range p.Request.Ops {
		named, err := names(op.Op, q.Object)
		if err != nil {
			return false, fmt.Errorf("request %s: operation %s: %w", p.Request.ID, op.Verb, err)
		}
		if named {
			return true, nil
		}
	}
	return false, nil
}

// names reports whether the logged operation op names id: as the value of
// one of its fields, at any depth.
func names(op json.RawMessage, id string) (bool, error) {
	var fields any
	if err := json.Unmarshal(op, &fields); err != nil {
		return false, err
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch v := v.(type) {
		case string:
			return v == id
		case []any:
			return slices.ContainsFunc(v, walk)
		case map[string]any:
			for _, f := range v {
				if walk(f) {
					return true
				}
			}
		}
		return false
	}
	return walk(fields), nil
}
