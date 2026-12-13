package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	errNotFound  = errors.New("not found")
	errPublished = errors.New("published assemblies cannot be changed")
)

// problemsError rejects an assembly that is not ready to be tested or
// published, listing why.
type problemsError struct{ problems []string }

func (e *problemsError) Error() string {
	return "the assembly is not ready: " + strings.Join(e.problems, "; ")
}

const (
	statusDraft     = "draft"
	statusPublished = "published"
)

// assembly is a stored orchestration spec. A draft can be edited, tested and
// published; once published it is frozen.
type assembly struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	Spec        spec       `json:"spec"`
	// Fragments freezes, on publishing, the text of every prompt fragment the
	// spec uses, so later edits to the fragments do not change it.
	Fragments map[string]string `json:"fragments,omitempty"`
}

// assemblies stores one JSON file per assembly in a directory.
type assemblies struct {
	dir string
	mu  sync.Mutex
}

func (s *assemblies) list() ([]assembly, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	out := []assembly{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validID(id) {
			continue
		}
		a, err := s.readLocked(id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b assembly) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

func (s *assemblies) get(id string) (assembly, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked(id)
}

func (s *assemblies) create(name string, sp spec) (assembly, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	a := assembly{ID: newID(), Name: name, Status: statusDraft, CreatedAt: now, UpdatedAt: now, Spec: sp}
	return a, s.writeLocked(a)
}

func (s *assemblies) update(id, name string, sp spec) (assembly, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.draftLocked(id)
	if err != nil {
		return assembly{}, err
	}
	a.Name, a.Spec, a.UpdatedAt = name, sp, time.Now().UTC()
	return a, s.writeLocked(a)
}

// delete deletes an assembly, a draft or a published one.
func (s *assemblies) delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.readLocked(id); err != nil {
		return err
	}
	return os.Remove(s.path(id))
}

// publish freezes a draft. freeze validates it and returns the prompt
// fragments to freeze with it.
func (s *assemblies) publish(id string, freeze func(assembly) (map[string]string, error)) (assembly, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.draftLocked(id)
	if err != nil {
		return assembly{}, err
	}
	fragments, err := freeze(a)
	if err != nil {
		return assembly{}, err
	}
	now := time.Now().UTC()
	a.Status, a.PublishedAt, a.UpdatedAt, a.Fragments = statusPublished, &now, now, fragments
	return a, s.writeLocked(a)
}

func (s *assemblies) draftLocked(id string) (assembly, error) {
	a, err := s.readLocked(id)
	if err == nil && a.Status != statusDraft {
		err = errPublished
	}
	return a, err
}

func (s *assemblies) readLocked(id string) (assembly, error) {
	if !validID(id) {
		return assembly{}, errNotFound
	}
	var a assembly
	err := loadJSON(s.path(id), &a)
	if errors.Is(err, os.ErrNotExist) {
		return assembly{}, errNotFound
	}
	return a, err
}

func (s *assemblies) writeLocked(a assembly) error {
	return saveJSON(s.path(a.ID), a)
}

func (s *assemblies) path(id string) string { return filepath.Join(s.dir, id+".json") }

// loadJSON decodes the JSON file at name into v.
func loadJSON(name string, v any) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// saveJSON writes v as indented JSON to the file at name, atomically.
func saveJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(name, data)
}

// writeFileAtomic replaces path with data, never leaving a partly written file.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return hex.EncodeToString(b[:])
}

// validID reports whether id has the form newID produces, which also keeps it
// from naming a path outside the store.
func validID(id string) bool {
	if len(id) != 16 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}
