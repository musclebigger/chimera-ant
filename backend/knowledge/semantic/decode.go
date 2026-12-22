package semantic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Decoding operations as they are logged: by verb, and their fields as JSON.

// decoders decode an operation, by verb.
var decoders = map[string]func(json.RawMessage) (Op, error){
	"create domain":        decode[CreateDomain],
	"define concept":       decode[DefineConcept],
	"define relation type": decode[DefineRelationType],
	"revise concept":       decode[ReviseConcept],
	"reuse concept":        decode[ReuseConcept],
	"deprecate":            decode[Deprecate],
	"revise relation type": decode[ReviseRelationType],
	"add node":             decode[AddNode],
	"classify node":        decode[ClassifyNode],
	"verify node":          decode[VerifyNode],
	"merge nodes":          decode[MergeNodes],
	"unmerge node":         decode[UnmergeNode],
	"relate":               decode[Relate],
	"record evidence":      decode[RecordEvidence],
	"link evidence":        decode[LinkEvidence],
	"review evidence":      decode[ReviewEvidence],
	"update source":        decode[UpdateSource],
	"resolve recheck":      decode[ResolveRecheck],
	"create index":         decode[CreateIndex],
	"set index nodes":      decode[SetIndexNodes],
	"move index":           decode[MoveIndex],
	"scope index":          decode[ScopeIndex],
	"raise unresolved":     decode[RaiseUnresolved],
	"settle unresolved":    decode[SettleUnresolved],
	"set rule":             decode[SetRule],
	"revoke rule":          decode[RevokeRule],
	"invalidate":           decode[Invalidate],
}

func decode[T Op](data json.RawMessage) (Op, error) {
	var op T
	if trimmed := bytes.TrimSpace(data); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("an operation is a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&op); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more follows the operation")
	}
	return op, nil
}

// Decode returns the operation verb names, of the fields data holds, as an
// operation is logged; it fails with an error wrapping ErrInvalid for a verb
// no operation has, or fields that are not its, of another shape or of none.
func Decode(verb string, data json.RawMessage) (Op, error) {
	d, ok := decoders[verb]
	if !ok {
		return nil, fmt.Errorf("%w: no operation %q", ErrInvalid, verb)
	}
	op, err := d(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalid, verb, err)
	}
	return op, nil
}
