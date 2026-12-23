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

// correctionKinds are the kinds of objects each type of correction may
// invalidate.
var correctionKinds = map[CorrectionType][]semantic.ObjectKind{
	CorrectsClassification: {semantic.KindNode},
	CorrectsConsolidation:  {semantic.KindNode, semantic.KindRelation},
	CorrectsRelationship:   {semantic.KindRelation},
	CorrectsAbstraction:    {semantic.KindNode, semantic.KindIndex},
	CorrectsOntology:       {semantic.KindConcept, semantic.KindRelationType},
	CorrectsEvidence:       {semantic.KindEvidence, semantic.KindEvidenceLink},
}

// CorrectionContract is what a type of correction may do: the operations it
// takes, by verb, and the kinds of objects it may invalidate.
type CorrectionContract struct {
	Verbs       []string
	Invalidates []semantic.ObjectKind `json:",omitempty"`
}

// CorrectionContracts returns the contract of every type of correction, which
// a correction is checked against.
func CorrectionContracts() map[CorrectionType]CorrectionContract {
	out := make(map[CorrectionType]CorrectionContract, len(correctionOps))
	for t, verbs := range correctionOps {
		out[t] = CorrectionContract{Verbs: slices.Clone(verbs), Invalidates: slices.Clone(correctionKinds[t])}
	}
	return out
}

// Corrected is what a person's change request corrects: its type, the object
// it corrects, which is there once it took effect, and the correction it
// takes back, if any.
type Corrected struct {
	Type    CorrectionType
	Target  Ref
	Revokes string `json:",omitempty"`
}

// permit reports, as an error, whether caller may make op: as anyone may,
// or, a person correcting as c, as the correction's type takes it.
func (c *Corrected) permit(caller semantic.Caller, op semantic.Op) error {
	err := semantic.Permit(caller, op)
	if c != nil && caller.Role == semantic.RoleHuman && errors.Is(err, semantic.ErrForbidden) && slices.Contains(correctionOps[c.Type], op.Verb()) {
		return nil
	}
	return err
}

// ruled reports, as an error, whether ops set or revoke a rule other than by
// a rule correction, c: a rule is a person's correction of later judgment,
// and on record as one.
func (c *Corrected) ruled(ops []semantic.Op) error {
	if c != nil && c.Type == CorrectsRule {
		return nil
	}
	for i, op := range ops {
		switch op.(type) {
		case semantic.SetRule, semantic.RevokeRule:
			return fmt.Errorf("op %d (%s): %w: a rule is set or revoked by a rule correction", i+1, op.Verb(), semantic.ErrInvalid)
		}
	}
	return nil
}

// since reports, as an error wrapping ErrConflict, whether what c corrects
// changed after base: the correction was made on what it no longer is.
func (c *Corrected) since(r Reader, base Version) error {
	if c == nil {
		return nil
	}
	later, err := r.Changes(ChangeFilter{Since: base, Kind: c.Target.Kind, Object: c.Target.ID})
	if err != nil {
		return err
	}
	if len(later) > 0 {
		return fmt.Errorf("%w: %s %s, which the correction corrects, was changed by version %d, after base version %d",
			ErrConflict, c.Target.Kind, c.Target.ID, later[len(later)-1].Version, base)
	}
	return nil
}

// check reports, as an error, whether a request correcting as c, saying why
// as reason, may be made by caller with ops: by a person, saying why, of a
// type, each op of it, naming what the correction corrects and ending only
// what the type corrects; one taking back a correction, of what that one
// corrected.
func (c *Corrected) check(r Reader, caller semantic.Caller, reason string, ops []semantic.Op) error {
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
	case reason == "":
		return fmt.Errorf("%w: a correction says why", semantic.ErrInvalid)
	}
	// What an op may name: the target; taking back a correction, what that
	// one changed too.
	about := []Ref{c.Target}
	if c.Revokes != "" {
		taken, err := c.takenBack(r)
		if err != nil {
			return err
		}
		for _, ch := range taken {
			about = append(about, Ref{ch.Kind, ch.Object})
		}
	}
	for i, op := range ops {
		if !slices.Contains(allowed, op.Verb()) {
			return fmt.Errorf("op %d: %w: a %s correction does not %s", i+1, semantic.ErrInvalid, c.Type, op.Verb())
		}
		if inv, ok := op.(semantic.Invalidate); ok && !slices.Contains(correctionKinds[c.Type], inv.Kind) {
			return fmt.Errorf("op %d: %w: a %s correction does not invalidate a %s", i+1, semantic.ErrInvalid, c.Type, inv.Kind)
		}
		if !slices.ContainsFunc(named(op), func(ref Ref) bool { return slices.Contains(about, ref) }) {
			return fmt.Errorf("op %d (%s): %w: it names nothing of %s %s, which the correction corrects", i+1, op.Verb(), semantic.ErrInvalid, c.Target.Kind, c.Target.ID)
		}
	}
	return nil
}

