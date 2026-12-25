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

// Fetch downloads every file of the package in dir's environment that is
// missing or does not match the package's metadata, and checks each one. A
// file is downloaded once, into cache, a directory of downloaded files named
// by their checksums, and linked from there into every package that has it,
// or copied where it cannot be linked. A file kept with the task, with no
// url, is not downloaded. Fetch tells progress, which may be nil, each file
// it downloads.
func Fetch(ctx context.Context, client *http.Client, dir, cache string, progress func(path string)) error {
	env, p, err := openTask(dir)
	if err != nil {
		return err
	}
	defer env.Close()
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return err
	}
	store, err := os.OpenRoot(cache)
	if err != nil {
		return err
	}
	defer store.Close()
	for _, f := range p.Files {
		err := check(env, f.Path, f)
		if err == nil {
			continue
		}
		if f.URL == "" {
			return fmt.Errorf("taskpack: %s: %s has no url, and the task does not keep it as listed: %w", p.Name, f.Path, err)
		}
		held := File{Path: f.SHA256, URL: f.URL, Size: f.Size, SHA256: f.SHA256}
		if check(store, held.Path, held) != nil {
			if progress != nil {
				progress(f.Path)
			}
			if err := download(ctx, client, store, held); err != nil {
				return fmt.Errorf("taskpack: %s: %s: %w", p.Name, f.Path, err)
			}
		}
		if err := place(store, filepath.Join(cache, held.Path), env, filepath.Join(dir, environmentDir), f); err != nil {
			return fmt.Errorf("taskpack: %s: %s: %w", p.Name, f.Path, err)
		}
	}
	return nil
}

// Verify checks every file of the package in dir's environment against the
// package's metadata.
func Verify(dir string) error {
	env, p, err := openTask(dir)
	if err != nil {
		return err
	}
	defer env.Close()
	return p.verify(env)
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
// new beside it, which replaces it only once it matches f.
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
	part, err := partOf(root, f)
	if err != nil {
		return err
	}
	out, err := root.OpenFile(filepath.FromSlash(part), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	// One byte more than listed is enough to know it is not the file.
	_, copyErr := io.Copy(out, io.LimitReader(resp.Body, f.Size+1))
	if err := errors.Join(copyErr, out.Close()); err != nil {
		root.Remove(filepath.FromSlash(part))
		return err
	}
	return settle(root, part, f)
}

// place puts the file held at held, in store, at f's path in env, the
// environment at envDir, through a file of its own made new beside it, which
// replaces it only once it matches f: a link to held, or a copy of it where
// it cannot be linked, as on another volume, or held is not a plain file of
// the store, as a link to one. The link is made by path, not through env: a
// directory of the environment swapped for a link to elsewhere between
// partOf making it and the link being made would take the link there; the
// file is then not found in env, and refused.
func place(store *os.Root, held string, env *os.Root, envDir string, f File) error {
	part, err := partOf(env, f)
	if err != nil {
		return err
	}
	info, err := store.Lstat(f.SHA256)
	if err != nil || !info.Mode().IsRegular() || os.Link(held, filepath.Join(envDir, filepath.FromSlash(part))) != nil {
		if err := copyTo(store, f.SHA256, env, part); err != nil {
			env.Remove(filepath.FromSlash(part))
			return err
		}
	}
	return settle(env, part, f)
}

// copyTo copies the file at name in from to a new file at part in to.
func copyTo(from *os.Root, name string, to *os.Root, part string) error {
	in, err := from.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := to.OpenFile(filepath.FromSlash(part), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Close())
}

// partOf is the path of a new file f is first written to, beside its own in
// root: as long as any name, whatever f's is.
func partOf(root *os.Root, f File) (string, error) {
	dir := path.Dir(f.Path)
	if err := root.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
		return "", err
	}
	return path.Join(dir, "."+rand.Text()+".part"), nil
}

// settle makes the file at part in root f's, once it matches f; one that
// does not is removed.
func settle(root *os.Root, part string, f File) error {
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
