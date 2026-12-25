// Package evaluation is the Evaluation a task from the Task Board is handed
// over to (blueprint relation 50): the Task Agents answer it, and the task's
// own verifier, if it has one, scores the answer. Scoring is the
// Evaluation's; the Task Board only shows the score.
package evaluation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"entry/taskboard"
)

// Answerer answers a task: the Task Agents, assembled for its task type.
type Answerer interface {
	// Answer answers the task handed over, and returns what to remember for
	// the next task of its submission, which h.Memory is for this one.
	Answer(ctx context.Context, h taskboard.Handover) (answer string, memory json.RawMessage, err error)
}

// Verifier scores an answer by the verifier of the task in dir, the answer
// delivered at the task's artifact, the path in the task's environment its
// verifier reads it at.
type Verifier interface {
	Verify(ctx context.Context, dir, artifact, answer string) (reward float64, err error)
}

// Evaluation answers a task and scores the answer; a task without a verifier
// is answered blind, and not scored.
type Evaluation struct {
	Answerer Answerer
	Verifier Verifier
}

var _ taskboard.Evaluation = Evaluation{}

// Evaluate answers the task handed over, telling p, and scores the answer if
// the task has a verifier.
func (e Evaluation) Evaluate(ctx context.Context, h taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
	p.Running()
	answer, memory, err := e.Answerer.Answer(ctx, h)
	if err != nil {
		return taskboard.Outcome{}, fmt.Errorf("evaluation: answering: %w", err)
	}
	p.Answered(answer)
	out := taskboard.Outcome{Answer: answer, Memory: memory}
	if !h.Package.Scored {
		return out, nil
	}
	if e.Verifier == nil {
		return taskboard.Outcome{}, errors.New("evaluation: scoring: no verifier to score with")
	}
	if out.Reward, err = e.Verifier.Verify(ctx, h.Dir, h.Package.Artifact, answer); err != nil {
		return taskboard.Outcome{}, fmt.Errorf("evaluation: scoring: %w", err)
	}
	out.Scored = true
	return out, nil
}
