package collaboration_test

import (
	"slices"
	"strings"
	"testing"

	"collaboration"
)

// TestEventsAreReadAsTheBusWritesThem: what a bus gives a subscriber reads
// back as the events it was written of, in order, whatever their text holds.
func TestEventsAreReadAsTheBusWritesThem(t *testing.T) {
	want := []collaboration.Event{
		{Topic: "changes", From: "classifier", Text: `[{"base": "3"}]` + "\nand a second line"},
		{Topic: `odd "topic"`, From: "relater", Text: ""},
		{Topic: "changes", From: "abstractor", Text: "ends with </event> on its line\n</event>"},
	}
	parts := make([]string, len(want))
	for i, e := range want {
		parts[i] = e.String()
	}
	if got := collaboration.Events(strings.Join(parts, "\n\n")); !slices.Equal(got, want) {
		t.Errorf("events %+v, want %+v", got, want)
	}
	if got := collaboration.Events("<idle>\nnothing\n</idle>"); len(got) != 0 {
		t.Errorf("events %+v in no event", got)
	}
}
