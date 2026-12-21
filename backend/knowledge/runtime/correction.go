package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"knowledge/semantic"
)

// People's corrections (#13). A person watching the semantic layer corrects
// it when they find it wrong, by one contract for every kind of correction:
// what it corrects, its type, the operations it takes, why and on what. It is
// checked as any request is, for the version it was made against and for
// integrity, and takes effect at once, a version with its Diff, what rests on
// what it changed rechecked; nothing waits for it, and it waits for no one.
// A correction of a result corrects that result; a rule (semantic.Rule) says
// how judgment is to go from now on, within the scope it names.

// CorrectionType is what a correction corrects.
type CorrectionType string

const (
	// The first four correct what the four organization tasks made; the
	// next three the ontology, evidence and what was verified; the last
	// sets, revises or revokes a rule for later judgment.
	CorrectsClassification CorrectionType = "classification"
	CorrectsConsolidation  CorrectionType = "consolidation"
	CorrectsRelationship   CorrectionType = "relationship"
	CorrectsAbstraction    CorrectionType = "abstraction"
	CorrectsOntology       CorrectionType = "ontology"
	CorrectsEvidence       CorrectionType = "evidence"
	CorrectsVerification   CorrectionType = "verification"
	CorrectsRule           CorrectionType = "rule"
)

// correctionOps are the operations each type of correction takes, by verb.
var correctionOps = map[CorrectionType][]string{
	CorrectsClassification: {"classify node", "add node", "invalidate"},
	CorrectsConsolidation:  {"merge nodes", "unmerge node", "relate", "invalidate"},
	CorrectsRelationship:   {"relate", "invalidate"},
	CorrectsAbstraction:    {"add node", "create index", "set index nodes", "move index", "scope index", "settle unresolved", "invalidate"},
	CorrectsOntology:       {"define concept", "revise concept", "reuse concept", "deprecate", "define relation type", "revise relation type", "invalidate"},
	CorrectsEvidence:       {"record evidence", "link evidence", "review evidence", "invalidate"},
	CorrectsVerification:   {"verify node", "resolve recheck"},
	CorrectsRule:           {"set rule", "revoke rule"},
}

// Corrected is what a person's change request corrects: its type, the object
// it corrects, which is there once it took effect, and the correction it
// takes back, if any.
type Corrected struct {
	Type    CorrectionType
	Target  Ref
	Revokes string `json:",omitempty"`
}

// check reports, as an error, whether a request correcting as c may be made
// by caller with ops: by a person, of a type, each op of it.
func (c *Corrected) check(r Reader, caller semantic.Caller, ops []semantic.Op) error {
	if c == nil {
		return nil
	}
	allowed, ok := correctionOps[c.Type]
	switch {
	case caller.Role != semantic.RoleHuman:
		return fmt.Errorf("%w: %s %s does not correct: corrections are people's", semantic.ErrForbidden, caller.Role, caller.Name)
	case !ok:
		return fmt.Errorf("%w: unknown type of correction %q", semantic.ErrInvalid, c.Type)
	case c.Target.ID == "":
		return fmt.Errorf("%w: a correction names what it corrects", semantic.ErrInvalid)
	}
	for i, op := range ops {
		if !slices.Contains(allowed, op.Verb()) {
			return fmt.Errorf("op %d: %w: a %s correction does not %s", i+1, semantic.ErrInvalid, c.Type, op.Verb())
		}
	}
	if c.Revokes == "" {
		return nil
	}
	revoked, err := r.Requests(RequestFilter{ID: c.Revokes})
	if err != nil {
		return err
	}
	if len(revoked) == 0 || revoked[0].Correction == nil || revoked[0].Status != Committed {
		return fmt.Errorf("%w: %s is no correction in effect, to take back", semantic.ErrInvalid, c.Revokes)
	}
	by, err := revocations(r)
	if err != nil {
		return err
	}
	if by[c.Revokes] != "" {
		return fmt.Errorf("%w: correction %s was taken back by %s already", semantic.ErrInvalid, c.Revokes, by[c.Revokes])
	}
	return nil
}

