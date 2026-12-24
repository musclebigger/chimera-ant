package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"knowledge/semantic"
)

// knowledgeBase writes a knowledge database whose semantic layer holds one
// node, and returns where it is and the version that node is at.
func knowledgeBase(t *testing.T) (string, runtime.Version) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	store, err := knowledgesql.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	defer rt.Close()
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "issuing_country", Version: "sha256:ab"}
	if err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}, "W1", "T1",
		[]production.Candidate{{ID: "c1", Kind: semantic.Fact, Statement: "NL issues the most", Fields: []production.Field{field}}},
		production.Acceptance{Task: "T1", Worker: "worker-1", By: "lead"}); err != nil {
		t.Fatal(err)
	}
	receipt, err := rt.Submit(ctx, semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "organizer"}, runtime.ChangeRequest{
		Run: "R1", Key: "k", Base: runtime.InitialVersion, Reason: "organize", Ops: []semantic.Op{
			semantic.CreateDomain{ID: "D-pay", Name: "payments"},
			semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Fact, Statement: "NL issues the most", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	return path, receipt.Request.Version
}

// TestTheServiceServesTaskAgentsTheSemanticLayer: started as
// knowledge-tools, the service serves the semantic layer of a knowledge
// database at a version over MCP, counting the asks and those that read it,
// and changes nothing of the database; it serves nothing without each of its
// required flags, nor a database never made.
func TestTheServiceServesTaskAgentsTheSemanticLayer(t *testing.T) {
	db, v := knowledgeBase(t)
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	counts := t.TempDir()
	usage, reads := filepath.Join(counts, "asks"), filepath.Join(counts, "reads")
	args := []string{"-knowledge", db, "-version", fmt.Sprint(v), "-max-asks", "1", "-usage", usage}
	toServer, toolsIn := io.Pipe()
	toolsOut, fromServer := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveKnowledge(append(args, "-reads", reads), toServer, fromServer) }()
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
	if got := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"semantic_find","arguments":{"q":"NL"}}}`); !strings.Contains(got, "N1 [fact] NL issues the most") || strings.Contains(got, `"isError":true`) {
		t.Errorf("finding NL: %s", got)
	}
	if got := ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"semantic_overview","arguments":{}}}`); !strings.Contains(got, `"isError":true`) {
		t.Errorf("an ask past the most: %s", got)
	}
	toolsIn.Close()
	if err := <-done; err != nil {
		t.Errorf("serving ended, its input ended, with %v", err)
	}
	if n, _ := os.ReadFile(reads); string(n) != "1" {
		t.Errorf("reads counted %q, want 1", n)
	}
	if after, _ := os.ReadFile(db); string(after) != string(before) {
		t.Error("serving the knowledge database changed it")
	}
	never := append([]string{"-knowledge", filepath.Join(t.TempDir(), "none.db")}, args[2:]...)
	if err := serveKnowledge(never, io.NopCloser(strings.NewReader("")), nopWriter{io.Discard}); err == nil {
		t.Error("served a database never made")
	}
	for i := 0; i < len(args); i += 2 {
		without := append(append([]string{}, args[:i]...), args[i+2:]...)
		if err := serveKnowledge(without, io.NopCloser(strings.NewReader("")), nopWriter{io.Discard}); err == nil {
			t.Errorf("served without %s", args[i])
		}
	}
}
