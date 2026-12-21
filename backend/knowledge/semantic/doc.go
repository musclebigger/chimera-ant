// Package semantic is the semantic knowledge layer (blueprint object 42): the
// six kinds of objects the semantic space is made of, what each allows, and
// the deterministic checks on them. The system schema holds no business: no
// entity type, no attribute and no relation type of any domain is preset;
// the ontology the Semantic Agents define says them.
//
//   - Domain: a space of knowledge its concepts, nodes and indexes belong to.
//   - Ontology: the concepts of each domain and the relation types, which
//     the Semantic Agents draft and which take effect with no one to approve
//     them; a concept has a stable ID, a name and aliases, a definition and
//     scope, its members' attributes and relation types, and a source. Each
//     is at a version, revised to the next or deprecated, never overwritten;
//     an ontology package carries them to a later run to draft from.
//   - Index: the state of organization of part of a domain, never full text,
//     in trees: its one parent or none, its scope and the concepts it covers,
//     the nodes it organizes, which other indexes may organize too, and what
//     it leaves unresolved, each item an object of its own.
//   - Node: a fact, an entity, a claim or a synthesis, organized out of the
//     Workers' candidates, which it traces back to; unclassified, classified,
//     merged into its canonical node, or invalidated; unverified until the
//     Semantic Agents verify it, whatever evidence it has.
//   - Relation: between two nodes, of a type the ontology defines, across
//     domains too.
//   - Evidence: an objective fact of where something is in a source: a field
//     of a candidate, the type of its source, where in it, the quote or the
//     hash, and the source's version. Its links say what it supports or
//     contradicts, and how much; its validity and the access to the version
//     it was read from follow its source.
//
// There is no generic create, read, update and delete: each kind has its own
// operations (Op), each allowed to some callers (Role) only, and objects are
// invalidated, never deleted. Every other package of the domain uses these
// types; this one uses none of them.
package semantic