// revocations returns the corrections taken back, each with the correction
// that took it back, whatever run either was made in.
func revocations(r Reader) (map[string]string, error) {
	committed, err := r.Requests(RequestFilter{Status: Committed})
	if err != nil {
		return nil, err
	}
	by := map[string]string{}
	for _, q := range committed {
		if q.Correction != nil && q.Correction.Revokes != "" {
			by[q.Correction.Revokes] = q.ID
		}
	}
	return by, nil
}

// reached reports, as an error, whether what c corrects is there, as the
// request leaves the semantic layer.
func (c *Corrected) reached(r Reader) error {
	if c == nil {
		return nil
	}
	if _, err := load(r, c.Target); err != nil {
		return fmt.Errorf("the correction's target: %w", err)
	}
	return nil
}

// Correct submits a person's correction: req, with what it corrects. The
// receipt is the request's, and its record is among Corrections.
func (rt *Runtime) Correct(ctx context.Context, person semantic.Caller, c Corrected, req ChangeRequest) (Receipt, error) {
	if req.Reason == "" {
		return Receipt{}, fmt.Errorf("%w: a correction says why", semantic.ErrInvalid)
	}
	req.Correction = &c
	return rt.Submit(ctx, person, req)
}

// CorrectionStatus is what came of a correction.
type CorrectionStatus string

const (
	// Effective: it took effect. Unchanged: it was in effect already, and
	// changed nothing. Conflicting: something it changes was changed after
	// the version it was made against. Refused: it failed another check.
	// Failed: it could not be taken in. Revoked: a later correction took it
	// back.
	CorrectionEffective   CorrectionStatus = "effective"
	CorrectionUnchanged   CorrectionStatus = "unchanged"
	CorrectionConflicting CorrectionStatus = "conflict"
	CorrectionRefused     CorrectionStatus = "refused"
	CorrectionFailed      CorrectionStatus = "failed"
	CorrectionRevoked     CorrectionStatus = "revoked"
)

// CorrectionRecord is the formal record of a person's correction: who made
// it, what it corrects and how, the version it was made against and the one
// it made, why and on what, what it changed, before and after, and what came
// of it.
type CorrectionRecord struct {
	ID       string
	Actor    semantic.Caller
	Run      string `json:",omitempty"`
	Type     CorrectionType
	Target   Ref
	Revokes  string `json:",omitempty"`
	Base     Version
	Result   Version
	Reason   string
	Evidence []string `json:",omitempty"`
	Ops      []LoggedOp
	Changes  []Change
	Status   CorrectionStatus
	// RevokedBy is the correction that took it back; Detail, why it was
	// refused or failed.
	RevokedBy string `json:",omitempty"`
	Detail    string `json:",omitempty"`
}

// CorrectionFilter selects corrections: of a run, of a status. Zero fields
// select all.
type CorrectionFilter struct {
	Run    string
	Status CorrectionStatus
}

// Corrections returns the records of people's corrections the filter
// selects, in the order they were made.
func (rt *Runtime) Corrections(ctx context.Context, f CorrectionFilter) ([]CorrectionRecord, error) {
	var out []CorrectionRecord
	err := rt.store.View(ctx, func(r Reader) error {
		requests, err := r.Requests(RequestFilter{Run: f.Run})
		if err != nil {
			return err
		}
		records, err := correctionsOf(r, requests)
		for _, rec := range records {
			if f.Status == "" || f.Status == rec.Status {
				out = append(out, rec)
			}
		}
		return err
	})
	return out, err
}

