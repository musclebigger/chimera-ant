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

// TestWhatReadsAsAnEvent: a line that starts as an event does, the last line
// too, which an event delivers followed by a line break; not one that only
// holds such text.
func TestWhatReadsAsAnEvent(t *testing.T) {
	for text, want := range map[string]bool{
		"x\n<event topic=\"t\" from=\"a\">\ny": true,
		"x\n<event topic=\"t\" from=\"a\">":    true,
		"x <event topic=\"t\" from=\"a\">":     false,
		`[{"base": "3"}]`:                      false,
	} {
		if got := collaboration.ReadsAsEvent(text); got != want {
			t.Errorf("ReadsAsEvent(%q) = %v, want %v", text, got, want)
		}
	}
}
