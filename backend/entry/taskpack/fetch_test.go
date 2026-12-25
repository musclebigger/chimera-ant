package taskpack_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"entry/taskpack"
)

// served serves contents, and is an edit of a package's metadata that names
// the server as where each of its files is downloaded from.
func served(t *testing.T, contents map[string]string) func(m map[string]any) {
	edit, _ := counted(t, contents)
	return edit
}

// counted is served, and tells how many times the file at a path was asked
// for.
func counted(t *testing.T, contents map[string]string) (edit func(m map[string]any), asked func(path string) int) {
	t.Helper()
	var mu sync.Mutex
	requests := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		mu.Lock()
		requests[path]++
		mu.Unlock()
		data, ok := contents[path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(data))
	}))
	t.Cleanup(srv.Close)
	asked = func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return requests[path]
	}
	return func(m map[string]any) {
		for _, f := range m["files"].([]any) {
			f := f.(map[string]any)
			f["url"] = srv.URL + "/" + f["path"].(string)
		}
	}, asked
}

// TestADownloadWritesNoFileButItsOwn: a file is downloaded through a file of
// its own, so that one the package lists beside it, named as a file being
// downloaded might be, is left as it is.
func TestADownloadWritesNoFileButItsOwn(t *testing.T) {
	contents := files(3)
	contents["context/manual.md.part"] = "notes kept beside the manual"
	urls := served(t, contents)
	m := metadata(contents, func(m map[string]any) {
		// Listed first: found whole, it is not downloaded again.
		m["files"] = append([]any{fileEntry("context/manual.md.part", contents["context/manual.md.part"])}, m["files"].([]any)...)
		urls(m)
	})
	dir := t.TempDir()
	writeTask(t, dir, m)
	write(t, dir, "environment/context/manual.md.part", contents["context/manual.md.part"])
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	if err := taskpack.Verify(dir); err != nil {
		t.Errorf("after the download: %v", err)
	}
}

// TestAFileIsDownloadedWhateverItsName: the file a download goes through is
// named as briefly whatever the file's name, so that a file of a name as long
// as a file system allows is downloaded too.
func TestAFileIsDownloadedWhateverItsName(t *testing.T) {
	contents := files(3)
	long := "context/" + strings.Repeat("n", 252) + ".md" // 255 bytes, the most a name may have
	contents[long] = "a document of a long name"
	urls := served(t, contents)
	m := metadata(contents, func(m map[string]any) {
		m["files"] = append(m["files"].([]any), fileEntry(long, contents[long]))
		urls(m)
	})
	dir := t.TempDir()
	writeTask(t, dir, m)
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	if err := taskpack.Verify(dir); err != nil {
		t.Errorf("after the download: %v", err)
	}
}

// TestAPackagesFilesAreInItsDirectory: a package's files are read and
// written in its environment alone: a directory of it that is a link to
// elsewhere, or the environment itself, is not followed, to download into or
// to read data from.
func TestAPackagesFilesAreInItsDirectory(t *testing.T) {
	contents := files(3)
	urls := served(t, contents)

	elsewhere := t.TempDir()
	dir := t.TempDir()
	writeTask(t, dir, metadata(contents, urls))
	link(t, elsewhere, filepath.Join(dir, "environment", "context"))
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, t.TempDir(), nil); err == nil {
		t.Error("downloaded through a link to elsewhere")
	}
	if left, _ := os.ReadDir(elsewhere); len(left) > 0 {
		t.Errorf("written elsewhere: %v", left)
	}

	// The same files, elsewhere: they match, but are not the package's.
	for name, data := range contents {
		if strings.HasPrefix(name, "context/") {
			write(t, elsewhere, strings.TrimPrefix(name, "context/"), data)
		}
	}
	if _, err := taskpack.Open(context.Background(), dir, everyFixtureSource); err == nil {
		t.Error("opened with its data elsewhere")
	}

	// The whole environment elsewhere, its files there whole.
	away := t.TempDir()
	for name, data := range contents {
		write(t, away, name, data)
	}
	linked := t.TempDir()
	writeTask(t, linked, metadata(contents, urls))
	if err := os.RemoveAll(filepath.Join(linked, "environment")); err != nil {
		t.Fatal(err)
	}
	link(t, away, filepath.Join(linked, "environment"))
	if _, err := taskpack.Open(context.Background(), linked, everyFixtureSource); err == nil {
		t.Error("opened with its environment elsewhere")
	}
}

