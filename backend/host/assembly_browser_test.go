package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestE2EAssemblyEditorBrowser lays out, in the actual editor and from
// nothing, the assembly of Semantic Agents the tests describe, and a copy of
// it missing a topic; the host holds what was laid out, both are published,
// and the Evaluation starts on the former alone. Neither is test-run. An
// agent's assembly is edited, test-run, its agent scripted, and published as
// ever. No model is called.
func TestE2EAssemblyEditorBrowser(t *testing.T) {
	if os.Getenv("FUWALLS_BROWSER") == "" {
		t.Skip("FUWALLS_BROWSER enables the Edge browser regression; build frontend first")
	}
	f, s, cfg := evaluationFixture(t)
	dir := runDir(t)
	want := conventionalSemantic()
	laidOut, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	specPath := filepath.Join(dir, "semantic.json")
	if err := os.WriteFile(specPath, laidOut, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	startScript(t, ctx, dir, "assembly-e2e.mjs", f.url, specPath, f.workspace, dir).passed(t, ctx)

	var made struct{ Semantic, Missing, Ordinary string }
	if err := loadJSON(filepath.Join(dir, "result.json"), &made); err != nil {
		t.Fatal(err)
	}
	read := func(id string) assembly {
		t.Helper()
		var a assembly
		f.expect(http.StatusOK, "GET", "/api/assemblies/"+id, nil, &a)
		if a.Status != statusPublished {
			t.Errorf("%s is %s", a.Name, a.Status)
		}
		return a
	}
	if got := read(made.Semantic).Spec; !reflect.DeepEqual(got, want) {
		t.Errorf("the host holds %+v, want %+v", got, want)
	}
	delete(want.Collaboration.Topics, "tasks.verify")
	if got := read(made.Missing).Spec; !reflect.DeepEqual(got, want) {
		t.Errorf("of the copy, the host holds %+v, want %+v", got, want)
	}
	if h := read(made.Ordinary).Spec.Harnesses["agent"]; h.Kind != "editor" || h.Credential != "local" || h.Model != "m2" {
		t.Errorf("the agent's assembly holds %+v", h)
	}

	cfg.Semantic = made.Semantic
	if e, err := s.evaluation(cfg); err != nil || e == nil {
		t.Errorf("the Evaluation on what was laid out: %v, %v", e, err)
	}
	cfg.Semantic = made.Missing
	if _, err := s.evaluation(cfg); err == nil || !strings.Contains(err.Error(), `no topic "tasks.verify" for task verify`) {
		t.Errorf("the Evaluation on the copy missing a topic: %v", err)
	}

	f.startTest(http.StatusBadRequest, made.Semantic, map[string]any{"input": "go"})
	var runs []testRun
	f.expect(http.StatusOK, "GET", "/api/test-runs?assembly="+made.Semantic, nil, &runs)
	if len(runs) > 0 {
		t.Errorf("test runs of Semantic Agents: %+v", runs)
	}
	f.expect(http.StatusOK, "GET", "/api/test-runs?assembly="+made.Ordinary, nil, &runs)
	if len(runs) != 1 || runs[0].State != "succeeded" {
		t.Errorf("test runs of the agent's assembly: %+v", runs)
	}
}
