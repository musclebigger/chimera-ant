package main

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"collaboration"
)

// team returns a spec with the named instances, collaborating as c.
func team(c collaborationSpec, names ...string) spec {
	s := spec{Collaboration: c, Harnesses: map[string]harnessSpec{}}
	for _, n := range names {
		s.Harnesses[n] = harnessSpec{}
	}
	return s
}

func TestEveryTypeHasAValidTeam(t *testing.T) {
	valid := map[string]spec{
		"solo":       team(collaborationSpec{Type: "solo", Entry: "a"}, "a"),
		"supervisor": team(collaborationSpec{Type: "supervisor", Entry: "lead"}, "lead", "w1", "w2"),
		"hierarchy": team(collaborationSpec{Type: "hierarchy", Entry: "ceo",
			Parents: map[string]string{"cto": "ceo", "dev": "cto"}}, "ceo", "cto", "dev"),
		"swarm": team(collaborationSpec{Type: "swarm", Entry: "a",
			Links: map[string][]string{"a": {"b"}, "b": {"a"}}}, "a", "b"),
		"group_chat": team(collaborationSpec{Type: "group_chat", Entry: "host"}, "host", "x", "y"),
		"bus": team(collaborationSpec{Type: "bus", Entry: "lead", Topics: map[string]topicSpec{
			"tasks":   {Publishers: []string{"lead"}, Subscribers: []string{"w"}},
			"results": {Publishers: []string{"w"}, Subscribers: []string{"lead"}},
		}}, "lead", "w"),
		"custom": team(collaborationSpec{Type: "custom", Links: map[string][]string{"a": {"b"}}}, "a", "b"),
	}
	if !slices.Equal(slices.Sorted(maps.Keys(valid)), slices.Sorted(maps.Keys(collaborationTypes))) {
		t.Fatal("every type needs a valid team here")
	}
	for name, s := range valid {
		if p := s.Collaboration.problems(s); len(p) > 0 {
			t.Errorf("%s: %q", name, p)
		}
	}
}

func TestCollaborationProblems(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec spec
		want []string
	}{
		{"no type", team(collaborationSpec{}, "a"), []string{"collaboration.type: required"}},
		{"unknown type", team(collaborationSpec{Type: "mob"}, "a"), []string{`collaboration.type: unknown type "mob"`}},
		{"solo of two", team(collaborationSpec{Type: "solo", Entry: "a"}, "a", "b"), []string{"collaboration: solo takes only one instance"}},
		{"supervisor alone", team(collaborationSpec{Type: "supervisor", Entry: "a"}, "a"), []string{"collaboration: supervisor needs at least 2 instances"}},
		{"no entry", team(collaborationSpec{Type: "group_chat"}, "a", "b"), []string{"collaboration.entry: required"}},
		{"unknown entry", team(collaborationSpec{Type: "supervisor", Entry: "z"}, "a", "b"), []string{`collaboration.entry: unknown instance "z"`}},
		{
			"structure of another type",
			team(collaborationSpec{Type: "supervisor", Entry: "a", Parents: map[string]string{"b": "a"}, Links: map[string][]string{"a": {"b"}}}, "a", "b"),
			[]string{"collaboration.parents: supervisor has no parents", "collaboration.links: supervisor has no links"},
		},
		{
			"broken hierarchy",
			team(collaborationSpec{Type: "hierarchy", Entry: "a", Parents: map[string]string{
				"a": "b", "b": "c", "c": "b", "d": "d", "ghost": "a",
			}}, "a", "b", "c", "d", "e"),
			[]string{
				`collaboration.parents: the entry "a" is the root: it has no parent`,
				`collaboration.parents.b: the parents of "b" go round in a cycle`,
				`collaboration.parents.c: the parents of "c" go round in a cycle`,
				"collaboration.parents.d: an instance cannot be its own parent",
				`collaboration.parents: "e" has no parent`,
				`collaboration.parents: unknown instance "ghost"`,
			},
		},
		{
			"swarm with unreachable member",
			team(collaborationSpec{Type: "swarm", Entry: "a", Links: map[string][]string{"a": {"b", "a", "z"}}}, "a", "b", "c"),
			[]string{
				"collaboration.links.a: an instance cannot link to itself",
				`collaboration.links.a: unknown instance "z"`,
				`collaboration.links: "c" cannot be reached from the entry "a"`,
			},
		},
		{
			"broken bus",
			team(collaborationSpec{Type: "bus", Entry: "lead", Topics: map[string]topicSpec{
				"Bad":  {Publishers: []string{"w"}, Subscribers: []string{"lead"}},
				"echo": {Publishers: []string{"w"}, Subscribers: []string{"w"}},
				"void": {},
			}}, "lead", "w", "idle"),
			[]string{
				`collaboration.topics: "Bad" must consist of a-z, 0-9, _, . and -`,
				`collaboration.topics.echo: "w" publishes to it, but no one else reads it`,
				"collaboration.topics.void: needs a publisher",
				"collaboration.topics.void: needs a subscriber",
				`collaboration.topics: the entry "lead" publishes to no topic, so it cannot start any work`,
				`collaboration.topics: "idle" subscribes to no topic, so it never runs`,
			},
		},
	} {
		got := tc.spec.Collaboration.problems(tc.spec)
		for _, w := range tc.want {
			if !slices.Contains(got, w) {
				t.Errorf("%s: problems %q lack %q", tc.name, got, w)
			}
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s: problems %q, want exactly %q", tc.name, got, tc.want)
		}
	}
}

