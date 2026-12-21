package semantic

import (
	"fmt"
	"slices"
)

// SourceType is the type of a data source: what its fields are and how a
// place in it is told. The types below are known; any other is a type of its
// own, told the same way as a document.
type SourceType string

const (
	// Database: a table; a field is a column, a place a record's key.
	Database SourceType = "database"
	// Document: such as a PDF; a field is a part of it, a place a page and
	// a paragraph.
	Document SourceType = "document"
	// Spreadsheet: a field is a sheet's column, a place a cell.
	Spreadsheet SourceType = "spreadsheet"
	// API: a field is a response's field path, a place a request.
	API SourceType = "api"
	// Image: a field is what is shown, a place a region of the image.
	Image SourceType = "image"
	// Computation: a field is an output, a place the run and its inputs'
	// versions.
	Computation SourceType = "computation"
)

// Field names a field of the data a task package brings: its data source and
// itself, a column of a table or a part of a document.
type Field struct {
	Source string
	Name   string
}

// Validity is whether evidence still holds for what its source now is.
type Validity string

const (
	// Valid: it holds, as far as anyone knows.
	Valid Validity = "valid"
	// Pending: its source changed since it was read; it is to be verified
	// again.
	Pending Validity = "pending"
	// Inapplicable: verified again, it no longer holds for its source.
	Inapplicable Validity = "inapplicable"
)

// Access is whether the version of its source evidence was read from can
// still be read: a hash tells whether content matches, it does not bring the
// content back.
type Access string

const (
	Available   Access = "available"
	Unavailable Access = "unavailable"
)

// Evidence is an objective fact of where something is in a source: a field a
// candidate of the knowledge production layer rests on, the type of its
// source, where in it, the quote or the hash of what it says, and the version
// of the source it was read from, so that it can be traced and verified
// again. The version and, unless said, the place are the ones the work records
// for the field: they are not anyone's to give otherwise. Evidence does not
// say whether it supports or contradicts anything: its links do, so that one
// piece of evidence may support one node and contradict another. What it says
// never changes; its validity and the access to its source do as its source
// changes, and when it no longer holds at all it is invalidated, and stays.
type Evidence struct {
	ID     string
	Source Source
	// Field is the field the evidence is, and Type the type of its source.
	Field Field
	Type  SourceType
	// Location is where in the source: a record's key, a page and a
	// paragraph, a cell.
	Location      string `json:",omitempty"`
	Quote         string `json:",omitempty"`
	Hash          string `json:",omitempty"`
	SourceVersion string
	Validity      Validity
	Access        Access
	// SourceNow is the version its source was last said to be, once that is
	// not the version it was read from.
	SourceNow string `json:",omitempty"`
	// SourceChanges counts the changes of its source that touched it: each
	// asks for it to be verified again, so that a review made before one is
	// not taken.
	SourceChanges int `json:",omitempty"`
	lifecycle
}

// NewEvidence returns new evidence taken from a field a candidate rests on,
// of the type and the version of its source the work records. Knowledge
// Runtime looks the field up in the work. A source other than a database is
// told by place, so its evidence needs one.
func NewEvidence(id string, source Source, field Field, typ SourceType, location, quote, hash, sourceVersion string, at Stamp) (*Evidence, error) {
	if err := firstError(required("evidence's ID", id), required("evidence's data source", field.Source),
		required("evidence's field", field.Name), required("the type of evidence's source", string(typ)),
		required("the version of evidence's source", sourceVersion)); err != nil {
		return nil, err
	}
	switch {
	case source.Work == "" || source.Candidate == "":
		return nil, fmt.Errorf("%w: evidence's source names a work and a candidate", ErrInvalid)
	case quote == "" && hash == "":
		return nil, fmt.Errorf("%w: evidence quotes what it says or gives its hash", ErrInvalid)
	case typ != Database && location == "":
		return nil, fmt.Errorf("%w: evidence from a %s says where in it", ErrInvalid, typ)
	}
	return &Evidence{ID: id, Source: source, Field: field, Type: typ, Location: location, Quote: quote, Hash: hash,
		SourceVersion: sourceVersion, Validity: Valid, Access: Available, lifecycle: newLifecycle(at)}, nil
}