// takenBack returns what the correction c takes back changed, its own
// changes and its target's recheck, not what it reopened downstream; and
// reports, as an error, whether it may be taken back: a correction in
// effect, of the same target, not taken back already.
func (c *Corrected) takenBack(r Reader) ([]Change, error) {
	revoked, err := r.Requests(RequestFilter{ID: c.Revokes})
	if err != nil {
		return nil, err
	}
	if len(revoked) == 0 || revoked[0].Correction == nil || revoked[0].Status != Committed {
		return nil, fmt.Errorf("%w: %s is no correction in effect, to take back", semantic.ErrInvalid, c.Revokes)
	}
	if was := revoked[0].Correction.Target; was != c.Target {
		return nil, fmt.Errorf("%w: correction %s corrected %s %s, not %s %s", semantic.ErrInvalid, c.Revokes, was.Kind, was.ID, c.Target.Kind, c.Target.ID)
	}
	by, err := revocations(r)
	if err != nil {
		return nil, err
	}
	if by[c.Revokes] != "" {
		return nil, fmt.Errorf("%w: correction %s was taken back by %s already", semantic.ErrInvalid, c.Revokes, by[c.Revokes])
	}
	changes, err := r.Changes(ChangeFilter{Request: c.Revokes})
	if err != nil {
		return nil, err
	}
	recheck := semantic.RecheckID(c.Target.Kind, c.Target.ID)
	return slices.DeleteFunc(changes, func(ch Change) bool { return ch.Kind == semantic.KindRecheck && ch.Object != recheck }), nil
}

