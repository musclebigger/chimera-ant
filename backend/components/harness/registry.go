package harness

import (
	"errors"
	"fmt"
	"slices"
	"sync"
)

// Registry holds named, configured harness instances. It is safe for
// concurrent use. The zero value is not usable; create one with NewRegistry.
type Registry struct {
	mu        sync.RWMutex
	harnesses map[string]Harness
}

// Errors returned by Registry.
var (
	ErrDuplicate = errors.New("harness: name already registered")
	ErrNotFound  = errors.New("harness: name not registered")
)

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{harnesses: map[string]Harness{}}
}

// Register adds h under name.
func (r *Registry) Register(name string, h Harness) error {
	if name == "" {
		return errors.New("harness: empty name")
	}
	if h == nil {
		return fmt.Errorf("harness: nil harness for %q", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.harnesses[name]; dup {
		return fmt.Errorf("%w: %q", ErrDuplicate, name)
	}
	r.harnesses[name] = h
	return nil
}

// Unregister removes the harness registered under name.
func (r *Registry) Unregister(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.harnesses[name]; !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	delete(r.harnesses, name)
	return nil
}

// Get returns the harness registered under name.
func (r *Registry) Get(name string) (Harness, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, ok := r.harnesses[name]
	return h, ok
}

// Names returns the registered names in sorted order.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.harnesses))
	for name := range r.harnesses {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
