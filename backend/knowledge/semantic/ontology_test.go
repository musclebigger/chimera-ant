package semantic

import (
	"slices"
	"testing"
)

// TestAConceptSaysTheRelationTypesItWasGiven: what a concept says its
// members take part in is the relation types it was given, whatever its
// terms say.
func TestAConceptSaysTheRelationTypesItWasGiven(t *testing.T) {
	d, _ := NewDomain("D", "payments", "", Stamp{})
	about, _ := NewRelationType("RT-about", "about", "x", false, "", Stamp{})
	c, err := NewConcept("C", d, ConceptTerms{Name: "c", Definition: "x", Relations: []string{"RT-none"}}, []*RelationType{about}, Stamp{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Relations, []string{"RT-about"}) {
		t.Errorf("relations %v", c.Relations)
	}
}