// revocations returns the corrections taken back, each with the correction
// that took it back, whatever run either was made in.
func revocations(r Reader) (map[string]string, error) {
	by := map[string]string{}
	// One that changed nothing, the correction undone already, takes it
	// back all the same.
	for _, status := range []Status{Committed, NoOp} {
		requests, err := r.Requests(RequestFilter{Status: status})
		if err != nil {
			return nil, err
		}
		for _, q := range requests {
			if q.Correction != nil && q.Correction.Revokes != "" {
				by[q.Correction.Revokes] = q.ID
			}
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

// undoes reports, as an error, whether a request taking back a correction
// leaves everything that correction itself changed as it left it: taking it
// back changes back at least a field it changed of an object its operations
// named, or of the recheck it resolved. What it changed unnamed, as an index
// a merge leaves organizing the node merged into, and the rechecks it
// reopened, others may change since, and that takes nothing back. What
// another request undid already is taken back.
func (c *Corrected) undoes(r Reader) error {
	if c == nil || c.Revokes == "" {
		return nil
	}
	revoked, err := r.Requests(RequestFilter{ID: c.Revokes})
	if err != nil {
		return err
	}
	var own []Ref
	for _, logged := range revoked[0].Ops {
		op, err := semantic.Decode(logged.Verb, logged.Op)
		if err != nil {
			return err
		}
		own = append(own, named(op)...)
		if o, ok := op.(semantic.ResolveRecheck); ok {
			own = append(own, Ref{semantic.KindRecheck, semantic.RecheckID(o.Kind, o.Object)})
		}
	}
	changes, err := r.Changes(ChangeFilter{Request: c.Revokes})
	if err != nil {
		return err
	}
	for _, ch := range changes {
		ref := Ref{ch.Kind, ch.Object}
		if !slices.Contains(own, ref) {
			continue
		}
		now, err := load(r, ref)
		if err != nil {
			return err
		}
		data, err := json.Marshal(now)
		if err != nil {
			return err
		}
		var before, after, current map[string]json.RawMessage
		if ch.Before != nil {
			if err := json.Unmarshal(content(ch.Kind, ch.Before), &before); err != nil {
				return err
			}
		}
		if err := errors.Join(json.Unmarshal(content(ch.Kind, ch.After), &after), json.Unmarshal(content(ch.Kind, data), &current)); err != nil {
			return err
		}
		// A field left out, as one made empty is, counts as one changed too.
		for field := range joined(before, after) {
			if !bytes.Equal(before[field], after[field]) && !bytes.Equal(current[field], after[field]) {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: correction %s is left as it made it: taking it back changes back something it changed", semantic.ErrInvalid, c.Revokes)
}

// joined returns the fields of a and b.
func joined(a, b map[string]json.RawMessage) map[string]bool {
	out := map[string]bool{}
	for field := range a {
		out[field] = true
	}
	for field := range b {
		out[field] = true
	}
	return out
}

// named returns the objects op names: what it changes, and what it changes
// that by.
func named(op semantic.Op) []Ref {
	node := func(id string) Ref { return Ref{semantic.KindNode, id} }
	nodes := func(ids []string) []Ref {
		out := make([]Ref, len(ids))
		for i, id := range ids {
			out[i] = node(id)
		}
		return out
	}
	switch o := op.(type) {
	case semantic.DefineConcept:
		return []Ref{{semantic.KindConcept, o.ID}}
	case semantic.ReviseConcept:
		return []Ref{{semantic.KindConcept, o.Concept}}
	case semantic.ReuseConcept:
		return []Ref{{semantic.KindConcept, o.Concept}}
	case semantic.Deprecate:
		return []Ref{{o.Kind, o.ID}, {o.Kind, o.ReplacedBy}}
	case semantic.DefineRelationType:
		return []Ref{{semantic.KindRelationType, o.ID}}
	case semantic.ReviseRelationType:
		return []Ref{{semantic.KindRelationType, o.ID}}
	case semantic.AddNode:
		return append([]Ref{node(o.ID)}, nodes(o.DerivedFrom)...)
	case semantic.ClassifyNode:
		return []Ref{node(o.Node), {semantic.KindConcept, o.Concept}}
	case semantic.VerifyNode:
		return []Ref{node(o.Node)}
	case semantic.MergeNodes:
		return append([]Ref{node(o.Into)}, nodes(o.Nodes)...)
	case semantic.UnmergeNode:
		return []Ref{node(o.Node)}
	case semantic.Relate:
		return []Ref{{semantic.KindRelation, o.ID}, node(o.From), node(o.To)}
	case semantic.RecordEvidence:
		return []Ref{{semantic.KindEvidence, o.ID}}
	case semantic.LinkEvidence:
		return []Ref{{semantic.KindEvidenceLink, o.ID}, {semantic.KindEvidence, o.Evidence}, node(o.Node), {semantic.KindRelation, o.Relation}}
	case semantic.ReviewEvidence:
		return []Ref{{semantic.KindEvidence, o.Evidence}}
	case semantic.ResolveRecheck:
		return []Ref{{o.Kind, o.Object}}
	case semantic.CreateIndex:
		return []Ref{{semantic.KindIndex, o.ID}}
	case semantic.SetIndexNodes:
		return append([]Ref{{semantic.KindIndex, o.Index}}, nodes(o.Nodes)...)
	case semantic.MoveIndex:
		return []Ref{{semantic.KindIndex, o.Index}}
	case semantic.ScopeIndex:
		return []Ref{{semantic.KindIndex, o.Index}}
	case semantic.SettleUnresolved:
		return []Ref{{semantic.KindUnresolved, o.ID}}
	case semantic.SetRule:
		return []Ref{{semantic.KindRule, o.ID}}
	case semantic.RevokeRule:
		return []Ref{{semantic.KindRule, o.ID}}
	case semantic.Invalidate:
		return []Ref{{o.Kind, o.ID}}
	}
	return nil
}

// correctionImpact rechecks what rests on what a correction changed, and what
// it changed without naming it, but for the rechecks and the ontology, which
// have their own: the correction does not wait for it.
func correctionImpact(tx Tx, c *Corrected, ops []semantic.Op, changes []Change, at semantic.Stamp) error {
	if c == nil {
		return nil
	}
	var changed []Ref
	var unnamed []Affected
	for _, ch := range changes {
		switch ch.Kind {
		case semantic.KindRecheck, semantic.KindConcept, semantic.KindRelationType, semantic.KindRule:
			continue
		}
		ref := Ref{ch.Kind, ch.Object}
		changed = append(changed, ref)
		// What the correction changed without naming it, as an index a
		// merge leaves organizing the node merged into, is rechecked too.
		if !slices.ContainsFunc(ops, func(op semantic.Op) bool { return slices.Contains(named(op), ref) }) {
			unnamed = append(unnamed, Affected{Ref: ref, Direct: true, Path: []Ref{c.Target, ref}})
		}
	}
	all, err := affected(tx, changed)
	if err != nil {
		return err
	}
	all = append(unnamed, all...)
	// What the correction's operations rechecked already, as invalidating a
	// relation that carried a change does, is rechecked once.
	all = slices.DeleteFunc(all, func(a Affected) bool {
		return slices.ContainsFunc(changes, func(ch Change) bool {
			return ch.Kind == semantic.KindRecheck && ch.Object == semantic.RecheckID(a.Ref.Kind, a.Ref.ID)
		})
	})
	return reopen(tx, all, fmt.Sprintf("a %s correction of %s %s", c.Type, c.Target.Kind, c.Target.ID), at)
}

// Correct submits a person's correction: req, with what it corrects. The
// receipt is the request's, and its record is among Corrections.
func (rt *Runtime) Correct(ctx context.Context, person semantic.Caller, c Corrected, req ChangeRequest) (Receipt, error) {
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
		if q.Kind != Correction {
			continue
		}
		// A person's request made without the contract is of no type.
		rec := CorrectionRecord{ID: q.ID, Actor: q.Caller, Run: q.Run, Base: q.Base, Reason: q.Reason, Evidence: q.Evidence, Ops: q.Ops,
			RevokedBy: revokedBy[q.ID], Status: correctionStatus(q, revokedBy[q.ID])}
		if c := q.Correction; c != nil {
			rec.Type, rec.Target, rec.Revokes = c.Type, c.Target, c.Revokes
		}
		switch q.Status {
		case Committed:
			rec.Result = q.Version
			if rec.Changes, err = r.Changes(ChangeFilter{Request: q.ID}); err != nil {
				return nil, err
			}
		case NoOp:
			rec.Result = q.Version // taken, at the version then current
		default:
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
	case q.conflicting():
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
// leaves, at version v, keeps apart the nodes the rules keep apart, where a
// rule applies to consolidating them (its domain, concept and task): a rule
// the request sets keeps them apart wholly, whatever version it applies
// from; a rule applying at v refuses a merge into what its nodes are in. A
// merge it let be before it applied stands, for a person to undo, and holds
// up no merge of other nodes.
func keepsToRules(r Reader, ops []semantic.Op, v Version) error {
	set := map[string]bool{}
	var merged []string
	for _, op := range ops {
		switch o := op.(type) {
		case semantic.SetRule:
			set[o.ID] = true
		case semantic.MergeNodes:
			merged = append(append(merged, o.Into), o.Nodes...)
		}
	}
	if len(set) == 0 && len(merged) == 0 {
		return nil
	}
	touched := map[string]bool{}
	for _, id := range merged {
		chain, err := chainOf(r, id)
		if err != nil {
			return err
		}
		touched[chain[len(chain)-1]] = true
	}
	rules, err := r.Rules()
	if err != nil {
		return err
	}
	for _, rule := range rules {
		type kept struct {
			id    string
			chain []string
		}
		canonical := map[string]kept{}
		for _, id := range rule.Apart {
			chain, err := chainOf(r, id)
			if err != nil {
				return err
			}
			root := chain[len(chain)-1]
			first, ok := canonical[root]
			canonical[root] = kept{id, chain}
			if !ok || !set[rule.ID] && !touched[root] {
				continue
			}
			other := first.id
			// Merging is the consolidation task: the rule keeps them apart
			// where it applies to consolidating what they are one in; one the
			// request sets, whatever version it applies from.
			// It applies where it applies to any node down either one's
			// merges, to the node they are one in: a node made to merge them
			// into may be of no concept, and so may one merged into it.
			applies := false
			for _, n := range slices.Concat(first.chain, chain) {
				if applies, err = appliesTo(r, rule, n, v, set[rule.ID]); err != nil {
					return err
				} else if applies {
					break
				}
			}
			if applies {
				return fmt.Errorf("%w: rule %s keeps %s and %s apart, which are one in node %s: %s",
					semantic.ErrState, rule.ID, other, id, root, rule.Statement)
			}
		}
	}
	return nil
}

// appliesTo reports whether rule applies to consolidating node at version v,
// in its domain and under its concept; at any version, if set is true.
func appliesTo(r Reader, rule *semantic.Rule, node string, v Version, set bool) (bool, error) {
	n, err := r.Node(node)
	if err != nil {
		return false, err
	}
	at := int(v)
	if set {
		at = max(at, rule.Scope.From)
	}
	return rule.Applies(semantic.RuleScope{Domain: n.Domain, Concept: n.Concept, Task: "consolidate", From: at}), nil
}

// chainOf returns the nodes down a node's merges: the node, each it is
// merged into, and last the one it is one in.
func chainOf(r Reader, id string) ([]string, error) {
	var chain []string
	for seen := map[string]bool{}; !seen[id]; {
		seen[id] = true
		chain = append(chain, id)
		n, err := r.Node(id)
		if errors.Is(err, semantic.ErrNotFound) {
			return chain, nil
		}
		if err != nil {
			return nil, err
		}
		if n.MergedInto == "" {
			return chain, nil
		}
		id = n.MergedInto
	}
	return chain, nil
}
