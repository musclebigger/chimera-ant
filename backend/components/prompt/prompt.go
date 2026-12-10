// Package prompt manages system prompts as reusable fragments: it loads them
// from a directory of Markdown files and composes complete prompts by
// concatenating fragments in a given order. It knows nothing about who uses
// the prompts.
package prompt

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// ErrNotFound is returned by Compose for a fragment name not in the library.
var ErrNotFound = errors.New("prompt: fragment not found")

// Library is an immutable set of named prompt fragments, safe for concurrent
// use.
type Library struct {
	fragments map[string]string
}

// Load reads every .md file under fsys as a fragment. A fragment's name is its
// slash-separated path without the extension, so roles/reviewer.md becomes
// "roles/reviewer". Surrounding whitespace is trimmed; an empty fragment is an
// error. Files with other extensions are ignored.
//
// To edit prompts without rebuilding, pass os.DirFS(dir); to ship them inside
// the binary, pass an embed.FS.
func Load(fsys fs.FS) (*Library, error) {
	lib := &Library{fragments: map[string]string{}}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return err
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		text := strings.TrimSpace(string(data))
		if text == "" {
			return fmt.Errorf("prompt: empty fragment %s", p)
		}
		lib.fragments[strings.TrimSuffix(p, ".md")] = text
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lib, nil
}

// Names returns the fragment names in sorted order.
func (l *Library) Names() []string {
	names := make([]string, 0, len(l.fragments))
	for name := range l.fragments {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Compose joins the named fragments, in the given order, separated by a blank
// line.
func (l *Library) Compose(names ...string) (string, error) {
	parts := make([]string, 0, len(names))
	for _, name := range names {
		text, ok := l.fragments[name]
		if !ok {
			return "", fmt.Errorf("%w: %q", ErrNotFound, name)
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n"), nil
}
