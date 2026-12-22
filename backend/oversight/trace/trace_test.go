package trace_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"oversight/trace"
)

var at = time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)

// corrected is a person's correction of a merge, on Knowledge Control Plane,
// after looking into the diff and the evidence.
func corrected(id string) trace.Event {
	return trace.Event{ID: id, Actor: "person-1", Run: "run-1", Plane: trace.KCP, Kind: trace.Corrected,
		Target:  trace.Ref{Kind: "node", ID: "N2", Version: 7},
		Context: []trace.Ref{{Kind: "diff", ID: "CR-5"}, {Kind: "evidence", ID: "E2"}},
		Reason:  trace.Said("two firms of one name"), Result: &trace.Ref{Kind: "correction", ID: "CR-9"}, At: at}
}

// TestTheContractTellsWhatWasDone: an event says who did what where, to
// which object, and the formal record a correction made; looking makes none,
// and says nothing of whether what was looked at is right; a reason not
// given is unknown, never made up.
func TestTheContractTellsWhatWasDone(t *testing.T) {
	if err := corrected("ev-1").Check(); err != nil {
		t.Fatal(err)
	}
	observed := trace.Event{ID: "ev-2", Actor: "person-1", Plane: trace.AgentTrace, Kind: trace.Observed,
		Target: trace.Ref{Kind: "trace", ID: "T-1"}, Reason: trace.Unknown, At: at}
	if err := observed.Check(); err != nil || observed.Kind.Feedback() {
		t.Errorf("observing: %v, feedback %v", err, observed.Kind.Feedback())
	}
	for _, k := range []trace.Kind{trace.Corrected, trace.RuleAdded, trace.Revoked} {
		if !k.Feedback() {
			t.Errorf("%s is no feedback", k)
		}
	}
	for name, change := range map[string]func(*trace.Event){
		"no actor":                 func(e *trace.Event) { e.Actor = "" },
		"no plane":                 func(e *trace.Event) { e.Plane = "slack" },
		"no kind":                  func(e *trace.Event) { e.Kind = "liked" },
		"no target":                func(e *trace.Event) { e.Target = trace.Ref{Kind: "node"} },
		"context unnamed":          func(e *trace.Event) { e.Context = append(e.Context, trace.Ref{ID: "x"}) },
		"a reason stated, empty":   func(e *trace.Event) { e.Reason = trace.Reason{Stated: true} },
		"a reason unknown, said":   func(e *trace.Event) { e.Reason = trace.Reason{Text: "guessed"} },
		"a correction, no record":  func(e *trace.Event) { e.Result = nil },
		"an observation, a record": func(e *trace.Event) { e.Kind = trace.Observed },
		"not when":                 func(e *trace.Event) { e.At = time.Time{} },
	} {
		e := corrected("ev-x")
		change(&e)
		if err := e.Check(); !errors.Is(err, trace.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// memory is a store in memory that fails while failing is set, and waits
// while gate is held.
type memory struct {
	mu      sync.Mutex
	events  []trace.Event
	failing bool
	gate    sync.Mutex
}

func (m *memory) Add(_ context.Context, e trace.Event) (bool, error) {
	m.gate.Lock()
	defer m.gate.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failing {
		return false, errors.New("disk full")
	}
	if slices.ContainsFunc(m.events, func(k trace.Event) bool { return k.ID == e.ID }) {
		return false, nil
	}
	m.events = append(m.events, e)
	return true, nil
}

func (m *memory) Events(_ context.Context, f trace.Filter) ([]trace.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []trace.Event
	for _, e := range m.events {
		if f.Result == "" || (e.Result != nil && e.Result.ID == f.Result) {
			out = append(out, e)
		}
	}
	return out, nil
}

func closed(t *testing.T, r *trace.Recorder) trace.Health {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.Close(ctx); err != nil {
		t.Fatal(err)
	}
	return r.Health()
}

// TestRecordingKeepsEachEventOnce: an event recorded twice is kept once.
func TestRecordingKeepsEachEventOnce(t *testing.T) {
	m := &memory{}
	r := trace.NewRecorder(m, 8)
	for _, id := range []string{"ev-1", "ev-1", "ev-2"} {
		if err := r.Record(corrected(id)); err != nil {
			t.Fatal(err)
		}
	}
	if h := closed(t, r); h.Kept != 2 || h.Duplicates != 1 || len(h.Losses) != 0 {
		t.Errorf("health %+v", h)
	}
	if err := r.Record(trace.Event{}); !errors.Is(err, trace.ErrInvalid) {
		t.Errorf("an event breaking the contract: %v", err)
	}
}

// TestALossIsSeenAndFoundAgain: a store that fails, or one that holds the
// recorder up until no room is left, never fails or holds up the one who
// records; every event lost is counted and listed, and the formal records it
// would have named are found against the store.
func TestALossIsSeenAndFoundAgain(t *testing.T) {
	m := &memory{failing: true}
	r := trace.NewRecorder(m, 1)
	if err := r.Record(corrected("ev-1")); err != nil {
		t.Fatal(err)
	}
	if h := closed(t, r); h.Failed != 1 || len(h.Losses) != 1 || h.Losses[0].Event != "ev-1" {
		t.Errorf("health with the store failing %+v", h)
	}
	if err := r.Record(corrected("ev-late")); err != nil {
		t.Fatal(err)
	}
	if h := r.Health(); h.Dropped != 1 {
		t.Errorf("an event after the recorder stopped: %+v", h)
	}

	m = &memory{}
	m.gate.Lock()
	r = trace.NewRecorder(m, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 5 {
			ev := corrected("ev-" + string(rune('a'+i)))
			ev.Result = &trace.Ref{Kind: "correction", ID: "CR-" + string(rune('a'+i))}
			if err := r.Record(ev); err != nil {
				t.Error(err)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("recording waited on the store")
	}
	m.gate.Unlock()
	h := closed(t, r)
	if h.Kept+h.Dropped != 5 || h.Dropped < 3 || len(h.Losses) != h.Dropped {
		t.Errorf("health with the store held up %+v", h)
	}
	var results []trace.Ref
	for i := range 5 {
		results = append(results, trace.Ref{Kind: "correction", ID: "CR-" + string(rune('a'+i))})
	}
	missing, err := trace.Unrecorded(context.Background(), m, results)
	if err != nil || len(missing) != h.Dropped {
		t.Errorf("unrecorded %v, %v; %d dropped", missing, err, h.Dropped)
	}
}

// TestAnEventIsKeptAsRecorded: what the one who recorded an event does with
// its context and result after changes nothing of what is kept.
func TestAnEventIsKeptAsRecorded(t *testing.T) {
	m := &memory{}
	m.gate.Lock()
	r := trace.NewRecorder(m, 1)
	e := corrected("ev-1")
	if err := r.Record(e); err != nil {
		t.Fatal(err)
	}
	e.Context[0].ID, e.Result.ID = "changed", "changed"
	m.gate.Unlock()
	closed(t, r)
	kept, _ := m.Events(context.Background(), trace.Filter{})
	if len(kept) != 1 || kept[0].Context[0].ID != "CR-5" || kept[0].Result.ID != "CR-9" {
		t.Errorf("kept %+v", kept)
	}
}

// TestAResultIsFoundAgainAtItsVersion: a formal record at a version no event
// names as made is unrecorded, though one names it at another.
func TestAResultIsFoundAgainAtItsVersion(t *testing.T) {
	m := &memory{}
	e := corrected("ev-1")
	e.Result = &trace.Ref{Kind: "rule", ID: "RULE-1", Version: 1}
	if _, err := m.Add(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	missing, err := trace.Unrecorded(context.Background(), m, []trace.Ref{{Kind: "rule", ID: "RULE-1", Version: 1}, {Kind: "rule", ID: "RULE-1", Version: 2}})
	if err != nil || len(missing) != 1 || missing[0].Version != 2 {
		t.Errorf("unrecorded %v, %v: want RULE-1 at version 2", missing, err)
	}
}
