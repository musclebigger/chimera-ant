package main

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"collaboration"
)

// collaborationSpec is how an assembly's instances work together: a type,
// and the structure the type is built from. The structure is all there is to
// it: whom each instance may contact follows from it, and it runs in one of
// the styles of the collaboration component (see collaborationTypes).
type collaborationSpec struct {
	Type string `json:"type"`
	// Entry is the instance the user's input goes to: the only instance of
	// solo, the lead of supervisor, the root of hierarchy, the moderator of
	// group_chat, the start of swarm and bus. Optional for custom, where a
	// test run may start anywhere.
	Entry string `json:"entry,omitempty"`
	// Parents, for hierarchy: every instance's superior, but the root's.
	Parents map[string]string `json:"parents,omitempty"`
	// Links, for swarm and custom: whom each instance may hand its task over
	// to (swarm), or contact (custom).
	Links map[string][]string `json:"links,omitempty"`
	// Topics, for bus, by name.
	Topics map[string]topicSpec `json:"topics,omitempty"`
}

type topicSpec struct {
	Publishers  []string `json:"publishers"`
	Subscribers []string `json:"subscribers"`
}

// collaborationType is what a type of collaboration is made of.
type collaborationType struct {
	style collaboration.Style
	// entryOptional: the type works without an entry.
	entryOptional bool
	// parents, links and topics: the structure fields the type uses.
	parents, links, topics bool
	// min is the fewest instances it takes; single: exactly one.
	min    int
	single bool
}

// collaborationTypes are the types of collaboration, by name.
var collaborationTypes = map[string]collaborationType{
	"solo":       {style: collaboration.Messages, min: 1, single: true},
	"supervisor": {style: collaboration.Messages, min: 2},
	"hierarchy":  {style: collaboration.Messages, parents: true, min: 2},
	"swarm":      {style: collaboration.Handoffs, links: true, min: 2},
	"group_chat": {style: collaboration.GroupChat, min: 2},
	"bus":        {style: collaboration.Bus, topics: true, min: 2},
	"custom":     {style: collaboration.Messages, entryOptional: true, links: true, min: 1},
}

// topicName is what a topic may be called.
var topicName = regexp.MustCompile(`^[a-z0-9_.-]+$`)

// contacts returns whom each instance may contact. c must be valid for names.
func (c collaborationSpec) contacts(names []string) map[string][]string {
	out := map[string][]string{}
	switch c.Type {
	case "supervisor", "group_chat":
		out[c.Entry] = slices.DeleteFunc(slices.Sorted(slices.Values(names)), func(n string) bool { return n == c.Entry })
	case "hierarchy":
		for _, child := range slices.Sorted(maps.Keys(c.Parents)) {
			parent := c.Parents[child]
			out[parent] = append(out[parent], child)
		}
	case "swarm", "custom":
		for from, to := range c.Links {
			out[from] = slices.Clone(to)
		}
	}
	return out
}

// style returns the style c runs in, with its topics, if any. c must be
// valid.
func (c collaborationSpec) style() (collaboration.Style, map[string]collaboration.Topic) {
	var topics map[string]collaboration.Topic
	if len(c.Topics) > 0 {
		topics = map[string]collaboration.Topic{}
		for name, t := range c.Topics {
			topics[name] = collaboration.Topic{Publishers: t.Publishers, Subscribers: t.Subscribers}
		}
	}
	return collaborationTypes[c.Type].style, topics
}