// SourceChanged takes in that the evidence's source is now of version, and
// whether the versions it was of before can still be read, against what the
// source was last said to be. Back at the version it was read from, the
// evidence holds, readable; at a version it was not last said to be, it is to
// be verified again; at the version it was last said to be, only whether the
// version it was read from can be read may change.
func (e *Evidence) SourceChanged(version string, historical bool) {
	if !e.Live() {
		return
	}
	access := Unavailable
	if historical {
		access = Available
	}
	switch {
	case version == e.SourceVersion:
		e.Validity, e.SourceNow, e.Access = Valid, "", Available
	case version != e.SourceNow:
		e.Validity, e.SourceNow, e.Access = Pending, version, access
	default:
		e.Access = access
	}
}

// Touch takes in that a change of its source touched it.
func (e *Evidence) Touch() {
	if e.Live() {
		e.SourceChanges++
	}
}

// Follow takes in that its source is now of version, whether the change
// touched the evidence or not: the version is the one it was last said to
// be, which a later change is told against, and whether the version the
// evidence was read from can be read follows: not if what it says is gone;
// if it is that version; otherwise, as historical says of older versions.
// Whether it holds, Follow leaves as it is.
func (e *Evidence) Follow(version string, historical, gone bool) {
	if !e.Live() {
		return
	}
	e.SourceNow = version
	if version == e.SourceVersion {
		e.SourceNow = ""
	}
	switch {
	case gone:
		e.Access = Unavailable
	case version == e.SourceVersion || historical:
		e.Access = Available
	default:
		e.Access = Unavailable
	}
}

// Corrected takes in that what the evidence says was corrected, or changed
// its shape, its source being now of version: it is to be verified again,
// however it was found before.
func (e *Evidence) Corrected(version string) {
	if !e.Live() {
		return
	}
	e.Validity, e.SourceNow = Pending, version
	if version == e.SourceVersion {
		e.SourceNow = ""
	}
}

// Lost takes in that what the evidence says can no longer be read where it
// was, its source being now of version: it is to be verified again, and
// cannot be from where it was read.
func (e *Evidence) Lost(version string) {
	if !e.Live() {
		return
	}
	e.Validity, e.Access = Pending, Unavailable
	if version != e.SourceVersion {
		e.SourceNow = version
	}
}

// Touched reports whether a change of its source, as change says with the
// fields and the places it names, touches the evidence: an update touches all
// of it, a correction the places, a restructuring the fields, and what is
// gone what it names, or all if it names nothing. Evidence that says no
// place, as an aggregate of a table does, is touched by any place.
func (e *Evidence) Touched(change SourceChange, fields, locations []string) bool {
	switch change {
	case "", Updated:
		return true
	case Corrected:
		return e.at(locations)
	case Restructured:
		return slices.Contains(fields, e.Field.Name)
	case Gone:
		return len(fields)+len(locations) == 0 || slices.Contains(fields, e.Field.Name) || e.at(locations)
	}
	return false
}

// at reports whether the evidence is at one of the places, or says no place
// while some are named.
func (e *Evidence) at(locations []string) bool {
	return len(locations) > 0 && (e.Location == "" || slices.Contains(locations, e.Location))
}

// Verifiable reports whether the evidence can be verified again: the version
// it was read from can still be read.
func (e *Evidence) Verifiable() bool { return e.Access == Available }

// Review records what verifying the evidence again found: that it holds, or
// no longer does. That it holds is found only by reading the version it was
// read from again; when that can no longer be read, the evidence cannot be
// verified again, which is said, and it stays pending. Reviewing it as it is
// changes nothing.
func (e *Evidence) Review(v Validity) error {
	switch {
	case !e.Live():
		return fmt.Errorf("%w: evidence %s is invalidated", ErrState, e.ID)
	case v != Valid && v != Inapplicable:
		return fmt.Errorf("%w: evidence is reviewed as valid or inapplicable, not %q", ErrInvalid, v)
	case v == e.Validity:
		return nil
	case e.Validity != Pending:
		return fmt.Errorf("%w: evidence %s is %s: only evidence to be verified again is reviewed", ErrState, e.ID, e.Validity)
	case v == Valid && !e.Verifiable():
		return fmt.Errorf("%w: evidence %s cannot be verified again: version %s of %s can no longer be read", ErrState, e.ID, e.SourceVersion, e.Field.Source)
	}
	e.Validity = v
	return nil
}

