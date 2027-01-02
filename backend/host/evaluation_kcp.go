package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"entry/taskboard"
	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"oversight/kcp"
)

// Knowledge Control Plane over an Evaluation's semantic layer (#64): people
// see what Semantic Agents organize as the Evaluation goes on, and after. The
// layer is its submission's, which the submission's tasks share. Which
// database that is, the Task Board's record of the Evaluation alone says,
// never the request; it is opened to read for each request, so nothing here
// makes, migrates or writes one, and one missing is said to be, never
// another's shown instead. It takes no corrections, and has no assistant.

// layerReadLimit is how long a request may read an Evaluation's layer. What
// it reads holds off a commit of the Evaluation's meanwhile, which waits for
// 5 seconds (sqlite.Open's busy timeout) before it fails: reading ends first.
const layerReadLimit = 4 * time.Second

// The states of an Evaluation's semantic layer (layerView.Layer).
const (
	layerNone       = "none"       // no knowledge database is made yet
	layerEmpty      = "empty"      // there is one, and nothing was committed to its semantic layer yet
	layerReady      = "ready"      // it has a semantic version to look at
	layerUnreadable = "unreadable" // it could not be read: Problem says why
)

// layerView says whose semantic layer is looked at from an Evaluation, and
// how it stands. Version is the version the submission's layer is at now:
// other tasks of the submission move it on too, so it is not what this
// Evaluation's task led to. AnswerRead is the version the Evaluation's answer
// was decided on, runtime.InitialVersion if the layer was empty then, nil if
// no record says.
type layerView struct {
	Evaluation     string           `json:"evaluation"`
	Submission     string           `json:"submission"`
	SubmissionName string           `json:"submission_name"`
	Task           string           `json:"task"`
	State          taskboard.State  `json:"state"`
	Going          bool             `json:"going"` // whether a task of the submission is not over: the layer may move on
	Layer          string           `json:"layer"`
	Problem        string           `json:"problem,omitempty"`
	Version        runtime.Version  `json:"version"`
	AnswerRead     *runtime.Version `json:"answer_read"`
}

// getEvaluationLayer shows whose semantic layer the Evaluation with the
// path's ID has, and how it stands.
func (s *server) getEvaluationLayer(w http.ResponseWriter, r *http.Request) error {
	sub, task, err := s.evaluationTask(r.PathValue("id"))
	if err != nil {
		return err
	}
	view := layerView{Evaluation: task.Evaluation, Submission: sub.ID, SubmissionName: sub.Name, Task: task.Name, State: task.State,
		Going:      slices.ContainsFunc(sub.Tasks, func(t taskboard.Task) bool { return !t.State.Over() }),
		AnswerRead: s.answerRead(sub.ID, task.Evaluation)}
	ctx, cancel := context.WithTimeout(r.Context(), layerReadLimit)
	defer cancel()
	view.Layer, view.Version, err = s.layerOf(ctx, sub.ID)
	if err != nil {
		view.Layer, view.Problem = layerUnreadable, err.Error()
	}
	return writeJSON(w, http.StatusOK, view)
}

// layerOf says how the semantic layer of the submission sub stands, and the
// version it is at.
func (s *server) layerOf(ctx context.Context, sub string) (string, runtime.Version, error) {
	rt, err := s.openLayer(ctx, sub)
	if errors.Is(err, errNotFound) {
		return layerNone, runtime.InitialVersion, nil
	}
	if err != nil {
		return "", runtime.InitialVersion, err
	}
	defer rt.Close()
	var v runtime.Version
	err = rt.View(ctx, func(rd runtime.Reader) (err error) {
		v, err = rd.Version()
		return err
	})
	if err == nil && v == runtime.InitialVersion {
		return layerEmpty, v, nil
	}
	return layerReady, v, err
}

// openLayer opens the knowledge database of the submission sub, one the Task
// Board holds, to read alone. It wraps errNotFound if there is none yet.
func (s *server) openLayer(ctx context.Context, sub string) (*runtime.Runtime, error) {
	store, err := knowledgesql.OpenReadOnly(s.knowledgeOf(sub))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: the submission %s has no knowledge database yet", errNotFound, sub)
	}
	if err != nil {
		return nil, err
	}
	made, err := store.Made(ctx)
	if err == nil && !made {
		err = fmt.Errorf("%w: the knowledge database of the submission %s is not made yet", errNotFound, sub)
	}
	if err != nil {
		store.Close()
		return nil, err
	}
	return runtime.New(store), nil
}

// overEvaluation answers read over the semantic layer of the Evaluation with
// the path's ID.
func (s *server) overEvaluation(read panelRead) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		sub, _, err := s.evaluationTask(r.PathValue("id"))
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), layerReadLimit)
		defer cancel()
		rt, err := s.openLayer(ctx, sub.ID)
		if err == nil {
			defer rt.Close()
			err = read(kcp.New(rt), w, r.WithContext(ctx))
		}
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%w: reading took over %s, and was given up so as not to hold up the Evaluation", errKCPUnavailable, layerReadLimit)
		}
		return err
	}
}

// answerRead is the semantic version the answer of the Evaluation with id, of
// the submission sub, was decided on, as its result says; nil if there is no
// result, or it holds no answer or no version.
func (s *server) answerRead(sub, id string) *runtime.Version {
	data, err := os.ReadFile(filepath.Join(s.evaluationsDir(), sub, id, resultFile))
	if err != nil {
		return nil
	}
	var result struct {
		Answer  string
		Version *runtime.Version
	}
	if json.Unmarshal(data, &result) != nil || result.Answer == "" || result.Version == nil || *result.Version < runtime.InitialVersion {
		return nil
	}
	return result.Version
}
