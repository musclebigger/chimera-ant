package semantic

// OntologyPackage is an ontology carried from one semantic layer to
// another: its domains and the concepts and relation types in use, at the
// version of the ontology it was taken at. It is a contract of its own,
// beside the Skills (#16) and the rules people's corrections set (#13), which
// carry theirs. A later run is given it to draft its ontology from: what it
// holds takes effect only as the Semantic Agents define it again, saying it
// came from the package, never copied in as it is.
type OntologyPackage struct {
	// Source names where it was taken from; Number is the version of the
	// ontology it was taken at.
	Source        string
	Number        int
	Domains       []PackagedDomain
	Concepts      []PackagedConcept
	RelationTypes []PackagedRelationType
}

// PackagedDomain is a domain as a package carries it.
type PackagedDomain struct {
	ID, Name, Description string
}

// PackagedConcept is a concept as a package carries it, at its version.
type PackagedConcept struct {
	ID, Domain string
	ConceptTerms
	Version int
}

// PackagedRelationType is a relation type as a package carries it, at its
// version. A deprecated one is carried when a concept carried says its
// members take part in it, so that what the concept allows is told whole.
type PackagedRelationType struct {
	ID, Name, Definition string
	Propagates           bool   `json:",omitempty"`
	Source               string `json:",omitempty"`
	Deprecated           bool   `json:",omitempty"`
	Version              int
}
