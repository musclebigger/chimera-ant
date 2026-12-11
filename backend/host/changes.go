package main

import (
	"bytes"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"
)

// change is a difference between a workspace and the copy a test run worked
// in, or a file a test run left in a warehouse. Before and After are included
// for text files up to maxTextSize.
type change struct {
	Path   string  `json:"path"` // slash-separated, relative to the workspace or the warehouses
	Kind   string  `json:"kind"` // "added", "modified" or "deleted"
	Text   bool    `json:"text"` // Before and After are included
	Before *string `json:"before,omitempty"`
	After  *string `json:"after,omitempty"`
}

const maxTextSize = 1 << 20

// copyTree copies the directories and regular files under src into dst.
// Other entries, such as symbolic links, are skipped.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			return copyFile(p, target)
		}
		return nil
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// diffTrees lists how the regular files under work differ from those under
// base, in path order.
func diffTrees(base, work string) ([]change, error) {
	before, err := regularFiles(base)
	if err != nil {
		return nil, err
	}
	after, err := regularFiles(work)
	if err != nil {
		return nil, err
	}
	var paths []string
	for p := range before {
		paths = append(paths, p)
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)

	changes := []change{}
	for _, p := range paths {
		b, inBefore := before[p]
		a, inAfter := after[p]
		var c change
		switch {
		case !inBefore:
			c, err = describe(p, "added", "", a)
		case !inAfter:
			c, err = describe(p, "deleted", b, "")
		default:
			same, cmpErr := sameContent(b, a)
			if cmpErr != nil {
				return nil, cmpErr
			}
			if same {
				continue
			}
			c, err = describe(p, "modified", b, a)
		}
		if err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// addedFiles lists every regular file under dir as added, in path order.
func addedFiles(dir string) ([]change, error) {
	files, err := regularFiles(dir)
	if err != nil {
		return nil, err
	}
	changes := []change{}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		c, err := describe(p, "added", "", files[p])
		if err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// regularFiles maps the slash-separated relative path of every regular file
// under root to its full path.
func regularFiles(root string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = p
		return nil
	})
	return files, err
}

func sameContent(a, b string) (bool, error) {
	ia, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	ib, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	if ia.Size() != ib.Size() {
		return false, nil
	}
	da, err := os.ReadFile(a)
	if err != nil {
		return false, err
	}
	db, err := os.ReadFile(b)
	if err != nil {
		return false, err
	}
	return bytes.Equal(da, db), nil
}

// describe builds the change for path, including the contents of the files
// that exist (a "" file name means absent) when all of them are text.
func describe(path, kind, beforeFile, afterFile string) (change, error) {
	c := change{Path: path, Kind: kind}
	before, beforeText, err := readText(beforeFile)
	if err != nil {
		return c, err
	}
	after, afterText, err := readText(afterFile)
	if err != nil {
		return c, err
	}
	if beforeText && afterText {
		c.Text, c.Before, c.After = true, before, after
	}
	return c, nil
}

// readText reads file as text. An absent file ("") is text with no content;
// a binary or oversized file is not text.
func readText(file string) (*string, bool, error) {
	if file == "" {
		return nil, true, nil
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil, false, err
	}
	if info.Size() > maxTextSize {
		return nil, false, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, false, err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, false, nil
	}
	text := string(data)
	return &text, true, nil
}
