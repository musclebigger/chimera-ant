package taskpack_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"entry/taskpack"
)

// served serves contents, and is an edit of a manifest that names the server
// as where each of its files is downloaded from.
func served(t *testing.T, contents map[string]string) func(m map[string]any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := contents[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(data))
	}))
	t.Cleanup(srv.Close)
	return func(m map[string]any) {
		for _, f := range m["files"].([]any) {
			f := f.(map[string]any)
			f["url"] = srv.URL + "/" + f["path"].(string)
		}
	}
}

// TestADownloadWritesNoFileButItsOwn: a file is downloaded through a file of
// its own, so that one the package lists beside it, named as a file being
// downloaded might be, is left as it is.
func TestADownloadWritesNoFileButItsOwn(t *testing.T) {
	contents := files(3)
	contents["context/manual.md.part"] = "notes kept beside the manual"
	urls := served(t, contents)
	m := manifest(contents, func(m map[string]any) {
		// Listed first: found whole, it is not downloaded again.
		m["files"] = append([]any{fileEntry("context/manual.md.part", contents["context/manual.md.part"])}, m["files"].([]any)...)
		urls(m)
	})
	dir := t.TempDir()
	data, _ := json.Marshal(m)
	write(t, dir, "package.json", string(data))
	write(t, dir, "context/manual.md.part", contents["context/manual.md.part"])
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, nil); err != nil {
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
	long := "context/" + strings.Repeat("n", 230) + ".md"
	contents[long] = "a document of a long name"
	urls := served(t, contents)
	m := manifest(contents, func(m map[string]any) {
		m["files"] = append(m["files"].([]any), fileEntry(long, contents[long]))
		urls(m)
	})
	dir := t.TempDir()
	data, _ := json.Marshal(m)
	write(t, dir, "package.json", string(data))
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, nil); err != nil {
		t.Fatal(err)
	}
	if err := taskpack.Verify(dir); err != nil {
		t.Errorf("after the download: %v", err)
	}
}

// TestAPackagesFilesAreInItsDirectory: a package's files are read and
// written in its directory alone: a directory of it that is a link to
// elsewhere is not followed, to download into, to read data or documents
// from, or to build databases in.
func TestAPackagesFilesAreInItsDirectory(t *testing.T) {
	contents := files(3)
	urls := served(t, contents)

	elsewhere := t.TempDir()
	dir := t.TempDir()
	data, _ := json.Marshal(manifest(contents, urls))
	write(t, dir, "package.json", string(data))
	link(t, elsewhere, filepath.Join(dir, "context"))
	if err := taskpack.Fetch(context.Background(), http.DefaultClient, dir, nil); err == nil {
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
	write(t, dir, "tasks/dev.jsonl", contents["tasks/dev.jsonl"])
	if _, err := taskpack.Open(context.Background(), dir, everyFixtureSource); err == nil {
		t.Error("opened with its data elsewhere")
	}

	built := fixture(t, 3, nil)
	link(t, t.TempDir(), filepath.Join(built, ".taskpack"))
	if _, err := taskpack.Open(context.Background(), built, everyFixtureSource); err == nil || !strings.Contains(err.Error(), "not a directory of the package's own") {
		t.Errorf("its databases' directory a link to elsewhere: %v", err)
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
