package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"entry/taskboard"
	"evaluation"
)

// The Task Board (entry/taskboard): people submit Harbor tasks and datasets,
// zipped, and see every task's state and score. The board hands each task
// over to the Evaluation (see evaluate.go) when the service is started with
// one; without one, what is submitted is registered and stays so.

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

// handOver hands the board's tasks over, in turn, to e, until ctx is done;
// it hands over nothing if e is nil.
func (s *server) handOver(ctx context.Context, e *evaluation.Evaluation) error {
	if e == nil {
		return nil
	}
	b, err := s.taskBoard()
	if err != nil {
		return err
	}
	s.handing = make(chan struct{})
	go func() {
		defer close(s.handing)
		if err := b.Run(ctx, *e); ctx.Err() == nil {
			log.Printf("the task board stopped handing tasks over: %v", err)
		}
	}()
	return nil
}

// handedOver waits until the board stops handing its tasks over, or ctx is
// done, saying so.
func (s *server) handedOver(ctx context.Context) error {
	if s.handing == nil {
		return nil
	}
	select {
	case <-s.handing:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the task board still hands a task over: %w", context.Cause(ctx))
	}
}

// handingOver reports whether the board hands its tasks over now: it was
// started with an Evaluation, and has not stopped.
func (s *server) handingOver() bool {
	if s.handing == nil {
		return false
	}
	select {
	case <-s.handing:
		return false
	default:
		return true
	}
}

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
	return writeJSON(w, http.StatusOK, boardView{Evaluation: s.handingOver(), Submissions: append([]taskboard.Submission{}, b.Submissions()...)})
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
