package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"knowledge/semantic"
)

// The Semantic Change Log (#18) records how the semantic layer changes. It is
// kept with the semantic layer, in the same transactions, but it is not part
// of it: none of its records is a semantic object, and none is organized as
// knowledge. It holds two kinds of records, linked by the request's ID:
//
//   - change requests: what Semantic Agents organizing, or a person
//     correcting, asked to change, why and on what, and what came of it;
//   - changes: what actually changed, one record per object, that Knowledge
//     Runtime makes from the object before and after the commit, never from
//     what anyone says of it.
//
// A request that changes something commits the next semantic version, with
// its changes, in the transaction that changes the semantic layer. One that
// changes nothing, is rejected or fails is recorded with what came of it, and
// makes neither a change nor a version.

// Version is a semantic version: the state of the semantic layer after a
// commit. The empty layer is InitialVersion, and each commit makes the next.
type Version int64

// InitialVersion is the version of the semantic layer before any commit.
const InitialVersion Version = 0

// ChangeRequest is a request to change the semantic layer.
type ChangeRequest struct {
	// Run is the Semantic Run the request comes from, if any.
	Run string
	// Key is the request's idempotency key, which its submitter chooses. It
	// is the request's for good: submitting the request again under its key,
	// on whatever base, gives what came of it the first time and applies
	// nothing again, or, if it failed, tries it again; another request under
	// the key is refused. Required.
	Key string
	// Base is the version the request was made against. If an object the
	// request changes was changed after it, the request is rejected as a
	// conflict.
	Base Version
	// Reason is why the request is made, and Evidence what it rests on.
	Reason   string
	Evidence []string
	// Correction, when a person corrects the semantic layer, is what the
	// request corrects, by the contract of corrections (#13).
	Correction *Corrected `json:",omitempty"`
	// Ops are the operations, applied in order, all at once or not at all.
	Ops []semantic.Op
	// Proposals are what the submitter judges is to be organized next, once
	// the request took effect.
	Proposals []Proposal `json:",omitempty"`
}

// Proposal is an object the submitter of a change request judges is to be
// organized next, the organization task to do on it, and why.
type Proposal struct {
	Object string
	Task   string
	Reason string `json:",omitempty"`
}

// organizationTasks are the tasks an object may be proposed for.
var organizationTasks = []string{"classify", "consolidate", "relate", "abstract", "verify"}

// Status is what came of a change request.
type Status string

const (
	// Committed: the request changed the semantic layer, as a new version.
	Committed Status = "committed"
	// NoOp: the request passed its checks and changed nothing, as when what
	// it asks for holds already.
	NoOp Status = "no_op"
	// Rejected: the request failed its checks: who may perform its
	// operations, their fields, what they refer to, the objects' states or
	// its base version.
	Rejected Status = "rejected"
	// Failed: the request could not be carried out. Submitted again under
	// its key, it is tried again.
	Failed Status = "failed"
)

// RequestKind says whose a change request is: Semantic Agents organizing, a
// person correcting, or the store adopting, as a baseline, objects it finds
// written without the log: before the log began, or past it.
type RequestKind string

const (
	Organization RequestKind = "organization"
	Correction   RequestKind = "correction"
	Baseline     RequestKind = "baseline"
)

// Request is a change request as the log keeps it, with what came of it.
type Request struct {
	ID     string
	Kind   RequestKind
	Caller semantic.Caller
	Run    string `json:",omitempty"`
	// Key is the idempotency key it was submitted under; a baseline, which
	// no one submits, has none.
	Key        string `json:",omitempty"`
	Base       Version
	Reason     string     `json:",omitempty"`
	Evidence   []string   `json:",omitempty"`
	Correction *Corrected `json:",omitempty"`
	Ops        []LoggedOp
	Proposals  []Proposal `json:",omitempty"`
	// Digest identifies what was asked for: the run, the reason, the
	// evidence, the operations and the proposals.
	Digest    string
	Submitted time.Time
	Status    Status
	// Version is the version the request committed; for one that committed
	// nothing, the version that was current.
	Version Version
	// Result says why the request was rejected or failed; Conflicted, that
	// it was rejected for something it changes was changed after its base.
	Result     string `json:",omitempty"`
	Conflicted bool   `json:",omitempty"`
}

// conflicting reports whether the request was rejected for something it
// changes was changed after its base: flagged so, or, rejected before
// rejections were flagged, its result saying so.
func (r *Request) conflicting() bool {
	return r.Status == Rejected && (r.Conflicted || strings.HasPrefix(r.Result, ErrConflict.Error()))
}

