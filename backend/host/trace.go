package main

import (
	"errors"
	"fmt"
	"net/http"

	"oversight/trace"
)

// Human Behavior Trace (#15): what people do on the control planes this
// service serves, Agent Behavior Trace and Knowledge Control Plane, is sent
// here as events, recorded without waiting on the store: an event that breaks
// the contract is refused, and one that cannot be kept is counted in the
// trace's health, never failing the one who sent it.

// traceCapacity is how many events may wait to be kept.
const traceCapacity = 1024

func (s *server) recordEvent(w http.ResponseWriter, r *http.Request) error {
	var e trace.Event
	if err := decode(w, r, &e); err != nil {
		return err
	}
	if err := s.trace.Record(e); err != nil {
		if errors.Is(err, trace.ErrInvalid) {
			return fmt.Errorf("%w: %w", errInvalid, err)
		}
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (s *server) listEvents(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	events, err := s.traceStore.Events(r.Context(), trace.Filter{Actor: q.Get("actor"), Run: q.Get("run"),
		Plane: trace.Plane(q.Get("plane")), Kind: trace.Kind(q.Get("kind")), Target: q.Get("target"), Result: q.Get("result")})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, append([]trace.Event{}, events...))
}

func (s *server) traceHealth(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, s.trace.Health())
}
