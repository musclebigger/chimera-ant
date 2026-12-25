package evaluation_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"entry/taskboard"
	"entry/taskpack"
	"evaluation"
)

type answerer struct {
	answer string
	err    error
	got    taskboard.Handover
}

func (a *answerer) Answer(_ context.Context, h taskboard.Handover) (string, json.RawMessage, error) {
	a.got = h
	return a.answer, json.RawMessage(`{"remember":"` + a.answer + `"}`), a.err
}

type verifier struct {
	reward float64
	err    error
	calls  []string // dir, artifact, answer of each call
}

func (v *verifier) Verify(_ context.Context, dir, artifact, answer string) (float64, error) {
	v.calls = append(v.calls, dir, artifact, answer)
	return v.reward, v.err
}

type progress struct{ said []string }

func (p *progress) Running()               { p.said = append(p.said, "running") }
func (p *progress) Answered(answer string) { p.said = append(p.said, "answered "+answer) }

func handover(scored bool) taskboard.Handover {
	return taskboard.Handover{ID: "e-1", Dir: "/board/s/tasks/a", Package: taskpack.Package{Name: "fixture/a", Artifact: "/app/answer.txt", Scored: scored}, Memory: json.RawMessage(`"before"`)}
}

func TestAnAnswerIsScoredByTheTasksVerifier(t *testing.T) {
	a, v, p := &answerer{answer: "NL"}, &verifier{reward: 1}, &progress{}
	out, err := evaluation.Evaluation{Answerer: a, Verifier: v}.Evaluate(context.Background(), handover(true), p)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Scored || out.Reward != 1 || out.Answer != "NL" || string(out.Memory) != `{"remember":"NL"}` {
		t.Errorf("outcome %+v", out)
	}
	if want := []string{"/board/s/tasks/a", "/app/answer.txt", "NL"}; !slices.Equal(v.calls, want) {
		t.Errorf("verified %q, want %q", v.calls, want)
	}
	if want := []string{"running", "answered NL"}; !slices.Equal(p.said, want) {
		t.Errorf("progress %q, want %q", p.said, want)
	}
	if a.got.ID != "e-1" || string(a.got.Memory) != `"before"` {
		t.Errorf("the Task Agents were handed %+v", a.got)
	}
}

func TestABlindTaskIsNotScored(t *testing.T) {
	v := &verifier{reward: 1}
	out, err := evaluation.Evaluation{Answerer: &answerer{answer: "NL"}, Verifier: v}.Evaluate(context.Background(), handover(false), &progress{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Scored || out.Reward != 0 || out.Answer != "NL" || len(v.calls) != 0 {
		t.Errorf("outcome %+v, verifier called %q: a blind task is answered, not scored", out, v.calls)
	}
}

func TestAnEvaluationThatDoesNotEndWellSaysWhere(t *testing.T) {
	p := &progress{}
	_, err := evaluation.Evaluation{Answerer: &answerer{err: errors.New("no decision")}, Verifier: &verifier{}}.Evaluate(context.Background(), handover(true), p)
	if err == nil || !strings.Contains(err.Error(), "answering: no decision") {
		t.Errorf("answering failed: %v", err)
	}
	if want := []string{"running"}; !slices.Equal(p.said, want) {
		t.Errorf("progress %q, want %q: it never answered", p.said, want)
	}
	_, err = evaluation.Evaluation{Answerer: &answerer{answer: "NL"}}.Evaluate(context.Background(), handover(true), &progress{})
	if err == nil || !strings.Contains(err.Error(), "no verifier") {
		t.Errorf("scoring without a verifier: %v", err)
	}
	_, err = evaluation.Evaluation{Answerer: &answerer{answer: "NL"}, Verifier: &verifier{err: errors.New("docker is down")}}.Evaluate(context.Background(), handover(true), &progress{})
	if err == nil || !strings.Contains(err.Error(), "scoring: docker is down") {
		t.Errorf("scoring failed: %v", err)
	}
}