// LoggedOp is an operation as the log keeps it: what it does, and its fields.
type LoggedOp struct {
	Verb string
	Op   json.RawMessage
}

// ChangeType is what happened to an object in a commit.
type ChangeType string

const (
	Created     ChangeType = "created"
	Modified    ChangeType = "modified"
	Merged      ChangeType = "merged"
	Invalidated ChangeType = "invalidated"
)

// Change is what actually changed of one object in a commit: the object
// before and after it, as Knowledge Runtime keeps it.
type Change struct {
	// ID orders the changes: a later change has a greater ID.
	ID      int64
	Version Version
	Request string
	Kind    semantic.ObjectKind
	Object  string
	Type    ChangeType
	// Before is the object before the commit, nil for one it created.
	Before json.RawMessage
	After  json.RawMessage
}

// Digest identifies what the object became, whenever and by whomever: making
// it the same again gives the same digest, which is how going round in
// circles shows.
func (c Change) Digest() string {
	sum := sha256.Sum256(content(c.Kind, c.After))
	return hex.EncodeToString(sum[:])
}

// content is what an object of kind is, without when and by whom it was made
// and last changed; a concept or a relation type, without the version it is
// at, so that one said again as it was is what it was.
func content(kind semantic.ObjectKind, obj json.RawMessage) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(obj, &fields) != nil {
		return obj
	}
	delete(fields, "Created")
	delete(fields, "Updated")
	if kind == semantic.KindConcept || kind == semantic.KindRelationType || kind == semantic.KindRule {
		delete(fields, "Version")
	}
	data, _ := json.Marshal(fields) // a map of raw values marshals
	return data
}

// Receipt is what came of submitting a change request.
type Receipt struct {
	Request *Request
	// Changes are the changes the request committed.
	Changes []Change
	// Replayed is set when the request was submitted before under its key,
	// and the receipt is what came of it then.
	Replayed bool
}

// ChangeFilter selects changes: those of versions after Since, of a request,
// of the requests of a run, of an object. Zero fields select all.
type ChangeFilter struct {
	Since   Version
	Request string
	Run     string
	Kind    semantic.ObjectKind
	Object  string
}

// RequestFilter selects change requests: of a run, with a status. Zero fields
// select all.
type RequestFilter struct {
	ID     string
	Run    string
	Status Status
}

// ErrKeyReused is wrapped by the error of a change request submitted under the
// key of another.
var ErrKeyReused = errors.New("runtime: the idempotency key is another request's")

// ErrConflict is wrapped by the error of a change request rejected because an
// object it changes was changed after its base version.
var ErrConflict = errors.New("runtime: changed after the base version")

// errRefused rolls back the transaction of a request rejected or failed.
var errRefused = errors.New("runtime: the change request is refused")

// Submit submits a change request on behalf of caller. Its operations are
// checked in order, each against what the ones before it made, and take
// effect together, as the next semantic version with the changes they made,
// in one transaction; or none does.
//
// The request is recorded with what came of it, and the receipt says it:
// failed too when what it changed cannot be written. The error is nil when
// the request committed or changed nothing. It says why when the request was
// rejected or failed, and when it was not recorded: one without a key or
// operations, one under the key of another, or when the store cannot tell
// whose the key is or write even the failure. A request submitted again under
// its key gives the first receipt, Replayed, with an error if it was rejected.
func (rt *Runtime) Submit(ctx context.Context, caller semantic.Caller, req ChangeRequest) (Receipt, error) {
	if req.Key == "" || len(req.Ops) == 0 {
		return Receipt{}, fmt.Errorf("%w: a change request has an idempotency key and operations", semantic.ErrInvalid)
	}
	for _, p := range req.Proposals {
		if p.Object == "" || !slices.Contains(organizationTasks, p.Task) {
			return Receipt{}, fmt.Errorf("%w: a proposal names an object and a task of %v, not %+v", semantic.ErrInvalid, organizationTasks, p)
		}
	}
	ops, digest, err := logged(req)
	if err != nil {
		return Receipt{}, err
	}
	id, err := newID()
	if err != nil {
		return Receipt{}, err
	}
	at := rt.stamp(caller)
	r := &Request{ID: id, Kind: kindOf(caller), Caller: caller, Run: req.Run, Key: req.Key, Base: req.Base,
		Reason: req.Reason, Evidence: req.Evidence, Correction: req.Correction, Ops: ops, Proposals: req.Proposals, Digest: digest, Submitted: at.At}

	var receipt Receipt
	var refused error // why the request was rejected or failed
	keyed := false    // the key is free for the request, or its failure's
	err = rt.store.Update(ctx, func(tx Tx) error {
		var done bool
		var err error
		if receipt, done, err = resubmitted(tx, req.Key, digest); done || err != nil {
			return err
		}
		keyed = true
		if r.Version, err = tx.Version(); err != nil {
			return err
		}
		changes, err := commit(tx, caller, req, at, r.Version)
		if err != nil {
			refused = err
			return errRefused
		}
		r.Status = NoOp
		if len(changes) > 0 {
			r.Status, r.Version = Committed, r.Version+1
			for i := range changes {
				changes[i].Version, changes[i].Request = r.Version, r.ID
			}
		}
		receipt = Receipt{Request: r, Changes: changes}
		return tx.Record(r, changes)
	})
	switch {
	case err == nil:
		return receipt, receipt.err()
	case errors.Is(err, errRefused):
	case !keyed:
		return Receipt{}, err
	default:
		// What the request changed could not be written: nothing of it
		// took effect.
		refused = err
	}
	// Nothing of the request took effect; what came of it is recorded on
	// its own, unless another submission under its key was recorded
	// meanwhile, which is then what came of it.
	r.Status, r.Result = Failed, refused.Error()
	if rejected(refused) {
		r.Status, r.Conflicted = Rejected, errors.Is(refused, ErrConflict)
	}
	err = rt.store.Update(ctx, func(tx Tx) error {
		var done bool
		var err error
		if receipt, done, err = resubmitted(tx, req.Key, digest); done || err != nil {
			return err
		}
		if r.Version, err = tx.Version(); err != nil {
			return err
		}
		receipt = Receipt{Request: r}
		return tx.Record(r, nil)
	})
	switch {
	case err != nil:
		return Receipt{}, errors.Join(refused, err)
	case receipt.Replayed:
		return receipt, receipt.err()
	}
	return receipt, refused
}

