package main

import (
	"errors"
	"fmt"
	"io"
	"mime"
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

// What the board takes: a zip of at most uploadLimit bytes, holding at most
// unzippedLimit. The data a task lists with a url is downloaded, and counts
// toward neither.
const (
	uploadLimit   = 256 << 20
	unzippedLimit = 1 << 30
)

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
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/zip" {
		return errNotZip
	}
	if origin := r.Header.Get("Origin"); origin != "" && !s.trusted(origin) {
		return fmt.Errorf("%w, not %s", errOtherOrigin, origin)
	}
	upload, err := os.CreateTemp("", "fuwalls-submission-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(upload.Name())
	defer upload.Close()
	size, err := io.Copy(upload, http.MaxBytesReader(w, r.Body, uploadLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return fmt.Errorf("%w: a submission is at most %d bytes", errInvalid, uploadLimit)
		}
		return err
	}
	q := r.URL.Query()
	sub, err := b.SubmitZip(r.Context(), upload, size, q.Get("name"), q.Get("by"), unzippedLimit)
	if errors.Is(err, taskboard.ErrRefused) {
		return fmt.Errorf("%w: %w", errInvalid, err)
	}
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, sub)
}
