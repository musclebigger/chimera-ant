// Package runtime is Knowledge Runtime (blueprint object 9), the container of
// the semantic knowledge layer and the knowledge production layer.
//
// It has two ways in to write. WriteWork writes a Worker group's accepted
// work to the production layer. Apply applies a batch of operations to the
// semantic layer, checked against who may perform each, the fields, what
// they refer to and the objects' states, all at once or not at all; there is
// no other way to change the semantic layer. Reading is by kind of object,
// and Trace follows a node back to the Workers' candidates and fields.
//
// Still to come on these ways in: change requests and their actual diff
// (#18), semantic versions read consistently (#11), the changes waiting to be
// organized (#10), corrections from Knowledge Control Plane (#13), and what a
// change affects (#14).
//
// It depends on the semantic and production packages, and on its Store; the
// store in a SQLite database is in package sqlite.
package runtime