// err is the error a receipt given again comes with: none unless its request
// was rejected.
func (rc Receipt) err() error {
	if rc.Replayed && rc.Request.Status == Rejected {
		return fmt.Errorf("request %s under key %s was rejected: %s", rc.Request.ID, rc.Request.Key, rc.Request.Result)
	}
	return nil
}

// commit applies the request's operations, and returns the changes they made,
// if its checks pass: its base version is no later than current, the caller
// may perform each operation, each applies, and no object they change was
// changed after the base version.
func commit(tx Tx, caller semantic.Caller, req ChangeRequest, at semantic.Stamp, current Version) ([]Change, error) {
	if req.Base < InitialVersion || req.Base > current {
		return nil, fmt.Errorf("%w: base version %d, the current version is %d", semantic.ErrInvalid, req.Base, current)
	}
	for i, op := range req.Ops {
		if err := req.Correction.permit(caller, op); err != nil {
			return nil, fmt.Errorf("op %d: %w", i+1, err)
		}
	}
	if err := req.Correction.check(tx, caller, req.Reason, req.Ops); err != nil {
		return nil, err
	}
	if err := req.Correction.ruled(req.Ops); err != nil {
		return nil, err
	}
	if err := req.Correction.since(tx, req.Base); err != nil {
		return nil, err
	}
	if err := alone(req.Ops); err != nil {
		return nil, err
	}
	if err := judgedSince(tx, req.Base, req.Ops); err != nil {
		return nil, err
	}
	rec := &recorder{Tx: tx, seen: map[Ref]int{}}
	once := map[Ref]bool{}
	for i, op := range req.Ops {
		// A request goes through no ontology but the one it leaves: each
		// concept or relation type changes once in it; and each rule, every
		// version of which is in the log.
		if ref, ok := changedOnce(op); ok {
			if once[ref] {
				return nil, fmt.Errorf("op %d (%s): %w: %s %s is changed once in a request", i+1, op.Verb(), semantic.ErrInvalid, ref.Kind, ref.ID)
			}
			once[ref] = true
		}
		if err := apply(rec, op, at); err != nil {
			return nil, fmt.Errorf("op %d (%s): %w", i+1, op.Verb(), err)
		}
	}
	changes, err := rec.settle()
	if err != nil {
		return nil, err
	}
	// What the ontology changes committed affect is rechecked, as they are
	// once the request settled: a revision undone in it affects nothing.
	if err := ontologyImpact(rec, changes, at); err != nil {
		return nil, err
	}
	if changes, err = rec.settle(); err != nil {
		return nil, err
	}
	// What a person's correction changed, what rests on it is rechecked.
	if err := correctionImpact(rec, req.Correction, req.Ops, changes, at); err != nil {
		return nil, err
	}
	if changes, err = rec.settle(); err != nil {
		return nil, err
	}
	if err := keepsToOntology(tx, changes); err != nil {
		return nil, err
	}
	if err := keepsToRules(tx, req.Ops, current+1); err != nil {
		return nil, err
	}
	if err := req.Correction.reached(tx); err != nil {
		return nil, err
	}
	if err := req.Correction.undoes(tx); err != nil {
		return nil, err
	}
	for _, c := range changes {
		later, err := tx.Changes(ChangeFilter{Since: req.Base, Kind: c.Kind, Object: c.Object})
		if err != nil {
			return nil, err
		}
		if len(later) > 0 {
			return nil, fmt.Errorf("%w: %s %s was changed by version %d, after base version %d",
				ErrConflict, c.Kind, c.Object, later[len(later)-1].Version, req.Base)
		}
	}
	return changes, nil
}

