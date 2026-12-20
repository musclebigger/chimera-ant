// Package runtime is Knowledge Runtime (blueprint object 9), the container of
// the semantic knowledge layer and the knowledge production layer.
//
//   - Commit: a change request a Semantic Agent submits is checked, takes
//     effect and yields its Diff and a new semantic version, atomically, or
//     not at all.
//   - Diff and ChangeRequest: what was asked and what actually changed, kept
//     for the next organization and for people to observe.
//   - Version: a snapshot of the semantic layer, read consistently.
//   - Read: what Semantic Agents organize by, and what Task Agents ask.
//   - Pending: the changes waiting to be organized, claimed in batches and
//     marked done only once their result is committed.
//   - Correction: a person's correction from Knowledge Control Plane.
//   - Trace: from a statement to the fields it rests on and back, and what a
//     change affects.
//   - Store: where all of it is kept.
//
// It depends on the semantic and production packages and on its store only.
package runtime
