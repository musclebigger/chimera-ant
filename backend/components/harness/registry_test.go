package harness_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"harness"
)

type nop struct{}

func (nop) Run(context.Context, harness.Request) (harness.Response, error) {
	return harness.Response{}, nil
}

func TestRegistry(t *testing.T) {
	r := harness.NewRegistry()
	for _, name := range []string{"b", "a"} {
		if err := r.Register(name, nop{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := r.Get("a"); !ok {
		t.Fatal("a not found")
	}
	if got := r.Names(); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("names %v, want [a b]", got)
	}
	if err := r.Register("a", nop{}); !errors.Is(err, harness.ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := r.Register("", nop{}); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := r.Register("c", nil); err == nil {
		t.Fatal("nil harness accepted")
	}
	if err := r.Unregister("a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("a"); ok {
		t.Fatal("a still registered")
	}
	if err := r.Unregister("a"); !errors.Is(err, harness.ErrNotFound) {
		t.Fatalf("unregister missing: %v", err)
	}
}

func TestEmitWithoutListener(t *testing.T) {
	harness.Request{}.Emit("progress", nil) // must not panic
	var got []harness.Event
	harness.Request{Events: func(ev harness.Event) { got = append(got, ev) }}.Emit("progress", []byte("1"))
	if len(got) != 1 || got[0].Kind != "progress" || string(got[0].Data) != "1" {
		t.Fatalf("events %v", got)
	}
}

func TestValidToolName(t *testing.T) {
	for name, want := range map[string]bool{"taskenv": true, "task-env_2": true, "": false, "task env": false, "任务": false, "a.b": false} {
		if got := harness.ValidToolName(name); got != want {
			t.Errorf("ValidToolName(%q) = %v, want %v", name, got, want)
		}
	}
}
