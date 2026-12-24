package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// taskPack writes a package of two data sources, a and b, a Harbor task,
// into a directory of its own.
func taskPack(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"a.csv": "x\n1\n2\n", "b.csv": "y\n3\n"}
	config := `artifacts = ["/app/answer.txt"]

[task]
name = "pack/sums"

[metadata.fuwalls]
task_type = "测试"

[metadata.fuwalls.compute]
query_timeout_seconds = 5
max_rows = 10
max_result_bytes = 1000
max_queries = 10

[[metadata.fuwalls.data_sources]]
name = "a"
path = "a.csv"
rows = 2

[[metadata.fuwalls.data_sources]]
name = "b"
path = "b.csv"
rows = 1
`
	if err := os.MkdirAll(filepath.Join(dir, "environment"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.csv", "b.csv"} {
		if err := os.WriteFile(filepath.Join(dir, "environment", name), []byte(files[name]), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(files[name]))
		config += fmt.Sprintf("\n[[metadata.fuwalls.files]]\npath = %q\nsize = %d\nsha256 = %q\n", name, len(files[name]), hex.EncodeToString(sum[:]))
	}
	for name, text := range map[string]string{"task.toml": config, "instruction.md": "What is the sum of x?\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestTheServiceServesATaskItsPackage: started as taskpack-tools, the
// service serves a task its package's tools over MCP, granting it the data
// sources named and no other; it serves nothing without a package and a
// grant.
func TestTheServiceServesATaskItsPackage(t *testing.T) {
	dir := taskPack(t)
	toServer, toolsIn := io.Pipe()
	toolsOut, fromServer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := serveTaskPack([]string{"-package", dir, "-grant", "a"}, toServer, fromServer)
		// Ended, as on an error, it is asked and answers no more.
		toServer.Close()
		fromServer.Close()
		done <- err
	}()
	answers := bufio.NewScanner(toolsOut)
	ask := func(line string) string {
		t.Helper()
		if _, err := io.WriteString(toolsIn, line+"\n"); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, `"id"`) {
			if !answers.Scan() {
				t.Fatalf("no answer to %s: %v", line, answers.Err())
			}
			return answers.Text()
		}
		return ""
	}
	ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	ask(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if got := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"query","arguments":{"sql":"SELECT sum(x) FROM a"}}}`); !strings.Contains(got, `3\n`) || strings.Contains(got, `"isError":true`) {
		t.Errorf("a granted source: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"query","arguments":{"sql":"SELECT * FROM b"}}}`); !strings.Contains(got, `"isError":true`) {
		t.Errorf("a source not granted: %s", got)
	}
	toolsIn.Close()
	if err := <-done; err != nil {
		t.Errorf("serving ended, its input ended, with %v", err)
	}
	for _, args := range [][]string{nil, {"-package", dir}, {"-grant", "a"}, {"-package", dir, "-grant", "c"}} {
		if err := serveTaskPack(args, io.NopCloser(strings.NewReader("")), nopWriter{io.Discard}); err == nil {
			t.Errorf("%s: served", fmt.Sprint(args))
		}
	}
}

type nopWriter struct{ io.Writer }

func (nopWriter) Close() error { return nil }
