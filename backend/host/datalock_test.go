package main

import (
	"bytes"
	"context"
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

// TestASecondServiceLeavesTheFirstsTasksAsTheyAre: while a service works on
// a task, a second started on its data directory, at its address or at
// another, does not start, and leaves the task's record as it was, byte for
// byte; once the first is gone, a service started on the data directory
// takes the task for interrupted, as a restart does.
func TestASecondServiceLeavesTheFirstsTasksAsTheyAre(t *testing.T) {
	data := t.TempDir()
	board, err := taskboard.Open(filepath.Join(data, "taskboard"), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := board.Submit(context.Background(), taskPack(t), "", "alice")
	if err != nil {
		t.Fatal(err)
	}
	// The first service: it holds the data directory and its address, and
	// works on the task.
	release, err := lockData(data)
	if err != nil {
		t.Fatal(err)
	}
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	work, stopWork := context.WithCancel(context.Background())
	w := working{running: make(chan struct{})}
	worked := make(chan error, 1)
	go func() { worked <- board.Run(work, w) }()
	<-w.running
	record := filepath.Join(data, "taskboard", sub.ID, "submission.json")
	before, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(before, []byte(`"state": "running"`)) {
		t.Fatalf("the record before:\n%s", before)
	}

	for name, addr := range map[string]string{"at its address": first.Addr().String(), "at another": "127.0.0.1:0"} {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		err := run(ctx, addr, data, "", nil, assistantConfig{}, evaluationConfig{WorkerGroups: 2})
		cancel()
		if err == nil {
			t.Errorf("a second service %s started", name)
		}
		if name == "at another" && !errors.Is(err, errDataInUse) {
			t.Errorf("a second service %s: %v, want the data directory said in use", name, err)
		}
		if after, err := os.ReadFile(record); err != nil || !bytes.Equal(after, before) {
			t.Errorf("a second service %s changed the record:\n%s\nwant\n%s", name, after, before)
		}
	}

	// The first service goes; one started after it takes the task it worked
	// on for interrupted.
	stopWork()
	<-worked
	first.Close()
	release()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		served <- run(ctx, "127.0.0.1:0", data, "", nil, assistantConfig{}, evaluationConfig{WorkerGroups: 2})
	}()
	deadline := time.Now().Add(testTimeout)
	for {
		if after, _ := os.ReadFile(record); bytes.Contains(after, []byte(`"state": "failed"`)) {
			break
		}
		select {
		case err := <-served:
			t.Fatalf("the service started after the first went did not run: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the service started after the first went did not take its task for interrupted")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-served; err != nil {
		t.Errorf("the service stopped with %v", err)
	}
}
