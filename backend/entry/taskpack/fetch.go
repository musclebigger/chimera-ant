package taskpack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Fetch downloads every file of the package in dir that is missing or does not
// match the manifest, and checks each one it downloads. It tells progress,
// which may be nil, each file it downloads.
func Fetch(ctx context.Context, client *http.Client, dir string, progress func(path string)) error {
	p, err := Load(dir)
	if err != nil {
		return err
	}
	for _, f := range p.Files {
		target := filepath.Join(dir, filepath.FromSlash(f.Path))
		if Check(target, f) == nil {
			continue
		}
		if progress != nil {
			progress(f.Path)
		}
		if err := download(ctx, client, f, target); err != nil {
			return fmt.Errorf("taskpack: %s: %s: %w", p.Name, f.Path, err)
		}
	}
	return nil
}

// Verify checks every file of the package in dir against the manifest.
func Verify(dir string) error {
	p, err := Load(dir)
	if err != nil {
		return err
	}
	return p.verify(dir)
}

func (p Package) verify(dir string) error {
	var problems []error
	for _, f := range p.Files {
		if err := Check(filepath.Join(dir, filepath.FromSlash(f.Path)), f); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", f.Path, err))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("taskpack: %s: %w", p.Name, err)
	}
	return nil
}

// Check fails unless the file at path has f's size and checksum.
func Check(path string, f File) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	h := sha256.New()
	n, err := io.Copy(h, in)
	if err != nil {
		return err
	}
	if n != f.Size {
		return fmt.Errorf("size %d, want %d", n, f.Size)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != f.SHA256 {
		return fmt.Errorf("sha256 %s, want %s", sum, f.SHA256)
	}
	return nil
}

// download writes f to target through a temporary file, which replaces target
// only once it matches the manifest.
func download(ctx context.Context, client *http.Client, f File, target string) error {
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
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	part := target + ".part"
	out, err := os.Create(part)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, resp.Body)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		os.Remove(part)
		return err
	}
	if err := Check(part, f); err != nil {
		os.Remove(part)
		return err
	}
	return os.Rename(part, target)
}