// Invalidate marks the evidence as no longer holding at all; it stays, and
// so do its links.
func (e *Evidence) Invalidate(inv Invalidation) error { return e.invalidate("evidence "+e.ID, inv) }

// DataSource is what Knowledge Runtime was last told of a data source: the
// version it is of, and whether the versions it was of before can still be
// read. Evidence recorded later from another version is to be verified again
// from the start.
type DataSource struct {
	ID         string
	Version    string
	Historical bool
	// AllGone, or the fields and the places in GoneFields and
	// GoneLocations, can no longer be read: evidence recorded later from
	// them cannot be verified again.
	AllGone       bool     `json:",omitempty"`
	GoneFields    []string `json:",omitempty"`
	GoneLocations []string `json:",omitempty"`
	// Amendments are, for each version of the source, the places corrected
	// and the fields restructured in it: evidence read from that version
	// there is to be verified again, recorded before or after, whatever
	// versions the source was of since.
	Amendments []Amendment `json:",omitempty"`
	// Changes are the changes taken in since the source was last of
	// another version, or said otherwise of its older versions, each once,
	// as identified: a change told again is nothing new, while the same
	// change after the source moved is.
	Changes []string `json:",omitempty"`
	Updated Stamp
}

// Told reports whether the change identified so was taken in already.
func (d *DataSource) Told(change string) bool { return slices.Contains(d.Changes, change) }

// Tell takes in the change identified so.
func (d *DataSource) Tell(change string, at Stamp) {
	if !d.Told(change) {
		d.Changes, d.Updated = append(d.Changes, change), at
	}
}

// NewDataSource returns what is told of a data source.
func NewDataSource(id, version string, historical bool, at Stamp) (*DataSource, error) {
	if err := firstError(required("a data source", id), required("the version of a data source", version)); err != nil {
		return nil, err
	}
	return &DataSource{ID: id, Version: version, Historical: historical, Updated: at}, nil
}

// Update takes in what is told of the data source now; told as it is, it
// changes nothing. A source that moved has taken in no change since.
func (d *DataSource) Update(version string, historical bool, at Stamp) error {
	if err := required("the version of a data source", version); err != nil {
		return err
	}
	if version != d.Version || historical != d.Historical {
		d.Version, d.Historical, d.Changes, d.Updated = version, historical, nil, at
	}
	return nil
}

// Amendment is what was changed in a version of a data source, the source
// keeping the version: the places corrected and the fields restructured.
type Amendment struct {
	Version   string
	Locations []string `json:",omitempty"`
	Fields    []string `json:",omitempty"`
}

// Amend takes in that the places in locations were corrected, and the fields
// in fields changed their shape, in the version the source is of.
func (d *DataSource) Amend(fields, locations []string, at Stamp) {
	i := slices.IndexFunc(d.Amendments, func(a Amendment) bool { return a.Version == d.Version })
	if i < 0 {
		d.Amendments, i = append(d.Amendments, Amendment{Version: d.Version}), len(d.Amendments)
	}
	a := &d.Amendments[i]
	for _, l := range locations {
		if !slices.Contains(a.Locations, l) {
			a.Locations, d.Updated = append(a.Locations, l), at
		}
	}
	for _, f := range fields {
		if !slices.Contains(a.Fields, f) {
			a.Fields, d.Updated = append(a.Fields, f), at
		}
	}
}

// Amended reports whether what the evidence says was changed in the version
// it was read from.
func (d *DataSource) Amended(e *Evidence) bool {
	return slices.ContainsFunc(d.Amendments, func(a Amendment) bool {
		return a.Version == e.SourceVersion && (slices.Contains(a.Fields, e.Field.Name) || e.at(a.Locations))
	})
}