// correctionsOf returns the records of the corrections among requests.
func correctionsOf(r Reader, requests []*Request) ([]CorrectionRecord, error) {
	revokedBy, err := revocations(r)
	if err != nil {
		return nil, err
	}
	var out []CorrectionRecord
	for _, q := range requests {
		if q.Correction == nil {
			continue
		}
		rec := CorrectionRecord{ID: q.ID, Actor: q.Caller, Run: q.Run, Type: q.Correction.Type, Target: q.Correction.Target,
			Revokes: q.Correction.Revokes, Base: q.Base, Reason: q.Reason, Evidence: q.Evidence, Ops: q.Ops,
			RevokedBy: revokedBy[q.ID], Status: correctionStatus(q, revokedBy[q.ID])}
		if q.Status == Committed {
			rec.Result = q.Version
			if rec.Changes, err = r.Changes(ChangeFilter{Request: q.ID}); err != nil {
				return nil, err
			}
		} else {
			rec.Detail = q.Result
		}
		out = append(out, rec)
	}
	return out, nil
}

func correctionStatus(q *Request, revokedBy string) CorrectionStatus {
	switch {
	case revokedBy != "":
		return CorrectionRevoked
	case q.Status == Committed:
		return CorrectionEffective
	case q.Status == NoOp:
		return CorrectionUnchanged
	case q.Status == Failed:
		return CorrectionFailed
	case q.Conflicted:
		return CorrectionConflicting
	}
	return CorrectionRefused
}

// Rules returns the rules in effect at version v, a committed version or
// Latest, that apply where scope is, at that version: what a Semantic Agent
// judging there keeps to. scope.From is the version's own.
func (rt *Runtime) Rules(ctx context.Context, v Version, scope semantic.RuleScope) ([]*semantic.Rule, error) {
	var out []*semantic.Rule
	err := rt.store.Snapshot(ctx, v, func(s Snapshot) error {
		ids, err := s.IDs(semantic.KindRule)
		if err != nil {
			return err
		}
		scope.From = int(s.Version())
		for _, id := range ids {
			r, err := s.Rule(id)
			if err != nil {
				return err
			}
			if r.Applies(scope) {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}

// setRule sets a rule, or revises it.
func setRule(tx Tx, op semantic.SetRule, at semantic.Stamp) error {
	r, err := tx.Rule(op.ID)
	switch {
	case IsNotFound(err):
		r, err = semantic.NewRule(op.ID, op.Statement, op.Scope, op.Apart, at)
		if err != nil {
			return err
		}
		return tx.Insert(r)
	case err != nil:
		return err
	}
	if err := r.Revise(op.Statement, op.Scope, op.Apart, at); err != nil {
		return err
	}
	return tx.Save(r)
}

// keepsToRules reports, as an error, whether the semantic layer a request
// leaves keeps the nodes the rules keep apart apart: none of them merged into
// one node. It is checked whenever the request merges nodes or sets a rule,
// by its ops: a node made and merged in one request changes as made.
func keepsToRules(r Reader, ops []semantic.Op) error {
	if !slices.ContainsFunc(ops, func(op semantic.Op) bool {
		switch op.(type) {
		case semantic.MergeNodes, semantic.SetRule:
			return true
		}
		return false
	}) {
		return nil
	}
	rules, err := r.Rules()
	if err != nil {
		return err
	}
	for _, rule := range rules {
		canonical := map[string]string{}
		for _, id := range rule.Apart {
			root, err := canonicalOf(r, id)
			if err != nil {
				return err
			}
			if other, ok := canonical[root]; ok {
				return fmt.Errorf("%w: rule %s keeps %s and %s apart, which are one in node %s: %s",
					semantic.ErrState, rule.ID, other, id, root, rule.Statement)
			}
			canonical[root] = id
		}
	}
	return nil
}

// canonicalOf returns the node a node is merged into, down the chain, or the
// node itself.
func canonicalOf(r Reader, id string) (string, error) {
	for seen := map[string]bool{}; !seen[id]; {
		seen[id] = true
		n, err := r.Node(id)
		if errors.Is(err, semantic.ErrNotFound) {
			return id, nil
		}
		if err != nil {
			return "", err
		}
		if n.MergedInto == "" {
			return id, nil
		}
		id = n.MergedInto
	}
	return id, nil
}
