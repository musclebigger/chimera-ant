package collaboration

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseReply(t *testing.T) {
	for _, tc := range []struct {
		reply string
		want  ending
	}{
		{"  All done.\n", ending{kind: endDone, text: "All done."}},
		{"Notes first.\n<done>\nthe result\n</done>\ntrailing", ending{kind: endDone, text: "the result"}},
		{"<ask>Which file?</ask>", ending{kind: endAsk, text: "Which file?"}},
		{`<handoff to="reviewer">check it</handoff>`, ending{kind: endHandoff, to: "reviewer", text: "check it"}},
		{
			"Plan.\n<send to=\"writer\">draft it</send>\n<send  to=\"reviewer\" >\nwait for the draft\n</send>",
			ending{kind: endSend, messages: []message{{to: "writer", text: "draft it"}, {to: "reviewer", text: "wait for the draft"}}},
		},
		{`<next to="writer">your turn</next>`, ending{kind: endNext, to: "writer", text: "your turn"}},
		{`<publish topic="q" from="me">who?</publish>`, ending{kind: endPublish, messages: []message{{to: "q", text: "who?"}}}},
		{
			`<publish topic="drafts">v1</publish><publish topic="log">wrote v1</publish>`,
			ending{kind: endPublish, messages: []message{{to: "drafts", text: "v1"}, {to: "log", text: "wrote v1"}}},
		},
		// What is inside a tag is the agent's own, other tags included.
		{"<done>say <ask> to ask</done>", ending{kind: endDone, text: "say <ask> to ask"}},
		{"<done></done>", ending{kind: endDone, text: ""}},
	} {
		got, err := parseReply(tc.reply)
		if err != nil {
			t.Errorf("parseReply(%q): %v", tc.reply, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseReply(%q) = %+v, want %+v", tc.reply, got, tc.want)
		}
	}
}

func TestParseReplyRejectsUnclearEndings(t *testing.T) {
	for reply, why := range map[string]string{
		"<done>unclosed":                                      "not closed",
		`<send to="writer">unclosed</done>`:                   "not closed",
		`<send to="">x</send>`:                                "does not name",
		"<done>a</done><ask>b</ask>":                          "one <done>",
		"<ask>a</ask><ask>b</ask>":                            "one <done>",
		`<send to="a">x</send><done>y</done>`:                 "cannot be combined",
		`<send to="a">x</send><handoff to="b">y</handoff>`:    "cannot be combined",
		`<publish topic="t">x</publish><send to="a">y</send>`: "<publish> cannot be combined",
		`<publish topic="">x</publish>`:                       "does not name",
		`<next to="a">x</next><next to="b">y</next>`:          "one <done>",
		"<publish topic=q>x</publish>":                        "<publish topic=q> is not written as your instructions show",
		"done.\n</done>":                                      "</done> is not written",
		`<send to="a">x</send> and <handoff b>`:               "<handoff b> is not written",
	} {
		_, err := parseReply(reply)
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("parseReply(%q) = %v, want an error saying %q", reply, err, why)
		}
	}
}
