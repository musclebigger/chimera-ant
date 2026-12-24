package taskpack

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
)

// Fetch downloads every file of the package in dir that is missing or does not
// match the manifest, and checks each one it downloads. It tells progress,
// which may be nil, each file it downloads.
func Fetch(ctx context.Context, client *http.Client, dir string, progress func(path string)) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	p, err := load(root, dir)
	if err != nil {
		return err
	}
	for _, f := range p.Files {
		if check(root, f.Path, f) == nil {
			continue
		}
		if progress != nil {
			progress(f.Path)
		}
		if err := download(ctx, client, root, f); err != nil {
			return fmt.Errorf("taskpack: %s: %s: %w", p.Name, f.Path, err)
		}
	}
	return nil
}

// Verify checks every file of the package in dir against the manifest.
func Verify(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	p, err := load(root, dir)
	if err != nil {
		return err
	}
	return p.verify(root)
}

func (p Package) verify(root *os.Root) error {
	var problems []error
	for _, f := range p.Files {
		if err := check(root, f.Path, f); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", f.Path, err))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("taskpack: %s: %w", p.Name, err)
	}
	return nil
}

// check fails unless the file at name, slash-separated in root, has f's size
// and checksum.
func check(root *os.Root, name string, f File) error {
	in, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	defer in.Close()
	h := sha256.New()
	n, err := io.Copy(h, in)
	if err != nil {
		return err
	}
	return matches(n, h.Sum(nil), f)
}

// matches fails unless n bytes of SHA-256 sum are f's size and checksum.
func matches(n int64, sum []byte, f File) error {
	if n != f.Size {
		return fmt.Errorf("size %d, want %d", n, f.Size)
	}
	if s := hex.EncodeToString(sum); s != f.SHA256 {
		return fmt.Errorf("sha256 %s, want %s", s, f.SHA256)
	}
	return nil
}

// download writes f into root through a file of this download's own, made
// new beside it, which replaces it only once it matches the manifest.
func download(ctx context.Context, client *http.Client, root *os.Root, f File) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", f.URL, resp.Status)
	}
	dir := path.Dir(f.Path)
	if err := root.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
		return err
	}
	part := path.Join(dir, "."+rand.Text()+".part") // as long as any name, whatever f's is
	out, err := root.OpenFile(filepath.FromSlash(part), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, resp.Body)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		root.Remove(filepath.FromSlash(part))
		return err
	}
	if err := check(root, part, f); err != nil {
		root.Remove(filepath.FromSlash(part))
		return err
	}
	if err := root.Rename(filepath.FromSlash(part), filepath.FromSlash(f.Path)); err != nil {
		root.Remove(filepath.FromSlash(part))
		return err
	}
	return nil
}
