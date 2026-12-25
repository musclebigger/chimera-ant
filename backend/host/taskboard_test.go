package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"entry/taskboard"
)

// zipped zips the task in dir inside a directory named folder, as zipping a
// directory makes it.
func zipped(t *testing.T, dir, folder string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		w, err := zw.Create(folder + "/" + filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upload posts body to the board, and returns the status and what the
// service answered.
func (f *fixture) upload(query, contentType, origin string, body []byte) (int, map[string]any) {
	f.t.Helper()
	req, err := http.NewRequest("POST", f.url+"/api/taskboard/submissions"+query, bytes.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		f.t.Fatalf("%s: %v", data, err)
	}
	return resp.StatusCode, out
}

// TestTasksAreSubmittedToTheBoard: a zipped Harbor task is registered on the
// board, which says it hands nothing over, and shows it; what is not a whole
// task, or comes from elsewhere, is refused, saying why.
func TestTasksAreSubmittedToTheBoard(t *testing.T) {
	f := newFixture(t)
	task := zipped(t, taskPack(t), "sums")

	status, out := f.upload("?by=alice", "application/zip", f.url, task)
	if status != http.StatusCreated {
		t.Fatalf("submitting: %d %v", status, out)
	}
	id, _ := out["id"].(string)
	var board boardView
	f.expect(http.StatusOK, "GET", "/api/taskboard/submissions", nil, &board)
	if board.Evaluation || len(board.Submissions) != 1 || board.Submissions[0].ID != id {
		t.Fatalf("the board %+v: want the submission, and no Evaluation", board)
	}
	sub := board.Submissions[0]
	if sub.Name != "pack/sums" || sub.By != "alice" || len(sub.Tasks) != 1 || sub.Tasks[0].State != taskboard.Registered || sub.Tasks[0].TaskType != "测试" {
		t.Errorf("submission %+v: want pack/sums registered, by alice", sub)
	}
	var got taskboard.Submission
	f.expect(http.StatusOK, "GET", "/api/taskboard/submissions/"+id, nil, &got)
	if got.ID != id || len(got.Tasks) != 1 {
		t.Errorf("submission %s: %+v", id, got)
	}
	f.expect(http.StatusNotFound, "GET", "/api/taskboard/submissions/0123456789abcdef", nil, nil)

	broken := t.TempDir()
	if err := os.CopyFS(broken, os.DirFS(taskPack(t))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "environment", "a.csv"), []byte("x\n9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, refused := range []struct {
		name, query, contentType, origin string
		body                             []byte
		want                             int
		says                             string
	}{
		{"no one submits it", "", "application/zip", "", task, http.StatusBadRequest, "who submits it"},
		{"not whole", "?by=alice", "application/zip", "", zipped(t, broken, "sums"), http.StatusBadRequest, "a.csv"},
		{"not a zip", "?by=alice", "application/zip", "", []byte("not a zip"), http.StatusBadRequest, "refused"},
		{"sent as a form", "?by=alice", "multipart/form-data; boundary=x", "", task, http.StatusUnsupportedMediaType, "application/zip"},
		{"from elsewhere", "?by=alice", "application/zip", "http://elsewhere.example", task, http.StatusForbidden, "trusted origin"},
	} {
		status, out := f.upload(refused.query, refused.contentType, refused.origin, refused.body)
		if msg, _ := out["error"].(string); status != refused.want || !strings.Contains(msg, refused.says) {
			t.Errorf("%s: %d %q, want %d saying %q", refused.name, status, msg, refused.want, refused.says)
		}
	}
	f.expect(http.StatusOK, "GET", "/api/taskboard/submissions", nil, &board)
	if len(board.Submissions) != 1 {
		t.Errorf("refused submissions were registered: %+v", board.Submissions)
	}
}

// TestASubmissionLargerThanTheBoardTakesIsRefused: a zip larger than the
// board takes is refused as too large; one holding more than it takes,
// unzipped, as not taken.
func TestASubmissionLargerThanTheBoardTakesIsRefused(t *testing.T) {
	s, err := newServer(t.TempDir(), "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.shutdown(t.Context()) })
	task := zipped(t, taskPack(t), "sums")
	s.boardLimits = boardLimits{upload: int64(len(task)) - 1, unzipped: defaultBoardLimits.unzipped}
	srv := httptest.NewServer(s.routes())
	t.Cleanup(srv.Close)
	f := &fixture{t: t, url: srv.URL}
	if status, out := f.upload("?by=alice", "application/zip", "", task); status != http.StatusRequestEntityTooLarge {
		t.Errorf("a zip larger than the board takes: %d %v", status, out)
	}
	s.boardLimits = boardLimits{upload: defaultBoardLimits.upload, unzipped: taskboard.Limits{Bytes: 3, Entries: 100}}
	if status, out := f.upload("?by=alice", "application/zip", "", task); status != http.StatusBadRequest || !strings.Contains(out["error"].(string), "more than the board takes") {
		t.Errorf("a zip holding more than the board takes: %d %v", status, out)
	}
}

// TestTheBoardIsAnArrayWhenEmpty: an empty board lists its submissions as
// [], as the frontend reads them.
func TestTheBoardIsAnArrayWhenEmpty(t *testing.T) {
	f := newFixture(t)
	var raw map[string]json.RawMessage
	f.expect(http.StatusOK, "GET", "/api/taskboard/submissions", nil, &raw)
	if string(raw["submissions"]) != "[]" {
		t.Errorf("submissions %s, want []", raw["submissions"])
	}
}

// TestAServiceWhoseBoardCannotOpenRunsOn: the board's directory taken by a
// file, the service runs without the board, saying why.
func TestAServiceWhoseBoardCannotOpenRunsOn(t *testing.T) {
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "taskboard"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(data, "", testKinds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.shutdown(t.Context()) })
	if _, err := s.taskBoard(); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Errorf("the board: %v, want it unavailable", err)
	}
}
