// Package memstore is an in-memory orchestrator.Store for tests. Two engines
// sharing one Store simulate a process restart.
package memstore

import (
	"context"
	"sync"

	"runner/orchestrator"
)

type Store struct {
	mu      sync.Mutex
	tasks   map[string]orchestrator.Snapshot
	cursors map[string]string
}

var _ orchestrator.Store = (*Store)(nil)

func New() *Store {
	return &Store{tasks: map[string]orchestrator.Snapshot{}, cursors: map[string]string{}}
}

func (s *Store) SaveTask(_ context.Context, snap orchestrator.Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[snap.ID] = snap.Clone()
	return nil
}

func (s *Store) ListTasks(context.Context) ([]orchestrator.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]orchestrator.Snapshot, 0, len(s.tasks))
	for _, snap := range s.tasks {
		out = append(out, snap.Clone())
	}
	return out, nil
}

func (s *Store) DeleteTask(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tasks, id)
	return nil
}

func (s *Store) GetCursor(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursors[key], nil
}

func (s *Store) SetCursor(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursors[key] = value
	return nil
}

// Task returns the stored record for id.
func (s *Store) Task(id string) (orchestrator.Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.tasks[id]
	return snap.Clone(), ok
}