// problems lists what keeps c from being a valid collaboration of the
// instances in s.
func (c collaborationSpec) problems(s spec) []string {
	var out []string
	add := func(where, format string, args ...any) {
		out = append(out, "collaboration"+where+": "+fmt.Sprintf(format, args...))
	}
	known := func(where, name string) bool {
		if _, ok := s.Harnesses[name]; !ok {
			add(where, "unknown instance %q", name)
			return false
		}
		return true
	}
	ct, ok := collaborationTypes[c.Type]
	switch {
	case c.Type == "":
		add(".type", "required")
		return out
	case !ok:
		add(".type", "unknown type %q", c.Type)
		return out
	}
	switch n := len(s.Harnesses); {
	case n < ct.min:
		add("", "%s needs at least %d instances", c.Type, ct.min)
	case ct.single && n > 1:
		add("", "%s takes only one instance", c.Type)
	}
	switch {
	case c.Entry == "" && !ct.entryOptional:
		add(".entry", "required")
	case c.Entry != "":
		known(".entry", c.Entry)
	}
	if !ct.parents && len(c.Parents) > 0 {
		add(".parents", "%s has no parents", c.Type)
	}
	if !ct.links && len(c.Links) > 0 {
		add(".links", "%s has no links", c.Type)
	}
	if !ct.topics && len(c.Topics) > 0 {
		add(".topics", "%s has no topics", c.Type)
	}
	if ct.parents {
		c.hierarchyProblems(s, add, known)
	}
	if ct.links {
		for _, from := range slices.Sorted(maps.Keys(c.Links)) {
			known(".links", from)
			for _, to := range c.Links[from] {
				if known(".links."+from, to) && to == from {
					add(".links."+from, "an instance cannot link to itself")
				}
			}
		}
		if c.Type == "swarm" && c.Entry != "" {
			reached := reach(c.Entry, c.Links)
			for _, name := range slices.Sorted(maps.Keys(s.Harnesses)) {
				if !reached[name] {
					add(".links", "%q cannot be reached from the entry %q", name, c.Entry)
				}
			}
		}
	}
	if ct.topics {
		c.busProblems(s, add, known)
	}
	return out
}

// hierarchyProblems reports through add what keeps the parents from making
// one tree rooted at the entry; known reports an unknown instance.
func (c collaborationSpec) hierarchyProblems(s spec, add func(string, string, ...any), known func(string, string) bool) {
	if _, ok := c.Parents[c.Entry]; ok && c.Entry != "" {
		add(".parents", "the entry %q is the root: it has no parent", c.Entry)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Harnesses)) {
		parent, ok := c.Parents[name]
		switch {
		case name == c.Entry:
		case !ok:
			add(".parents", "%q has no parent", name)
		case parent == name:
			add(".parents."+name, "an instance cannot be its own parent")
		case known(".parents."+name, parent) && !reachesRoot(name, c.Parents, len(s.Harnesses)):
			add(".parents."+name, "the parents of %q go round in a cycle", name)
		}
	}
	for _, child := range slices.Sorted(maps.Keys(c.Parents)) {
		if _, ok := s.Harnesses[child]; !ok {
			add(".parents", "unknown instance %q", child)
		}
	}
}

// busProblems reports through add what is wrong with the topics of a bus;
// known reports an unknown instance.
func (c collaborationSpec) busProblems(s spec, add func(string, string, ...any), known func(string, string) bool) {
	if len(c.Topics) == 0 {
		add(".topics", "a bus needs at least one topic")
	}
	publishes, subscribes := map[string]bool{}, map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(c.Topics)) {
		t, at := c.Topics[name], ".topics."+name
		if !topicName.MatchString(name) {
			add(".topics", "%q must consist of a-z, 0-9, _, . and -", name)
		}
		if len(t.Publishers) == 0 {
			add(at, "needs a publisher")
		}
		if len(t.Subscribers) == 0 {
			add(at, "needs a subscriber")
		}
		for _, p := range t.Publishers {
			if known(at+".publishers", p) {
				publishes[p] = true
				if slices.Equal(t.Subscribers, []string{p}) {
					add(at, "%q publishes to it, but no one else reads it", p)
				}
			}
		}
		for _, sub := range t.Subscribers {
			if known(at+".subscribers", sub) {
				subscribes[sub] = true
			}
		}
	}
	if c.Entry != "" && !publishes[c.Entry] {
		add(".topics", "the entry %q publishes to no topic, so it cannot start any work", c.Entry)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Harnesses)) {
		if name != c.Entry && !subscribes[name] {
			add(".topics", "%q subscribes to no topic, so it never runs", name)
		}
	}
}

// reach returns the instances reachable from start along links, start
// included.
func reach(start string, links map[string][]string) map[string]bool {
	reached := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, to := range links[next] {
			if !reached[to] {
				reached[to] = true
				queue = append(queue, to)
			}
		}
	}
	return reached
}

// reachesRoot reports whether following parents from name ends at an
// instance without a parent within n steps, n being the number of instances.
func reachesRoot(name string, parents map[string]string, n int) bool {
	for range n {
		parent, ok := parents[name]
		if !ok {
			return true
		}
		name = parent
	}
	return false
}
