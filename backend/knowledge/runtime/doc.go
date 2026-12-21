// Package runtime is Knowledge Runtime (blueprint object 9), the container of
// the semantic knowledge layer and the knowledge production layer.
//
// It has two ways in to write. WriteWork writes a Worker group's accepted
// work to the production layer. Submit submits a change request to the
// semantic layer: its operations are checked against who may perform each,
// the fields, what they refer to, the objects' states and the request's base
// version, and take effect all at once, as a new semantic version, or not at
// all; there is no other way to change the semantic layer. The Semantic
// Change Log keeps every request with what came of it, and the actual changes
// of each version, in the same transaction. Every committed version stays
// readable as it was, through At, without copying the layer; reads at one
// version give the same whatever is committed meanwhile. Trace and TraceAt
// follow a node back to the Workers' candidates and fields.
//
// Impact tells what a change would affect, along what depends on what; a
// change of a data source rechecks what rests on the evidence it touches, in
// the same transaction, for the Semantic Agents to verify again.
//
// A person's correction is a change request too, by one contract for every
// kind (Correct): checked and taking effect as any other, and recorded as a
// correction (Corrections). Rules people set for later judgment are read
// where they apply (Rules); one that keeps nodes apart is kept at commit.
//
// Facts counts, from the change log, what was asked and what came of it,
// what took effect and people's corrections, over a window of versions;
// Knowledge Runner keeps the records of its runs here too (#19).
//
// Still to come on these ways in: the changes waiting to be organized (#10).
//
// It depends on the semantic and production packages, and on its Store; the
// store in a SQLite database is in package sqlite.
package runtime
