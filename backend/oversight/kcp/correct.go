package kcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"knowledge/runtime"
	"knowledge/semantic"
)

// A person corrects through the one way Knowledge Runtime takes corrections
// (#13): a change request saying what it corrects and why, made of the
// operations that type of correction may take, against the version the
// person saw. It takes effect at once, a new version, or is refused, a
// conflict if what it changes was changed since; either way it is on record.
// There is no approval, and no other way to write.

// Correction is a person's correction, as the panel takes it: who makes it,
// under which idempotency key, of which type, of which object, the
// correction it takes back if any, the version it is made against, why, on
// what, and its operations, each by verb and fields as Knowledge Runtime logs
// it.
type Correction struct {
	Person   string
	Key      string
	Type     runtime.CorrectionType
	Target   runtime.Ref
	Revokes  string
	Base     runtime.Version
	Reason   string
	Evidence []string
	Ops      []runtime.LoggedOp
}

// Correct submits the correction c. The receipt is what came of it, recorded
// whether it took effect or not; the error says why it did not, and wraps
// ErrInvalid for one not well formed enough to be submitted.
func (p *Panel) Correct(ctx context.Context, c Correction) (runtime.Receipt, error) {
	if c.Person == "" {
		return runtime.Receipt{}, fmt.Errorf("%w: a correction says who makes it", ErrInvalid)
	}
	ops := make([]semantic.Op, len(c.Ops))
	for i, op := range c.Ops {
		var err error
		if ops[i], err = semantic.Decode(op.Verb, op.Op); err != nil {
			return runtime.Receipt{}, fmt.Errorf("%w: operation %d: %w", ErrInvalid, i+1, err)
		}
	}
	return p.rt.Correct(ctx, semantic.Caller{Role: semantic.RoleHuman, Name: c.Person},
		runtime.Corrected{Type: c.Type, Target: c.Target, Revokes: c.Revokes},
		runtime.ChangeRequest{Key: c.Key, Base: c.Base, Reason: c.Reason, Evidence: c.Evidence, Ops: ops})
}

// Contract is what each type of correction may do: the operations it takes,
// each with its fields, blank, to fill in, and the kinds of objects it may
// invalidate.
type Contract struct {
	Ops         []runtime.LoggedOp
	Invalidates []semantic.ObjectKind `json:",omitempty"`
}

// blanks are the operations a correction may take, blank, by verb.
var blanks = func() map[string]semantic.Op {
	ops := []semantic.Op{
		semantic.ClassifyNode{}, semantic.AddNode{}, semantic.Invalidate{},
		semantic.MergeNodes{}, semantic.UnmergeNode{}, semantic.Relate{},
		semantic.CreateIndex{}, semantic.SetIndexNodes{}, semantic.MoveIndex{}, semantic.ScopeIndex{}, semantic.SettleUnresolved{},
		semantic.DefineConcept{}, semantic.ReviseConcept{}, semantic.ReuseConcept{}, semantic.Deprecate{},
		semantic.DefineRelationType{}, semantic.ReviseRelationType{},
		semantic.RecordEvidence{}, semantic.LinkEvidence{}, semantic.ReviewEvidence{},
		semantic.VerifyNode{}, semantic.ResolveRecheck{},
		semantic.SetRule{}, semantic.RevokeRule{},
	}
	out := make(map[string]semantic.Op, len(ops))
	for _, op := range ops {
		out[op.Verb()] = op
	}
	return out
}()

// Contracts returns the contract of every type of correction.
func Contracts() (map[runtime.CorrectionType]Contract, error) {
	out := map[runtime.CorrectionType]Contract{}
	for t, c := range runtime.CorrectionContracts() {
		contract := Contract{Invalidates: c.Invalidates}
		for _, verb := range c.Verbs {
			op, ok := blanks[verb]
			if !ok {
				return nil, fmt.Errorf("kcp: no blank of the operation %q a %s correction takes", verb, t)
			}
			fields, err := blank(reflect.TypeOf(op))
			if err != nil {
				return nil, err
			}
			contract.Ops = append(contract.Ops, runtime.LoggedOp{Verb: verb, Op: fields})
		}
		out[t] = contract
	}
	return out, nil
}

// blank returns the fields of a value of type t, every one of them, empty, as
// JSON: those left out when empty too, so that a person sees all there are.
func blank(t reflect.Type) (json.RawMessage, error) {
	if t.Implements(reflect.TypeFor[json.Marshaler]()) {
		return json.Marshal(reflect.Zero(t).Interface())
	}
	switch t.Kind() {
	case reflect.Struct:
		var b bytes.Buffer
		b.WriteByte('{')
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if b.Len() > 1 {
				b.WriteByte(',')
			}
			name, err := json.Marshal(f.Name)
			if err != nil {
				return nil, err
			}
			value, err := blank(f.Type)
			if err != nil {
				return nil, err
			}
			b.Write(name)
			b.WriteByte(':')
			b.Write(value)
		}
		b.WriteByte('}')
		return b.Bytes(), nil
	case reflect.Slice:
		return json.RawMessage("[]"), nil
	case reflect.Pointer:
		return json.RawMessage("null"), nil
	}
	return json.Marshal(reflect.Zero(t).Interface())
}
