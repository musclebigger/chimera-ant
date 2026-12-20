// Package semantic is the semantic knowledge layer (blueprint object 42): the
// six kinds of objects the semantic space is made of, and the deterministic
// checks on them.
//
//   - Domain: a semantic domain.
//   - Ontology and Concept: the concepts in effect, by version; a concept is
//     drafted, takes effect, and may be superseded.
//   - Index: the state of organization only, never full text: child indexes
//     and node references, semantic scope, concepts covered, unresolved
//     items, statistics.
//   - Node: Fact, Entity, Claim and Synthesis; Canonical, the single identity
//     of one real entity, keeping the original nodes, aliases and evidence,
//     and undoable.
//   - Relation: supports, contradicts, depends_on, governed_by, equivalent_to
//     and so on, across domains too.
//   - Evidence: where a statement comes from, down to a field of the
//     knowledge production layer: source, location, quote or hash, and the
//     source's version, so that it can be traced and verified again.
//   - Unresolved: what could not be settled, open until resolved or deferred.
//
// Every other package of the domain uses these types; this one uses none.
package semantic
