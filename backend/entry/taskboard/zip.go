package taskboard

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// SubmitZip registers the Harbor task, or dataset of tasks, in the zip
// archive r of size bytes, as Submit does a directory. The archive holds the
// task or the dataset at its top, or in the one directory at its top, as
// zipping a directory makes it, which a dataset is then named after unless
// name is given. It holds only directories and regular files, none outside
// it, of at most limit bytes in all, as read; macOS's __MACOSX entries are
// left out.
func (b *Board) SubmitZip(ctx context.Context, r io.ReaderAt, size int64, name, by string, limit int64) (Submission, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Submission{}, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	var files []*zip.File
	for _, f := range zr.File {
		if f.Name != "__MACOSX/" && !strings.HasPrefix(f.Name, "__MACOSX/") {
			files = append(files, f)
		}
	}
	top := wrapper(files)
	return b.submit(ctx, name, top, by, func(tasks string) error {
		return unzip(files, top, tasks, limit)
	})
}

// wrapper returns the one directory every entry is in, if the archive's top
// holds nothing else; "" otherwise.
func wrapper(files []*zip.File) string {
	top := ""
	for _, f := range files {
		first, _, nested := strings.Cut(f.Name, "/")
		if !nested || (top != "" && first != top) {
			return ""
		}
		top = first
	}
	return top
}

// unzip writes files into dir, which it makes, leaving out top from their
// names.
func unzip(files []*zip.File, top, dir string, limit int64) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	left := limit
	for _, f := range files {
		name := f.Name
		if top != "" {
			name = strings.TrimPrefix(name, top+"/")
		}
		if name == "" {
			continue
		}
		clean := path.Clean(name)
		if strings.Contains(name, `\`) || !filepath.IsLocal(clean) {
			return fmt.Errorf("%s: not a path inside the archive", f.Name)
		}
		switch mode := f.Mode(); {
		case mode.IsDir():
			if err := root.MkdirAll(clean, 0o755); err != nil {
				return err
			}
		case mode.IsRegular():
			if dir := path.Dir(clean); dir != "." {
				if err := root.MkdirAll(dir, 0o755); err != nil {
					return err
				}
			}
			n, err := extract(root, clean, f, left)
			if err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
			left -= n
		default:
			return fmt.Errorf("%s: neither a directory nor a regular file", f.Name)
		}
	}
	return nil
}

var errTooLarge = errors.New("the archive holds more than the board takes")

// extract writes f at name in root, reading at most left bytes of it, and
// returns how many it wrote.
func extract(root *os.Root, name string, f *zip.File, left int64) (int64, error) {
	in, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644|f.Mode().Perm()&0o111)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, left+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > left {
		err = errTooLarge
	}
	return n, err
}
