package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"entry/taskboard"
	"oversight/agenttrace"
)

// Watching an Evaluation (oversight/agenttrace): people read what its agents
// did, as it happens and after, from its record, the events file the
// Evaluation writes. Watching only reads: it holds up, changes and writes
// nothing of the Evaluation's. Where the Evaluation stands is the Task
// Board's to say; the record says only what its agents did, and whether it
// was read through to the answering's end.

// evaluationsDir is where the Evaluations keep their data: of each
// submission, its knowledge database and its Evaluations' directories.
func (s *server) evaluationsDir() string { return filepath.Join(s.data, "evaluations") }

// The states of an Evaluation's record (recordView.State).
const (
	recordNone       = "none"       // there is none: not yet begun, or the answering began none
	recordLive       = "live"       // it is being written
	recordComplete   = "complete"   // it was read through to the answering's end
	recordIncomplete = "incomplete" // it was read, but not through to the answering's end: Problem says why
	recordUnreadable = "unreadable" // it could not be read: Problem says why
)

// evaluationView is what is seen of an Evaluation: the task it is of, where
// the Task Board says it stands, its record, and what the record holds.
type evaluationView struct {
	ID         string             `json:"id"`
	Submission string             `json:"submission"`
	Task       string             `json:"task"`
	State      taskboard.State    `json:"state"`
	Reason     string             `json:"reason,omitempty"`
	Record     recordView         `json:"record"`
	Summary    agenttrace.Summary `json:"summary"`
}

// recordView is how an Evaluation's record stands: its state, how many
// events it holds, and why it is not all there, if it is not.
type recordView struct {
	State   string `json:"state"`
	Events  int    `json:"events"`
	Problem string `json:"problem,omitempty"`
}

// getEvaluation shows the Evaluation with the path's ID.
func (s *server) getEvaluation(w http.ResponseWriter, r *http.Request) error {
	sub, task, err := s.evaluationTask(r.PathValue("id"))
	if err != nil {
		return err
	}
	view := evaluationView{ID: task.Evaluation, Submission: sub.ID, Task: task.Name, State: task.State, Reason: task.Reason}
	log, rec := s.record(sub.ID, task.Evaluation)
	view.Record = rec
	if log != nil {
		events, _, _ := log.since(0)
		view.Record.Events = len(events)
		view.Summary = agenttrace.Summarize(events)
	}
	if view.Summary.Spaces == nil {
		view.Summary.Spaces = []agenttrace.Space{}
	}
	return writeJSON(w, http.StatusOK, view)
}

// evaluationEvents streams the record of the Evaluation with the path's ID
// (see streamEvents), as it is written or as it was kept. An Evaluation
// handed over may not have begun its record yet: while the Task Board says
// it is not over, its record is waited for. The end of the stream says how
// the record stands then.
func (s *server) evaluationEvents(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	sub, task, err := s.evaluationTask(id)
	if err != nil {
		return err
	}
	log, rec := s.record(sub.ID, id)
	for log == nil && rec.State == recordNone && !task.State.Over() {
		select {
		case <-r.Context().Done():
			return nil
		case <-time.After(recordPoll):
		}
		if sub, task, err = s.evaluationTask(id); err != nil {
			return err
		}
		log, rec = s.record(sub.ID, id)
	}
	switch {
	case rec.State == recordUnreadable:
		return fmt.Errorf("the record of the Evaluation %s cannot be read: %s", id, rec.Problem)
	case log == nil:
		return fmt.Errorf("%w: the Evaluation %s has no record", errNotFound, id)
	}
	return resumeEvents(w, r, log, rec.State == recordIncomplete, func() any {
		if rec.State == recordLive {
			rec = liveRecordView(log)
		}
		return rec
	})
}

// recordPoll is how often a record not begun yet is looked for again.
const recordPoll = 50 * time.Millisecond

// evaluationTask finds the task the Task Board handed over to the Evaluation
// with id, and its submission: an Evaluation is watched only by the ID the
// board gave it, which names where its record is.
func (s *server) evaluationTask(id string) (taskboard.Submission, taskboard.Task, error) {
	b, err := s.taskBoard()
	if err != nil {
		return taskboard.Submission{}, taskboard.Task{}, err
	}
	if id != "" {
		for _, sub := range b.Submissions() {
			for _, t := range sub.Tasks {
				if t.Evaluation == id {
					return sub, t, nil
				}
			}
		}
	}
	return taskboard.Submission{}, taskboard.Task{}, fmt.Errorf("%w: no task was handed over to an Evaluation %q", errNotFound, id)
}

// beginRecord begins the record of the Evaluation with id, its file at
// path, which is watched as it is written until endRecord: the file is made
// and the log taken as live at once, as those watching see it.
func (s *server) beginRecord(id, path string) (*eventLog, error) {
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	log, err := newEventLog(path)
	if err != nil {
		return nil, err
	}
	if s.records == nil {
		s.records = map[string]*eventLog{}
	}
	s.records[id] = log
	return log, nil
}

// endRecord lets go of the record of the Evaluation with id, once its log is
// closed: it is read from its file after, which holds all the log did.
func (s *server) endRecord(id string) {
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	delete(s.records, id)
}

// record returns the log of the record of the Evaluation with id, of the
// submission sub, nil if there is none to read, and how the record stands:
// a record begun and not let go is its live log; else it is read from its
// file, opened as the records are looked at, so that it is there only once
// the record began.
func (s *server) record(sub, id string) (*eventLog, recordView) {
	s.recordsMu.Lock()
	log, live := s.records[id]
	var (
		data *os.File
		err  error
	)
	if !live {
		data, err = os.Open(filepath.Join(s.evaluationsDir(), sub, id, eventsFile))
	}
	s.recordsMu.Unlock()
	if live {
		return log, liveRecordView(log)
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, recordView{State: recordNone}
	case err != nil:
		return nil, recordView{State: recordUnreadable, Problem: err.Error()}
	}
	defer data.Close()
	rec := agenttrace.Read(data)
	view := recordView{State: recordComplete, Events: len(rec.Events), Problem: rec.Problem}
	if !rec.Complete() {
		view.State = recordIncomplete
		if view.Problem == "" {
			view.Problem = "the record does not say the answering ended"
		}
	}
	return closedEventLog(rec.Events), view
}

// liveRecordView is how the record log keeps stands: live while it is open;
// once closed, complete if it ends with the answering's end and all of it
// was written to its file, else incomplete.
func liveRecordView(log *eventLog) recordView {
	events, closed, _ := log.since(0)
	view := recordView{State: recordLive, Events: len(events)}
	if !closed {
		return view
	}
	view.State = recordComplete
	switch err := log.written(); {
	case err != nil:
		view.State, view.Problem = recordIncomplete, "the record was not all kept: "+err.Error()
	case !agenttrace.Ends(events):
		view.State, view.Problem = recordIncomplete, "the record does not say the answering ended"
	}
	return view
}
