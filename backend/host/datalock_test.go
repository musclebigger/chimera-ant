package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"entry/taskboard"
)

// working is an Evaluation at work on the task handed over until its ctx is
// done: it tells running, once it is.
type working struct{ running chan struct{} }

func (w working) Evaluate(ctx context.Context, _ taskboard.Handover, p taskboard.Progress) (taskboard.Outcome, error) {
	p.Running()
	close(w.running)
	<-ctx.Done()
	return taskboard.Outcome{}, context.Cause(ctx)
}

// runningRecord returns a data directory whose board holds a task at its
// Evaluation, as a service working on it leaves its record, or one that died
// at it, and the record's path and bytes.
func runningRecord(t *testing.T) (data, record string, before []byte) {
	t.Helper()
	data = t.TempDir()
	board, err := taskboard.Open(filepath.Join(data, "taskboard"), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := board.Submit(context.Background(), taskPack(t), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	w := working{running: make(chan struct{})}
	worked := make(chan error, 1)
	go func() { worked <- board.Run(ctx, w) }()
	<-w.running
	record = filepath.Join(data, "taskboard", sub.ID, "submission.json")
	if before, err = os.ReadFile(record); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(before, []byte(`"state": "running"`)) {
		t.Fatalf("the record:\n%s", before)
	}
	// Stopped, the board writes the task off as stopped; a service that
	// died at it never did.
	stop()
	<-worked
	if err := os.WriteFile(record, before, 0o644); err != nil {
		t.Fatal(err)
	}
	return data, record, before
}

// TestASecondServiceLeavesTheFirstsTasksAsTheyAre: a service started on the
// data directory of one working on a task, at its address or at another,
// does not start, and leaves the task's record as it was, byte for byte; so
// does one whose address is taken, even when the directory is free; one
// started where a service died takes the task it died at for interrupted.
func TestASecondServiceLeavesTheFirstsTasksAsTheyAre(t *testing.T) {
	data, record, before := runningRecord(t)
	start := func(ctx context.Context, addr string) error {
		return run(ctx, addr, data, "", nil, assistantConfig{}, evaluationConfig{WorkerGroups: 2})
	}
	unchanged := func(name string) {
		t.Helper()
		if after, err := os.ReadFile(record); err != nil || !bytes.Equal(after, before) {
			t.Errorf("%s changed the record:\n%s\nwant\n%s", name, after, before)
		}
	}
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()

	// The first service holds the data directory, and the address taken.
	release, err := lockData(data)
	if err != nil {
		t.Fatal(err)
	}
	for name, addr := range map[string]string{"a second service at its address": taken.Addr().String(), "a second service at another": "127.0.0.1:0"} {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		err := start(ctx, addr)
		cancel()
		if !errors.Is(err, errDataInUse) {
			t.Errorf("%s: %v, want the data directory said in use", name, err)
		}
		unchanged(name)
	}
	release()

	// It died: the directory is free, but its address is taken.
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	err = start(ctx, taken.Addr().String())
	cancel()
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "listen" {
		t.Errorf("a service at an address taken: %v, want it unable to listen", err)
	}
	unchanged("a service at an address taken")

	// Started where it died, a service takes the task for interrupted. Asked
	// over its API, not read from its files, which it replaces as it writes.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()
	ctx, cancel = context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- start(ctx, addr) }()
	id := filepath.Base(filepath.Dir(record))
	deadline := time.Now().Add(testTimeout)
	for {
		var sub taskboard.Submission
		if resp, err := http.Get("http://" + addr + "/api/taskboard/submissions/" + id); err == nil {
			err = json.NewDecoder(resp.Body).Decode(&sub)
			resp.Body.Close()
			if err == nil && len(sub.Tasks) == 1 {
				if task := sub.Tasks[0]; task.State != taskboard.Failed || task.Reason != "the Task Board stopped while the task was at its Evaluation, which did not end" {
					t.Errorf("a service started where one died shows the task %s: %s; want it interrupted", task.State, task.Reason)
				}
				break
			}
		}
		select {
		case err := <-served:
			t.Fatalf("a service started where one died did not run: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("a service started where one died did not serve")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-served; err != nil {
		t.Errorf("the service stopped with %v", err)
	}
}

// TestTheDataDirectoryIsHeldByOneService: a service holds its data directory
// until it lets go, while what merely opens the lock file, such as a sync
// client, keeps no service from holding it.
func TestTheDataDirectoryIsHeldByOneService(t *testing.T) {
	dir := t.TempDir()
	opened, err := os.Create(filepath.Join(dir, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	release, err := lockData(dir)
	if err != nil {
		t.Fatalf("the lock file open elsewhere: %v", err)
	}
	if _, err := lockData(dir); !errors.Is(err, errDataInUse) {
		t.Errorf("held: %v, want it in use", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	again, err := lockData(dir)
	if err != nil {
		t.Fatalf("let go: %v", err)
	}
	again()
}
