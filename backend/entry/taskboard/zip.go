package taskboard

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

// SubmitZip registers the Harbor task, or dataset of tasks, in the zip
// archive r of size bytes, as Submit does a directory. The archive holds the
// task or the dataset at its top, or in the one directory at its top, as
// zipping a directory makes it, which a dataset is then named after unless
// name is given. It holds only directories and regular files, none outside
// it, within limits; macOS's __MACOSX entries are left out.
func (b *Board) SubmitZip(ctx context.Context, r io.ReaderAt, size int64, name, by string, limits Limits) (Submission, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Submission{}, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	var entries []entry
	for _, f := range zr.File {
		// Cleaned and checked before anything else is made of it, as which
		// directory they are all in: a clean local name stays local with its
		// first element left out.
		clean := path.Clean(f.Name)
		if strings.Contains(f.Name, `\`) || !filepath.IsLocal(clean) {
			return Submission{}, fmt.Errorf("%w: %s: not a path inside the archive", ErrRefused, f.Name)
		}
		if clean == "__MACOSX" || strings.HasPrefix(clean, "__MACOSX/") {
			continue
		}
		entries = append(entries, entry{f, clean})
	}
	if len(entries) > limits.Entries {
		return Submission{}, fmt.Errorf("%w: the archive holds %d entries, more than the %d the board takes", ErrRefused, len(entries), limits.Entries)
	}
	if err := clashes(entries); err != nil {
		return Submission{}, err
	}
	top := wrapper(entries)
	return b.submit(ctx, name, top, by, func(tasks string) error {
		return unzip(entries, top, tasks, limits.Bytes)
	})
}

// entry is a file of an archive, and its name, cleaned.
type entry struct {
	f    *zip.File
	name string
}

// Limits are the most a zip archive may hold: its files' bytes, as read, and
// its entries, directories among them.
type Limits struct {
	Bytes   int64
	Entries int
}

// clashes refuses an archive holding a name as both a file and a directory,
// in either order: found from the names, before anything is written, so that
// it is said alike on every system. A file held twice is refused as it is
// written, alike everywhere.
func clashes(entries []entry) error {
	files, dirs := map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		if e.f.Mode().IsDir() {
			dirs[e.name] = true
		} else {
			files[e.name] = true
		}
		for d := path.Dir(e.name); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	for _, e := range entries {
		if files[e.name] && dirs[e.name] {
			return fmt.Errorf("%w: %s: the archive holds it both as a file and as a directory", ErrRefused, e.name)
		}
	}
	return nil
}

// wrapper returns the one directory every entry is in, if the archive's top
// holds nothing else but that directory's own entry, or ".", which names
// none; "" otherwise.
func wrapper(entries []entry) string {
	top := ""
	for _, e := range entries {
		if e.name == "." {
			continue
		}
		first, _, nested := strings.Cut(e.name, "/")
		if (!nested && !e.f.Mode().IsDir()) || (top != "" && first != top) {
			return ""
		}
		top = first
	}
	return top
}

// unzip writes files into dir, which it makes, leaving out top from their
// names.
func unzip(entries []entry, top, dir string, limit int64) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	left := limit
	for _, e := range entries {
		f, clean := e.f, e.name
		if top != "" {
			clean = strings.TrimPrefix(strings.TrimPrefix(clean, top), "/")
		}
		if clean == "" || clean == "." {
			continue
		}
		switch mode := f.Mode(); {
		case mode.IsDir():
			if err := mkdirAll(root, clean, f.Name); err != nil {
				return err
			}
		case mode.IsRegular():
			if dir := path.Dir(clean); dir != "." {
				if err := mkdirAll(root, dir, f.Name); err != nil {
					return err
				}
			}
			n, err := extract(root, clean, f, left)
			if err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
			left -= n
		default:
			return fmt.Errorf("%w: %s: neither a directory nor a regular file", ErrRefused, f.Name)
		}
	}
	return nil
}

// mkdirAll makes the directory dir in root for the entry named name. A file
// of the archive where it holds a directory is refused.
func mkdirAll(root *os.Root, dir, name string) error {
	err := root.MkdirAll(dir, 0o755)
	if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.ENOTDIR) {
		return fmt.Errorf("%w: %s: the archive holds a file where it puts a directory", ErrRefused, name)
	}
	return err
}

var errTooLarge = fmt.Errorf("%w: the archive holds more than the board takes", ErrRefused)

// extract writes f at name in root, reading at most left bytes of it, and
// returns how many it wrote. What is wrong with the archive is refused; the
// board failing to write is another error.
func extract(root *os.Root, name string, f *zip.File, left int64) (int64, error) {
	in, err := f.Open()
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	defer in.Close()
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644|f.Mode().Perm()&0o111)
	if errors.Is(err, fs.ErrExist) {
		return 0, fmt.Errorf("%w: the archive holds it twice", ErrRefused)
	}
	if errors.Is(err, syscall.EISDIR) {
		return 0, fmt.Errorf("%w: the archive holds a directory where it puts a file", ErrRefused)
	}
	if err != nil {
		return 0, err
	}
	src := &reading{r: io.LimitReader(in, left+1)}
	n, err := io.Copy(out, src)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	switch {
	case src.err != nil:
		return n, fmt.Errorf("%w: %w", ErrRefused, src.err)
	case err == nil && n > left:
		return n, errTooLarge
	}
	return n, err
}

// reading keeps the error reading the archive gave, apart from writing's.
type reading struct {
	r   io.Reader
	err error
}

func (r *reading) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}