// resubmitted is, for a request with digest submitted under key, the receipt
// of the request submitted under it before, if that did not fail. A request
// under the key that asked for something else, failed or not, refuses the
// key to it.
func resubmitted(r Reader, key, digest string) (Receipt, bool, error) {
	first, err := r.RequestByKey(key)
	switch {
	case IsNotFound(err):
		return Receipt{}, false, nil
	case err != nil:
		return Receipt{}, false, err
	case first.Digest != digest:
		return Receipt{}, false, fmt.Errorf("%w: key %s is request %s's, which asked for something else", ErrKeyReused, key, first.ID)
	case first.Status == Failed:
		return Receipt{}, false, nil
	}
	changes, err := r.Changes(ChangeFilter{Request: first.ID})
	if err != nil {
		return Receipt{}, false, err
	}
	return Receipt{Request: first, Changes: changes, Replayed: true}, true, nil
}

// rejected reports whether err is for a request failing its checks, rather
// than for one that could not be carried out.
func rejected(err error) bool {
	for _, e := range []error{semantic.ErrInvalid, semantic.ErrForbidden, semantic.ErrNotFound, semantic.ErrExists, semantic.ErrState, ErrConflict} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

func kindOf(caller semantic.Caller) RequestKind {
	if caller.Role == semantic.RoleHuman {
		return Correction
	}
	return Organization
}

// logged is the request's operations as the log keeps them, and the digest
// of what it asks for.
func logged(req ChangeRequest) ([]LoggedOp, string, error) {
	ops := make([]LoggedOp, len(req.Ops))
	for i, op := range req.Ops {
		data, err := json.Marshal(op)
		if err != nil {
			return nil, "", err
		}
		ops[i] = LoggedOp{Verb: op.Verb(), Op: data}
	}
	asked, err := json.Marshal(struct {
		Run        string
		Reason     string
		Evidence   []string
		Correction *Corrected `json:",omitempty"`
		Ops        []LoggedOp
		Proposals  []Proposal `json:",omitempty"`
	}{req.Run, req.Reason, req.Evidence, req.Correction, ops, req.Proposals})
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(asked)
	return ops, hex.EncodeToString(sum[:]), nil
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "CR-" + hex.EncodeToString(b), nil
}

// recorder is a transaction that keeps each object written as it was before
// and as it is after, to make the changes from.
type recorder struct {
	Tx
	seen    map[Ref]int // where each object written is in touched
	touched []touch
}

type touch struct {
	ref           Ref
	before, after json.RawMessage
}

func (r *recorder) Insert(obj any) error {
	ref, err := refOf(obj)
	if err != nil {
		return err
	}
	if err := r.Tx.Insert(obj); err != nil {
		return err
	}
	return r.wrote(ref, nil, obj)
}

func (r *recorder) Save(obj any) error {
	ref, err := refOf(obj)
	if err != nil {
		return err
	}
	var before json.RawMessage
	if _, ok := r.seen[ref]; !ok {
		stored, err := load(r.Tx, ref)
		if err != nil {
			return err
		}
		if before, err = json.Marshal(stored); err != nil {
			return err
		}
	}
	if err := r.Tx.Save(obj); err != nil {
		return err
	}
	return r.wrote(ref, before, obj)
}

// wrote keeps what obj is now and, the first time it is written, what it was.
func (r *recorder) wrote(ref Ref, before json.RawMessage, obj any) error {
	after, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	if i, ok := r.seen[ref]; ok {
		r.touched[i].after = after
		return nil
	}
	r.seen[ref] = len(r.touched)
	r.touched = append(r.touched, touch{ref: ref, before: before, after: after})
	return nil
}

// settle returns the changes: the objects written that are not what they
// were, in the order they were first written. An object written and left as
// it was, as when changed and changed back, is no change: it is put back
// exactly as it was, stamps included.
func (r *recorder) settle() ([]Change, error) {
	var changes []Change
	for _, t := range r.touched {
		if t.before == nil || !bytes.Equal(content(t.ref.Kind, t.before), content(t.ref.Kind, t.after)) {
			changes = append(changes, Change{Kind: t.ref.Kind, Object: t.ref.ID, Type: changeType(t.before, t.after), Before: t.before, After: t.after})
			continue
		}
		if bytes.Equal(t.before, t.after) {
			continue
		}
		was, err := decode(t.ref.Kind, t.before)
		if err != nil {
			return nil, err
		}
		if err := r.Tx.Save(was); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

func changeType(before, after json.RawMessage) ChangeType {
	if before == nil {
		return Created
	}
	var was, is struct{ State semantic.State }
	if json.Unmarshal(before, &was) != nil || json.Unmarshal(after, &is) != nil || is.State == was.State {
		return Modified
	}
	switch is.State {
	case semantic.Merged:
		return Merged
	case semantic.Invalidated:
		return Invalidated
	}
	return Modified
}

// refOf names an object of the semantic layer.
func refOf(obj any) (Ref, error) {
	switch o := obj.(type) {
	case *semantic.Domain:
		return Ref{semantic.KindDomain, o.ID}, nil
	case *semantic.Concept:
		return Ref{semantic.KindConcept, o.ID}, nil
	case *semantic.RelationType:
		return Ref{semantic.KindRelationType, o.ID}, nil
	case *semantic.Node:
		return Ref{semantic.KindNode, o.ID}, nil
	case *semantic.Relation:
		return Ref{semantic.KindRelation, o.ID}, nil
	case *semantic.Evidence:
		return Ref{semantic.KindEvidence, o.ID}, nil
	case *semantic.EvidenceLink:
		return Ref{semantic.KindEvidenceLink, o.ID}, nil
	case *semantic.DataSource:
		return Ref{semantic.KindDataSource, o.ID}, nil
	case *semantic.Recheck:
		return Ref{semantic.KindRecheck, o.ID}, nil
	case *semantic.Unresolved:
		return Ref{semantic.KindUnresolved, o.ID}, nil
	case *semantic.Rule:
		return Ref{semantic.KindRule, o.ID}, nil
	case *semantic.Index:
		return Ref{semantic.KindIndex, o.ID}, nil
	}
	return Ref{}, fmt.Errorf("%w: a %T is no object of the semantic layer", semantic.ErrInvalid, obj)
}

// decode is the object of the kind data is.
func decode(kind semantic.ObjectKind, data json.RawMessage) (any, error) {
	var obj any
	switch kind {
	case semantic.KindDomain:
		obj = new(semantic.Domain)
	case semantic.KindConcept:
		obj = new(semantic.Concept)
	case semantic.KindRelationType:
		obj = new(semantic.RelationType)
	case semantic.KindNode:
		obj = new(semantic.Node)
	case semantic.KindRelation:
		obj = new(semantic.Relation)
	case semantic.KindEvidence:
		obj = new(semantic.Evidence)
	case semantic.KindEvidenceLink:
		obj = new(semantic.EvidenceLink)
	case semantic.KindDataSource:
		obj = new(semantic.DataSource)
	case semantic.KindRecheck:
		obj = new(semantic.Recheck)
	case semantic.KindUnresolved:
		obj = new(semantic.Unresolved)
	case semantic.KindRule:
		obj = new(semantic.Rule)
	case semantic.KindIndex:
		obj = new(semantic.Index)
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", semantic.ErrInvalid, kind)
	}
	return obj, json.Unmarshal(data, obj)
}

// load reads the object a ref names.
func load(r Reader, ref Ref) (any, error) {
	switch ref.Kind {
	case semantic.KindDomain:
		return r.Domain(ref.ID)
	case semantic.KindConcept:
		return r.Concept(ref.ID)
	case semantic.KindRelationType:
		return r.RelationType(ref.ID)
	case semantic.KindNode:
		return r.Node(ref.ID)
	case semantic.KindRelation:
		return r.Relation(ref.ID)
	case semantic.KindEvidence:
		return r.Evidence(ref.ID)
	case semantic.KindEvidenceLink:
		return r.EvidenceLink(ref.ID)
	case semantic.KindDataSource:
		return r.DataSource(ref.ID)
	case semantic.KindRecheck:
		return r.Recheck(ref.ID)
	case semantic.KindUnresolved:
		return r.Unresolved(ref.ID)
	case semantic.KindRule:
		return r.Rule(ref.ID)
	case semantic.KindIndex:
		return r.Index(ref.ID)
	}
	return nil, fmt.Errorf("%w: unknown kind %q", semantic.ErrInvalid, ref.Kind)
}
