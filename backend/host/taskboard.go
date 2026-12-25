package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"entry/taskboard"
)

// The Task Board (entry/taskboard): people submit Harbor tasks and datasets,
// zipped, and see every task's state and score. The service gives the board
// no Evaluation yet: the Knowledge Runtime the Task Agents need does not have
// all it takes to run one outside the temporary test bed. Until it does, what
// is submitted is registered and stays so.

// errBoardUnavailable is wrapped by the error of using the board while it
// could not be opened.
var errBoardUnavailable = errors.New("the task board is unavailable")

// errNotZip is wrapped by the error of a submission not sent as
// application/zip, which a page elsewhere cannot send without the browser
// asking first.
var errNotZip = errors.New("a submission is sent as application/zip")

// errTooLarge is wrapped by the error of a submission larger than the board
// takes.
var errTooLarge = errors.New("a submission is too large")

// boardLimits are what the board takes: a zip of at most upload bytes,
// holding at most unzipped. The data a task lists with a url is downloaded,
// and counts toward neither.
type boardLimits struct {
	upload   int64
	unzipped taskboard.Limits
}

var defaultBoardLimits = boardLimits{upload: 256 << 20, unzipped: taskboard.Limits{Bytes: 1 << 30, Entries: 100_000}}

func (s *server) taskBoard() (*taskboard.Board, error) {
	if s.board == nil {
		return nil, fmt.Errorf("%w: %v", errBoardUnavailable, s.boardDown)
	}
	return s.board, nil
}

// boardView is what the board shows: whether tasks are handed over, and
// every submission.
type boardView struct {
	Evaluation  bool                   `json:"evaluation"` // whether the board hands tasks over to an Evaluation
	Submissions []taskboard.Submission `json:"submissions"`
}

func (s *server) listSubmissions(w http.ResponseWriter, _ *http.Request) error {
	b, err := s.taskBoard()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, boardView{Submissions: append([]taskboard.Submission{}, b.Submissions()...)})
}

func (s *server) getSubmission(w http.ResponseWriter, r *http.Request) error {
	b, err := s.taskBoard()
	if err != nil {
		return err
	}
	sub, ok := b.Submission(r.PathValue("id"))
	if !ok {
		return errNotFound
	}
	return writeJSON(w, http.StatusOK, sub)
}

// submit registers the zip in the request's body, as the query's by submits
// it, under its name if given.
func (s *server) submit(w http.ResponseWriter, r *http.Request) error {
	b, err := s.taskBoard()
	if err != nil {
		return err
	}
	if err := s.fromTrusted(r, "application/zip", errNotZip); err != nil {
		return err
	}
	upload, err := os.CreateTemp("", "fuwalls-submission-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(upload.Name())
	defer upload.Close()
	size, err := io.Copy(upload, http.MaxBytesReader(w, r.Body, s.boardLimits.upload))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return fmt.Errorf("%w: at most %d bytes", errTooLarge, s.boardLimits.upload)
		}
		return err
	}
	q := r.URL.Query()
	sub, err := b.SubmitZip(r.Context(), upload, size, q.Get("name"), q.Get("by"), s.boardLimits.unzipped)
	if errors.Is(err, taskboard.ErrRefused) {
		return fmt.Errorf("%w: %w", errInvalid, err)
	}
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, sub)
}
