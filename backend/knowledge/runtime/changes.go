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
	// Key is the request's idempotency key, which its submitter chooses.
	// Submitting the request again under its key, on whatever base, gives
	// what came of it the first time and applies nothing again; a request
	// that failed is tried again. Required.
	Key string
	// Base is the version the request was made against. If an object the
	// request changes was changed after it, the request is rejected as a
	// conflict.
	Base Version
	// Reason is why the request is made, and Evidence what it rests on.
	Reason   string
	Evidence []string
	// Ops are the operations, applied in order, all at once or not at all.
	Ops []semantic.Op
}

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

// RequestKind says whose a change request is: Semantic Agents organizing, or
// a person correcting.
type RequestKind string

const (
	Organization RequestKind = "organization"
	Correction   RequestKind = "correction"
)

// Request is a change request as the log keeps it, with what came of it.
type Request struct {
	ID       string
	Kind     RequestKind
	Caller   semantic.Caller
	Run      string `json:",omitempty"`
	Key      string
	Base     Version
	Reason   string   `json:",omitempty"`
	Evidence []string `json:",omitempty"`
	Ops      []LoggedOp
	// Digest identifies what was asked for: the run, the reason, the
	// evidence and the operations.
	Digest    string
	Submitted time.Time
	Status    Status
	// Version is the version the request committed; for one that committed
	// nothing, the version that was current.
	Version Version
	// Result says why the request was rejected or failed.
	Result string `json:",omitempty"`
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
	var obj map[string]json.RawMessage
	content := []byte(c.After)
	if json.Unmarshal(c.After, &obj) == nil {
		delete(obj, "Created")
		delete(obj, "Updated")
		content, _ = json.Marshal(obj) // a map of raw values marshals
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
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
// The request is recorded with what came of it, and the receipt says it. The
// error is nil when the request committed or changed nothing. It says why
// when the request was rejected or failed, and when it was not recorded: one
// without a key or operations, one under the key of another, or when the
// store fails. A request submitted again under its key gives the first
// receipt, Replayed, with an error if it was rejected.
func (rt *Runtime) Submit(ctx context.Context, caller semantic.Caller, req ChangeRequest) (Receipt, error) {
	if req.Key == "" || len(req.Ops) == 0 {
		return Receipt{}, fmt.Errorf("%w: a change request has an idempotency key and operations", semantic.ErrInvalid)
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
		Reason: req.Reason, Evidence: req.Evidence, Ops: ops, Digest: digest, Submitted: at.At}

	var receipt Receipt
	var refused error // why the request was rejected or failed
	err = rt.store.Update(ctx, func(tx Tx) error {
		first, err := tx.RequestByKey(req.Key)
		switch {
		case err == nil:
			receipt, err = replay(tx, first, digest)
			return err
		case !IsNotFound(err):
			return err
		}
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
	case errors.Is(err, errRefused):
	case err != nil:
		return Receipt{}, err
	case receipt.Replayed && receipt.Request.Status == Rejected:
		return receipt, fmt.Errorf("request %s under key %s was rejected: %s", receipt.Request.ID, req.Key, receipt.Request.Result)
	default:
		return receipt, nil
	}
	// Nothing of the request took effect; what came of it is recorded on
	// its own.
	r.Status, r.Result = Failed, refused.Error()
	if rejected(refused) {
		r.Status = Rejected
	}
	err = rt.store.Update(ctx, func(tx Tx) error {
		var err error
		if r.Version, err = tx.Version(); err != nil {
			return err
		}
		return tx.Record(r, nil)
	})
	if err != nil {
		return Receipt{}, errors.Join(refused, err)
	}
	return Receipt{Request: r}, refused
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
		if err := semantic.Permit(caller, op); err != nil {
			return nil, fmt.Errorf("op %d: %w", i+1, err)
		}
	}
	rec := &recorder{Tx: tx, seen: map[Ref]int{}}
	for i, op := range req.Ops {
		if err := apply(rec, op, at); err != nil {
			return nil, fmt.Errorf("op %d (%s): %w", i+1, op.Verb(), err)
		}
	}
	changes := rec.changes()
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

// replay is the receipt of the request first submitted under a key, for one
// submitted again under it.
func replay(r Reader, first *Request, digest string) (Receipt, error) {
	if first.Digest != digest {
		return Receipt{}, fmt.Errorf("%w: key %s is request %s's, which asked for something else", ErrKeyReused, first.Key, first.ID)
	}
	changes, err := r.Changes(ChangeFilter{Request: first.ID})
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Request: first, Changes: changes, Replayed: true}, nil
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
		Run      string
		Reason   string
		Evidence []string
		Ops      []LoggedOp
	}{req.Run, req.Reason, req.Evidence, ops})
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

// changes are the objects written that are not as they were, in the order
// they were first written.
func (r *recorder) changes() []Change {
	var changes []Change
	for _, t := range r.touched {
		if bytes.Equal(t.before, t.after) {
			continue
		}
		changes = append(changes, Change{Kind: t.ref.Kind, Object: t.ref.ID, Type: changeType(t.before, t.after), Before: t.before, After: t.after})
	}
	return changes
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
	case *semantic.Index:
		return Ref{semantic.KindIndex, o.ID}, nil
	}
	return Ref{}, fmt.Errorf("%w: a %T is no object of the semantic layer", semantic.ErrInvalid, obj)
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
	case semantic.KindIndex:
		return r.Index(ref.ID)
	}
	return nil, fmt.Errorf("%w: unknown kind %q", semantic.ErrInvalid, ref.Kind)
}