// Settle brings the evidence, read from the source, to what is known of the
// source now: of its version, as historical says of older ones; what it says
// gone, it stays to be verified again and cannot be; corrected or of a
// changed shape where it was read, it stays to be verified again.
func (d *DataSource) Settle(e *Evidence) {
	e.SourceChanged(d.Version, d.Historical)
	switch {
	case d.Gone(e):
		e.Lost(d.Version)
	case d.Amended(e):
		e.Corrected(d.Version)
	}
}

// Lose takes in that what fields and locations name, or all of the source
// if they name nothing, can no longer be read; what was gone stays gone.
func (d *DataSource) Lose(fields, locations []string, at Stamp) {
	was := len(d.GoneFields) + len(d.GoneLocations)
	if len(fields)+len(locations) == 0 {
		if !d.AllGone {
			d.AllGone, d.Updated = true, at
		}
		return
	}
	for _, f := range fields {
		if !slices.Contains(d.GoneFields, f) {
			d.GoneFields = append(d.GoneFields, f)
		}
	}
	for _, l := range locations {
		if !slices.Contains(d.GoneLocations, l) {
			d.GoneLocations = append(d.GoneLocations, l)
		}
	}
	if len(d.GoneFields)+len(d.GoneLocations) != was {
		d.Updated = at
	}
}

// Gone reports whether what the evidence says, from the source, can no longer
// be read.
func (d *DataSource) Gone(e *Evidence) bool {
	return d.AllGone || slices.Contains(d.GoneFields, e.Field.Name) || e.at(d.GoneLocations)
}

// Stance is what evidence is to what it is linked to.
type Stance string

const (
	Supports    Stance = "supports"
	Contradicts Stance = "contradicts"
)

// Degree is how much evidence supports or contradicts what it is linked to.
type Degree string

const (
	Strong  Degree = "strong"
	Partial Degree = "partial"
	Weak    Degree = "weak"
)

// EvidenceLink is a piece of evidence linked to a node or a relation: whether
// it supports or contradicts it, and how much. Which semantic version of the
// object it was linked at, the Semantic Change Log tells. That a node rests on
// evidence does not make it hold: whether it does is its verification.
type EvidenceLink struct {
	ID       string
	Evidence string
	// Node or Relation is what the evidence is linked to: one of them.
	Node     string `json:",omitempty"`
	Relation string `json:",omitempty"`
	Stance   Stance
	Degree   Degree `json:",omitempty"`
	lifecycle
}

// NewEvidenceLink returns live evidence linked to node or to relation, one of
// them live.
func NewEvidenceLink(id string, e *Evidence, node *Node, relation *Relation, stance Stance, degree Degree, at Stamp) (*EvidenceLink, error) {
	if err := required("an evidence link's ID", id); err != nil {
		return nil, err
	}
	switch {
	case !slices.Contains([]Stance{Supports, Contradicts}, stance):
		return nil, fmt.Errorf("%w: evidence supports or contradicts, not %q", ErrInvalid, stance)
	case degree != "" && !slices.Contains([]Degree{Strong, Partial, Weak}, degree):
		return nil, fmt.Errorf("%w: a degree is strong, partial or weak, not %q", ErrInvalid, degree)
	case (node == nil) == (relation == nil):
		return nil, fmt.Errorf("%w: evidence is linked to a node or to a relation", ErrInvalid)
	case !e.Live():
		return nil, fmt.Errorf("%w: evidence %s is invalidated", ErrState, e.ID)
	case node != nil && !node.Live():
		return nil, fmt.Errorf("%w: node %s is %s", ErrState, node.ID, node.State)
	case relation != nil && !relation.Live():
		return nil, fmt.Errorf("%w: relation %s is invalidated", ErrState, relation.ID)
	}
	l := &EvidenceLink{ID: id, Evidence: e.ID, Stance: stance, Degree: degree, lifecycle: newLifecycle(at)}
	if node != nil {
		l.Node = node.ID
	} else {
		l.Relation = relation.ID
	}
	return l, nil
}

// Invalidate ends the link; it stays, for history.
func (l *EvidenceLink) Invalidate(inv Invalidation) error {
	return l.invalidate("evidence link "+l.ID, inv)
}
