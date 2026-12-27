package agenttrace

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestARecordIsReadThroughToItsEnd(t *testing.T) {
	rec := Read(strings.NewReader(`{"seq":1,"kind":"answer.started","time":"2026-01-01T00:00:00Z"}
{"seq":2,"space":"workers","collaboration":"c","round":"r","agent":"a","kind":"state.running","time":"2026-01-01T00:00:01Z"}
{"seq":3,"kind":"answer.ended","time":"2026-01-01T00:00:02Z"}
`))
	if !rec.Complete() || len(rec.Events) != 3 || rec.Events[1].Agent != "a" {
		t.Errorf("record %+v", rec)
	}
}

func TestARecordReadsWhatItSaysAndNoMore(t *testing.T) {
	ok := `{"seq":1,"kind":"answer.started","time":"2026-01-01T00:00:00Z"}` + "\n"
	end := `{"seq":2,"kind":"answer.ended","time":"2026-01-01T00:00:00Z"}`
	for _, c := range []struct {
		name, text, problem string
		events              int
		ended               bool
	}{
		{"empty", "", "", 0, false},
		{"not ended", ok, "", 1, false},
		{"ended, then more", ok + end + "\n" + strings.Replace(ok, `"seq":1`, `"seq":3`, 1), "", 3, false},
		{"cut short", ok + end, "line 2 is cut short", 1, false},
		{"cut mid-line", ok + `{"seq":2,"kin`, "line 2 is cut short", 1, false},
		{"broken line", ok + "garbage\n" + end + "\n", "line 2 is no event", 1, false},
		{"empty line", ok + "\n" + end + "\n", "line 2 is no event", 1, false},
		{"out of place", ok + strings.Replace(end, `"seq":2`, `"seq":5`, 1) + "\n", "line 2 holds event 5", 1, false},
		{"older, without places", `{"task":"t","kind":"answer.started","time":"2026-01-01T00:00:00Z"}` + "\n" + strings.Replace(end, `"seq":2,`, "", 1) + "\n", "", 2, true},
	} {
		rec := Read(strings.NewReader(c.text))
		if rec.Problem != c.problem || len(rec.Events) != c.events || rec.Ended != c.ended || rec.Complete() != (c.ended && c.problem == "") {
			t.Errorf("%s: %+v", c.name, rec)
		}
		for i, e := range rec.Events {
			if e.Seq != i+1 {
				t.Errorf("%s: event %d in place %d", c.name, i, e.Seq)
			}
		}
	}
}

// TestASummaryKeepsWhoseEachEventIs: agents of the same name in two
// collaborations, or two spaces, are apart; events that say no space are
// apart from those that do; facts of Task Agents are by task, not
// collaborations; an Evaluation's own events are left out.
func TestASummaryKeepsWhoseEachEventIs(t *testing.T) {
	fact := func(kind, task, worker, by string) Event {
		return Event{Space: "task-agents", Kind: FactPrefix + kind,
			Data: fmt.Sprintf(`{"round":1,"task":%q,"worker":%q,"collaboration":%q,"detail":"why"}`, task, worker, by)}
	}
	events := []Event{
		{Kind: AnswerStarted},
		{Space: "task-agents", Collaboration: "e-r1-decide-1", Round: "x1", Agent: "lead", Kind: "state.running"},
		fact("decided", "", "", "e-r1-decide-1"),
		fact("dispatched", "e-r1-t1", "", ""),
		{Space: "workers", Collaboration: "e-r1-t1-1", Round: "y1", Agent: "lead", Kind: "state.running"},
		{Space: "workers", Collaboration: "e-r1-t1-1", Kind: "a2a"},
		{Space: "workers", Collaboration: "e-r1-t1-2", Round: "y2", Agent: "lead", Kind: "state.running"},
		{Space: "workers", Collaboration: "e-r1-t1-1", Round: "y1", Agent: "lead", Kind: "state.succeeded"},
		fact("reported", "e-r1-t1", "worker-1", "e-r1-t1-1"),
		fact("returned", "e-r1-t1", "worker-1", "e-r1-review1-1"),
		fact("accepted", "e-r1-t1", "worker-1", "e-r1-review1-1"),
		{Space: "task-agents", Collaboration: "e-r1-decide-1", Round: "x1", Agent: "lead", Kind: "state.succeeded"},
		{Kind: "text", Round: "old"},
		{Kind: AnswerEnded},
	}
	for i := range events {
		events[i].Seq = i + 1
	}
	want := Summary{Spaces: []Space{
		{Space: "task-agents",
			Collaborations: []Collaboration{
				{ID: "e-r1-decide-1", First: 2, Last: 12, Rounds: []Round{{ID: "x1", Agent: "lead", State: "succeeded", First: 2, Last: 12}}},
			},
			Stages: []Stage{{Round: 1, Kind: "decided", Collaboration: "e-r1-decide-1", Detail: "why", Seq: 3}},
			Tasks: []Task{{Task: "e-r1-t1", Round: 1, Worker: "worker-1", Latest: "accepted",
				Collaborations: []string{"e-r1-t1-1", "e-r1-review1-1"}, First: 4, Last: 11}}},
		{Space: "workers", Collaborations: []Collaboration{
			{ID: "e-r1-t1-1", First: 5, Last: 8, Rounds: []Round{{ID: "y1", Agent: "lead", State: "succeeded", First: 5, Last: 8}}},
			{ID: "e-r1-t1-2", First: 7, Last: 7, Rounds: []Round{{ID: "y2", Agent: "lead", State: "running", First: 7, Last: 7}}},
		}},
		{Space: "", Collaborations: []Collaboration{{ID: "", First: 13, Last: 13, Rounds: []Round{{ID: "old", First: 13, Last: 13}}}}},
	}}
	if got := Summarize(events); !reflect.DeepEqual(got, want) {
		t.Errorf("summary\n%+v\nwant\n%+v", got, want)
	}
}