func TestContactsFollowFromTheType(t *testing.T) {
	names := []string{"lead", "b", "a"}
	for _, tc := range []struct {
		c    collaborationSpec
		want map[string][]string
	}{
		{collaborationSpec{Type: "solo", Entry: "lead"}, map[string][]string{}},
		{collaborationSpec{Type: "supervisor", Entry: "lead"}, map[string][]string{"lead": {"a", "b"}}},
		{collaborationSpec{Type: "group_chat", Entry: "lead"}, map[string][]string{"lead": {"a", "b"}}},
		{
			collaborationSpec{Type: "hierarchy", Entry: "lead", Parents: map[string]string{"b": "lead", "a": "b"}},
			map[string][]string{"lead": {"b"}, "b": {"a"}},
		},
		{collaborationSpec{Type: "swarm", Links: map[string][]string{"a": {"b"}}}, map[string][]string{"a": {"b"}}},
		{collaborationSpec{Type: "bus", Topics: map[string]topicSpec{"t": {Publishers: []string{"a"}}}}, map[string][]string{}},
	} {
		if got := tc.c.contacts(names); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: contacts %v, want %v", tc.c.Type, got, tc.want)
		}
	}
}

func TestTypesRunInStyles(t *testing.T) {
	for typ, want := range map[string]collaboration.Style{
		"solo": collaboration.Messages, "supervisor": collaboration.Messages, "hierarchy": collaboration.Messages,
		"custom": collaboration.Messages, "swarm": collaboration.Handoffs, "group_chat": collaboration.GroupChat,
		"bus": collaboration.Bus,
	} {
		if got, _ := (collaborationSpec{Type: typ}).style(); got != want {
			t.Errorf("%s runs in style %d, want %d", typ, got, want)
		}
	}
	bus := collaborationSpec{Type: "bus", Topics: map[string]topicSpec{"t": {Publishers: []string{"a"}, Subscribers: []string{"b"}}}}
	if _, topics := bus.style(); !slices.Equal(topics["t"].Publishers, []string{"a"}) || !slices.Equal(topics["t"].Subscribers, []string{"b"}) {
		t.Errorf("bus topics %+v", topics)
	}
}

func TestProblemsIncludeTheCollaboration(t *testing.T) {
	s := team(collaborationSpec{Type: "solo", Entry: "a"}, "a", "b")
	if p := problems(s, nil, nil, nil); !slices.ContainsFunc(p, func(p string) bool { return strings.HasPrefix(p, "collaboration:") }) {
		t.Fatalf("problems %q lack the collaboration's", p)
	}
}