// TestAFileIsDownloadedOnce: a file is downloaded once, into the cache, and
// is the same file in every package that has it.
func TestAFileIsDownloadedOnce(t *testing.T) {
	contents := files(3)
	urls, asked := counted(t, contents)
	cache := t.TempDir()
	var dirs []string
	for range 2 {
		dir := t.TempDir()
		writeTask(t, dir, metadata(contents, urls))
		if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, cache, nil); err != nil {
			t.Fatal(err)
		}
		if err := taskpack.Verify(dir); err != nil {
			t.Fatalf("after the download: %v", err)
		}
		dirs = append(dirs, dir)
	}
	for name := range contents {
		if n := asked(name); n != 1 {
			t.Errorf("%s was downloaded %d times", name, n)
		}
	}
	a, errA := os.Stat(filepath.Join(dirs[0], "environment", "context", "payments.csv"))
	b, errB := os.Stat(filepath.Join(dirs[1], "environment", "context", "payments.csv"))
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Errorf("the packages' payments are not one file: %v, %v", errA, errB)
	}
}

// TestADownloadLongerThanListedStops: a server that sends more than the file
// listed is read one byte past its size, not to its end, and the file is
// refused, leaving nothing in the cache.
func TestADownloadLongerThanListedStops(t *testing.T) {
	contents := files(3)
	var sent atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := []byte(strings.Repeat("x", 1<<16))
		for range 1 << 14 { // 1 GiB, unless the client stops reading
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	dir, cache := t.TempDir(), t.TempDir()
	writeTask(t, dir, metadata(contents, func(m map[string]any) {
		for _, f := range m["files"].([]any) {
			f.(map[string]any)["url"] = srv.URL + "/endless"
		}
	}))
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, cache, nil); err == nil {
		t.Fatal("a file longer than listed was taken")
	}
	if n := sent.Load(); n > 64<<20 {
		t.Errorf("the server got %d bytes out: the download read on past the size listed", n)
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 0 {
		t.Errorf("the cache holds %d entries after the refusal", len(entries))
	}
}

// TestAFileIsCopiedWhereItCannotBeLinked: a file of the cache that is not a
// plain file, as a link to one, is copied into a package, not linked.
func TestAFileIsCopiedWhereItCannotBeLinked(t *testing.T) {
	contents := files(3)
	urls := served(t, contents)
	cache := t.TempDir()
	first := t.TempDir()
	writeTask(t, first, metadata(contents, urls))
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, first, cache, nil); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(contents["context/manual.md"]))
	held := filepath.Join(cache, hex.EncodeToString(sum[:]))
	if err := os.Rename(held, held+".plain"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(held)+".plain", held); err != nil {
		t.Skipf("no symbolic link here: %v", err)
	}
	second := t.TempDir()
	writeTask(t, second, metadata(contents, urls))
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, second, cache, nil); err != nil {
		t.Fatal(err)
	}
	if err := taskpack.Verify(second); err != nil {
		t.Fatalf("after the copy: %v", err)
	}
	plain, errA := os.Stat(held + ".plain")
	copied, errB := os.Lstat(filepath.Join(second, "environment", "context", "manual.md"))
	if errA != nil || errB != nil || !copied.Mode().IsRegular() || os.SameFile(plain, copied) {
		t.Errorf("the manual is not a copy of its own: %v, %v", errA, errB)
	}
}

// TestAFileKeptWithTheTaskIsNotDownloaded: a file of no url is the task's
// own: it is checked, not downloaded, and a task without it is refused.
func TestAFileKeptWithTheTaskIsNotDownloaded(t *testing.T) {
	contents := files(3)
	urls := served(t, contents)
	keptManual := func(m map[string]any) {
		urls(m)
		for _, f := range m["files"].([]any) {
			if f := f.(map[string]any); f["path"] == "context/manual.md" {
				delete(f, "url")
			}
		}
	}
	dir := t.TempDir()
	writeTask(t, dir, metadata(contents, keptManual))
	err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "context/manual.md has no url, and the task does not keep it as listed") {
		t.Errorf("a task without the file it keeps: %v", err)
	}
	write(t, dir, "environment/context/manual.md", contents["context/manual.md"])
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	if err := taskpack.Verify(dir); err != nil {
		t.Errorf("after the download: %v", err)
	}
}

// link makes the directory at name a link to the directory target: a
// junction on Windows, which makes one without privileges, a symbolic link
// elsewhere.
func link(t *testing.T, target, name string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}
