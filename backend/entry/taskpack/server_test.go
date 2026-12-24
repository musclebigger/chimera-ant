package taskpack_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"entry/taskpack"
)

// serve serves the package in dir to a task granted grant, and connects an
// MCP client to it, as an agent's harness would.
func serve(t *testing.T, dir string, grant taskpack.Task) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	toServer, fromClient := io.Pipe()
	toClient, fromServer := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- taskpack.Serve(ctx, dir, grant, toServer, fromServer) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v1"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: toClient, Writer: fromClient}, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		session.Close()
		cancel()
		<-done
	})
	return session
}

func call(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.(*mcp.TextContent).Text)
	}
	return b.String(), res.IsError
}

// TestTheToolsAreServedOverMCP: a task's harness gets the three tools, each
// with a well-formed input schema (a client refuses all the tools for one
// whose properties are not an object), and with them finds out what it may
// use, queries it and reads the documents; what it is not granted, it is
// told it may not.
func TestTheToolsAreServedOverMCP(t *testing.T) {
	s := serve(t, fixture(t, 3, nil), taskpack.Task{Sources: []string{"payments"}})
	list, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		data, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(data, &schema); err != nil || schema.Type != "object" || (schema.Properties != nil && schema.Properties[0] != '{') {
			t.Errorf("%s: input schema %s", tool.Name, data)
		}
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "list_sources,query,read_document" {
		t.Errorf("tools %v", names)
	}
	if got, isErr := call(t, s, "list_sources", nil); isErr || !strings.Contains(got, "任务类型：测试") || !strings.Contains(got, "### 表 payments") || strings.Contains(got, "### 表 rules") || !strings.Contains(got, "significance：0.05") {
		t.Errorf("list_sources: %s", got)
	}
	if got, isErr := call(t, s, "query", map[string]any{"sql": "SELECT merchant, count(*) FROM payments GROUP BY 1 ORDER BY 1"}); isErr || !strings.Contains(got, "m0\t1\nm1\t1\nm2\t1\n") {
		t.Errorf("query: %s", got)
	}
	if got, isErr := call(t, s, "query", map[string]any{"sql": "SELECT * FROM rules"}); !isErr || !strings.Contains(got, "no such table: rules") {
		t.Errorf("a source not granted: %s, error %v", got, isErr)
	}
	if got, isErr := call(t, s, "query", map[string]any{"sql": "DELETE FROM payments"}); !isErr || !strings.Contains(got, "granted are payments") {
		t.Errorf("a write: %s, error %v", got, isErr)
	}
	if got, isErr := call(t, s, "read_document", map[string]any{"name": "manual"}); isErr || !strings.Contains(got, "8.3%") {
		t.Errorf("read_document: %s", got)
	}
}

// TestPackagesArePinned: every file of the packages kept here is downloaded
// from one revision, as its checksum is of one: a branch moves on, and the
// file would no longer match.
func TestPackagesArePinned(t *testing.T) {
	configs, err := filepath.Glob(filepath.Join("..", "packages", "*", "*", "task.toml"))
	if err != nil || len(configs) == 0 {
		t.Fatalf("no package: %v", err)
	}
	pinned := regexp.MustCompile(`^https://huggingface\.co/datasets/[^/]+/[^/]+/resolve/[0-9a-f]{40}/`)
	for _, c := range configs {
		p, err := taskpack.Load(filepath.Dir(c))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Files {
			if !pinned.MatchString(f.URL) {
				t.Errorf("%s: %s is downloaded from %s, not one revision", p.Name, f.Path, f.URL)
			}
		}
	}
}

// TestDABstep: DABstep's development questions are ten scored tasks; on the
// real data, when it has been downloaded (go run ./cmd/fetch dabstep), the
// first opens with every source, each of the rows its metadata says, and is
// answered by a query as its verifier's answer says.
func TestDABstep(t *testing.T) {
	configs, err := filepath.Glob(filepath.Join("..", "packages", "dabstep", "*", "task.toml"))
	if err != nil || len(configs) != 10 {
		t.Fatalf("DABstep's development questions: %d tasks, %v", len(configs), err)
	}
	for _, c := range configs {
		if p, err := taskpack.Load(filepath.Dir(c)); err != nil || !p.Scored || p.Artifact != "/app/answer.txt" {
			t.Errorf("%s: scored %v, artifact %q, %v", c, p.Scored, p.Artifact, err)
		}
	}
	dir := filepath.Join("..", "packages", "dabstep", "task-5")
	if err := taskpack.Verify(dir); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("DABstep is not downloaded (go run ./cmd/fetch dabstep): %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
	p, err := taskpack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.Instruction, "Which issuing country has the highest number of transactions?") {
		t.Errorf("task 5's instruction: %q", p.Instruction)
	}
	answer, err := os.ReadFile(filepath.Join(dir, "tests", "answer.txt"))
	if err != nil || strings.TrimSpace(string(answer)) != "NL" {
		t.Fatalf("task 5's answer: %q, %v", answer, err)
	}
	var every []string
	for _, s := range p.DataSources {
		every = append(every, s.Name)
	}
	env := open(t, dir, taskpack.Task{Sources: every})
	got := query(t, env, "SELECT issuing_country, count(*) AS n FROM payments GROUP BY 1 ORDER BY n DESC LIMIT 1")
	if !strings.Contains(got, "\nNL\t") {
		t.Errorf("which issuing country has the most transactions: %s", got)
	}
}
