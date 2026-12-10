package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"prompt"
)

// fragments stores prompt fragments as Markdown files in a directory, one file
// per fragment: the fragment "roles/reviewer" is roles/reviewer.md.
type fragments struct {
	dir string
	mu  sync.Mutex
}

func (f *fragments) names() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := []string{}
	err := filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".md" {
			return err
		}
		rel, err := filepath.Rel(f.dir, p)
		if err != nil {
			return err
		}
		names = append(names, strings.TrimSuffix(filepath.ToSlash(rel), ".md"))
		return nil
	})
	slices.Sort(names)
	return names, err
}

func (f *fragments) get(name string) (string, error) {
	p, err := f.path(name)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", errNotFound
	}
	return string(data), err
}

// put creates or replaces a fragment. Empty text is refused, since an empty
// fragment cannot be composed.
func (f *fragments) put(name, text string) error {
	p, err := f.path(name)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: a fragment cannot be empty", errInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(p, []byte(text))
}

func (f *fragments) delete(name string) error {
	p, err := f.path(name)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return errNotFound
	}
	return err
}

// library loads every fragment.
func (f *fragments) library() (*prompt.Library, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return prompt.Load(os.DirFS(f.dir))
}

func (f *fragments) path(name string) (string, error) {
	if err := prompt.ValidName(name); err != nil {
		return "", fmt.Errorf("%w: %v", errInvalid, err)
	}
	return filepath.Join(f.dir, filepath.FromSlash(name)+".md"), nil
}
