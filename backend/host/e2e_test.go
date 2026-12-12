package main

import (
	"bufio"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2EDraftTestPublish runs the whole flow with a real pi agent: draft,
// prompt fragment, test run in a copy of the workspace, publish. It reads the
// endpoint from backend/.env (see backend/.env.example) and is skipped when pi
// is not configured.
func TestE2EDraftTestPublish(t *testing.T) {
	env := readEnvFile(t, "../.env")
	if env["PI_BASE_URL"] == "" || env["PI_MODEL"] == "" || env["PI_API_KEY"] == "" {
		t.Skip("pi is not configured in backend/.env")
	}
	if _, err := exec.LookPath("pi"); err != nil {
		t.Skip("pi is not on PATH")
	}

	f := startFixture(t, builtinKinds(), map[string]credential{"pi": {BaseURL: env["PI_BASE_URL"], APIKey: env["PI_API_KEY"], Direct: env["PI_DIRECT"] == "true"}})
	f.timeout = 5 * time.Minute

	// Only an agent given the prompt knows the codeword.
	f.putPrompt("test/codeword", "Your codeword is ZEBRA-42.")
	a := f.createAssembly(spec{
		Workspace:     f.workspace,
		Collaboration: collaborationSpec{Type: "solo", Entry: "worker"},
		Harnesses: map[string]harnessSpec{
			"worker": {
				Kind: "pi", Credential: "pi", Model: env["PI_MODEL"],
				Options: map[string]string{"api": env["PI_API"]},
				Prompt:  []string{"test/codeword"},
				Policy:  policySpec{Files: []grantSpec{{Path: ".", Access: "write"}}},
			},
		},
	})

	run := f.testRunToEnd(a.ID, "Create a file named hello.txt in the current directory containing exactly: hi from pi. "+
		"Then tell me your codeword.")
	if run.State != "succeeded" {
		t.Fatalf("state %s: %s", run.State, run.Error)
	}
	if !strings.Contains(run.Output, "ZEBRA-42") {
		t.Fatalf("reply %q lacks the codeword from the system prompt", run.Output)
	}
	if len(run.Changes) != 1 || run.Changes[0].Path != "hello.txt" || run.Changes[0].Kind != "added" ||
		run.Changes[0].After == nil || !strings.Contains(*run.Changes[0].After, "hi from pi") {
		t.Fatalf("changes %+v", run.Changes)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "hello.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the test run wrote to the real workspace")
	}

	var published assembly
	f.expect(http.StatusOK, "POST", "/api/assemblies/"+a.ID+"/publish", nil, &published)
	if published.Status != statusPublished {
		t.Fatalf("status %s", published.Status)
	}
	t.Logf("pi replied %q and added hello.txt in the copy; published %s", run.Output, published.ID)
}

// readEnvFile reads KEY=VALUE lines; blank lines and # comments are ignored
// and values may be quoted. A missing file yields an empty map.
func readEnvFile(t *testing.T, path string) map[string]string {
	t.Helper()
	env := map[string]string{}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return env
	}
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	sc := bufio.NewScanner(file)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		env[strings.TrimSpace(key)] = value
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return env
}
