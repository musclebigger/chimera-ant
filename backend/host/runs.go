package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"factory"
	"oversight/agenttrace"
	"runner"
)

// How a run goes: a test run is one collaboration on an assembled unit, whose
// events are kept in a log, both in memory and in a file, as they happen.

// eventsFile is the file a run's events are written to, one JSON object a
// line, in the run's directory.
const eventsFile = "events.jsonl"

// event is something that happened in a run, or an Evaluation (see
// agenttrace.Event): a test run's Task is the run's ID for an event of its
// collaboration, and a round's ID, with Agent the agent taking the round, for
// an event of the round. Its log gives it its place, Seq, as it is added.
type event = agenttrace.Event

// collaborate runs the collaboration with the given ID on u, the input going
// to instance, and records what happens in log: "state.running" as the run's
// own first event, at started, the events of its collaboration and of its
// rounds, then "state.<the end state>" as its last. It returns the answer,
// the end state, when the run ended, and why it failed if it did.
func collaborate(ctx context.Context, u *factory.Unit, id, instance, input string, opts runner.Options, log *eventLog, started time.Time) (answer, state string, ended time.Time, err error) {
	log.add(event{Task: id, Kind: "state.running", Time: started})
	answer, err = runner.Collaborate(ctx, u, id, instance, input, opts, func(ev runner.Event) {
		task := id
		if ev.Round != "" {
			task = ev.Round
		}
		log.add(event{Task: task, Agent: ev.Agent, Kind: ev.Kind, Data: string(ev.Data), Time: ev.Time})
	})
	state, ended = endState(err), time.Now().UTC()
	log.add(event{Task: id, Kind: "state." + state, Time: ended})
	return answer, state, ended, err
}

// endState is the state a run ends in when its collaboration ends with err.
func endState(err error) string {
	switch {
	case err == nil:
		return "succeeded"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "failed"
	}
}

// runContext returns the context of a run within parent, which can be
// cancelled, and is done after timeout unless timeout is 0.
func runContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(parent, timeout)
	}
	return context.WithCancel(parent)
}

// streamEvents streams log as server-sent events: everything so far, then
// each new one as it happens, then an "end" event once the log is closed,
// its data {}. Each subscriber sees the log from the start, however it
// reconnects.
func streamEvents(w http.ResponseWriter, r *http.Request, log *eventLog) error {
	return streamLog(w, r, log, 0, false, nil)
}

// resumeEvents streams log as server-sent events, each with its place as its
// ID: those after the cursor the request gives (see eventsCursor), then each
// new one as it happens, then an "end" event once the log is closed, its data
// what end says then. A short log, closed with less than was streamed of it,
// takes a cursor past its end as at its end (see eventsCursor).
func resumeEvents(w http.ResponseWriter, r *http.Request, log *eventLog, short bool, end func() any) error {
	next, err := eventsCursor(r, log, short)
	if err != nil {
		return err
	}
	return streamLog(w, r, log, next, true, end)
}

// streamLog streams the events of log from index next on, each with its
// place as its ID if ids, then the end, its data what end says, {} if end is
// nil.
func streamLog(w http.ResponseWriter, r *http.Request, log *eventLog, next int, ids bool, end func() any) error {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return errors.New("streaming is not supported")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	// A comment, which subscribers skip: a proxy may hold the answer back until
	// its first byte, and a quiet stream would not seem open.
	fmt.Fprint(w, ": open\n")
	for {
		events, closed, changed := log.since(next)
		for _, ev := range events {
			data, _ := json.Marshal(ev) // an event always marshals
			if ids {
				fmt.Fprintf(w, "id: %d\n", ev.Seq)
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		next += len(events)
		if closed {
			var said any = struct{}{}
			if end != nil {
				said = end()
			}
			data, err := json.Marshal(said)
			if err != nil {
				return err
			}
			fmt.Fprintf(w, "event: end\ndata: %s\n\n", data)
		}
		flusher.Flush()
		if closed {
			return nil
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return nil
		}
	}
}

// eventsCursor is the place of the last event of log the request has seen:
// its Last-Event-ID, as a browser resumes a stream with, or else its query's
// after, 0 if neither. A place log has not reached is no cursor of it,
// unless log is short: closed with less than was streamed of it, as a
// record whose writing failed is read from its file. Such a cursor is at its
// end.
func eventsCursor(r *http.Request, log *eventLog, short bool) (int, error) {
	text := cmp.Or(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after"))
	if text == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: the cursor %q is no event's place", errInvalid, text)
	}
	events, closed, _ := log.since(0)
	if n > len(events) && closed && short {
		return len(events), nil
	}
	if n > len(events) {
		return 0, fmt.Errorf("%w: the cursor %d is past the %d events there are", errInvalid, n, len(events))
	}
	return n, nil
}

// eventLog keeps every event of a run, so a subscriber can join at any time
// and still see the run from the start. While the run goes on, each event is
// also appended to the run's events file as it comes.
type eventLog struct {
	mu      sync.Mutex
	events  []event
	file    *os.File // nil once closed
	err     error    // the first failure to write the file
	closed  bool
	changed chan struct{} // closed, and replaced, whenever the log changes
}

// newEventLog returns an empty log writing to a new file at path.
func newEventLog(path string) (*eventLog, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	return &eventLog{file: f, changed: make(chan struct{})}, nil
}

// loadEventLog returns the closed log of the events in the file at path; a
// missing file holds none.
func loadEventLog(path string) (*eventLog, error) {
	l := closedEventLog(nil)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var e event
		if err := dec.Decode(&e); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		// An event's place is its line's, whatever was written of it
		// (events written before they had places have none).
		e.Seq = len(l.events) + 1
		l.events = append(l.events, e)
	}
	return l, nil
}

// closedEventLog returns the closed log of events.
func closedEventLog(events []event) *eventLog {
	l := &eventLog{events: events, closed: true, changed: make(chan struct{})}
	close(l.changed)
	return l
}

// appendEventLog returns the open log of the events in the file at path,
// none if there is no file, writing those to come after them: for what goes
// on across runs, such as a conversation with the panel's assistant.
func appendEventLog(path string) (*eventLog, error) {
	l, err := loadEventLog(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	l.file, l.closed, l.changed = f, false, make(chan struct{})
	return l, nil
}

func (l *eventLog) add(e event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	e.Seq = len(l.events) + 1
	l.events = append(l.events, e)
	if l.err == nil {
		data, _ := json.Marshal(e) // an event always marshals
		_, l.err = l.file.Write(append(data, '\n'))
	}
	close(l.changed)
	l.changed = make(chan struct{})
}

// close ends the log, and returns the first failure to write its file.
func (l *eventLog) close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	close(l.changed)
	if err := l.file.Close(); l.err == nil {
		l.err = err
	}
	l.file = nil
	if l.err != nil {
		return fmt.Errorf("write the events: %w", l.err)
	}
	return nil
}

// written returns the first failure to write the log's file, nil if there
// was none so far.
func (l *eventLog) written() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// since returns the events from index i on, whether the log is closed, and a
// channel closed when the log next changes.
func (l *eventLog) since(i int) ([]event, bool, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events[min(i, len(l.events)):]), l.closed, l.changed
}
