package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"factory"
	"runner"
)

// How a run goes: a test run is one collaboration on an assembled unit, whose
// events are kept in a log, both in memory and in a file, as they happen.

// eventsFile is the file a run's events are written to, one JSON object a
// line, in the run's directory.
const eventsFile = "events.jsonl"

// event is something that happened in a run: Task is the run's ID for an
// event of its collaboration, and a round's ID, with Agent the agent taking
// the round, for an event of the round.
type event struct {
	Task  string    `json:"task"`
	Agent string    `json:"agent,omitempty"`
	Kind  string    `json:"kind"`
	Data  string    `json:"data,omitempty"`
	Time  time.Time `json:"time"`
}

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
// each new one as it happens, then an "end" event once the log is closed.
func streamEvents(w http.ResponseWriter, r *http.Request, log *eventLog) error {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return errors.New("streaming is not supported")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	for next := 0; ; {
		events, closed, changed := log.since(next)
		for _, ev := range events {
			data, _ := json.Marshal(ev) // an event always marshals
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		next += len(events)
		if closed {
			fmt.Fprint(w, "event: end\ndata: {}\n\n")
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
	l := &eventLog{closed: true, changed: make(chan struct{})}
	close(l.changed)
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
		l.events = append(l.events, e)
	}
	return l, nil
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

// since returns the events from index i on, whether the log is closed, and a
// channel closed when the log next changes.
func (l *eventLog) since(i int) ([]event, bool, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events[min(i, len(l.events)):]), l.closed, l.changed
}
