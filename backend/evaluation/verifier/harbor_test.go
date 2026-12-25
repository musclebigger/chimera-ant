package verifier_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"evaluation/verifier"
)

// The test binary stands in for the harbor command when fakeHarbor says how
// it behaves: it checks the job it is given as Harbor would use it, and
// keeps the trial's result the way Harbor does.
const fakeHarbor = "FUWALLS_FAKE_HARBOR"

// As docker, it lists containers of the projects dockerProjects names, and
// notes each project it is told to take down in the file dockerLog names.
const (
	dockerProjects = "FUWALLS_FAKE_DOCKER_PROJECTS"
	dockerNetworks = "FUWALLS_FAKE_DOCKER_NETWORKS" // the projects of networks, likewise
	dockerLog      = "FUWALLS_FAKE_DOCKER_LOG"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeHarbor); mode != "" {
		run := harbor
		if len(os.Args) > 1 && os.Args[1] != "run" {
			run = docker
		}
		if err := run(mode, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "fake harbor:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// harbor is the fake harbor command. Run as `harbor run -c <job> -y`, it
// rewards the answer 1 if it is "NL", and 0 otherwise, unless mode says to
// fail some way.
func harbor(mode string, args []string) error {
	if len(args) != 4 || args[0] != "run" || args[1] != "-c" || args[3] != "-y" {
		return fmt.Errorf("arguments %q", args)
	}
	data, err := os.ReadFile(args[2])
	if err != nil {
		return err
	}
	var job struct {
		Name   string `json:"job_name"`
		Jobs   string `json:"jobs_dir"`
		Trials int    `json:"n_concurrent_trials"`
		Tasks  []struct {
			Path string `json:"path"`
		} `json:"tasks"`
		Agents []struct {
			ImportPath string            `json:"import_path"`
			Kwargs     map[string]string `json:"kwargs"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(data, &job); err != nil {
		return err
	}
	if len(job.Tasks) != 1 || len(job.Agents) != 1 || job.Agents[0].ImportPath != "fuwalls_deliver:Deliver" || job.Trials != 1 {
		return fmt.Errorf("job %s", data)
	}
	if !filepath.IsAbs(job.Tasks[0].Path) || !filepath.IsAbs(job.Jobs) {
		return fmt.Errorf("job %s: Harbor runs elsewhere; paths are absolute", data)
	}
	if _, err := os.Stat(filepath.Join(job.Tasks[0].Path, "task.toml")); err != nil {
		return err
	}
	agent, err := os.ReadFile(filepath.Join(os.Getenv("PYTHONPATH"), "fuwalls_deliver.py"))
	if err != nil || !strings.Contains(string(agent), "class Deliver(BaseAgent)") {
		return fmt.Errorf("the agent is not importable from PYTHONPATH: %v", err)
	}
	kw := job.Agents[0].Kwargs
	if kw["artifact"] != "/app/answer.txt" {
		return fmt.Errorf("artifact %q", kw["artifact"])
	}
	answer, err := os.ReadFile(kw["answer"])
	if err != nil {
		return err
	}
	if mode == "hang" {
		// Its trial has begun, its containers up, when it is ended.
		if err := os.MkdirAll(filepath.Join(job.Jobs, job.Name, "Task-5__AbC"), 0o755); err != nil {
			return err
		}
		time.Sleep(time.Minute)
	}
	if mode == "crash" {
		return errors.New("docker is not running")
	}
	reward := 0.0
	if string(answer) == "NL" {
		reward = 1
	}
	result := map[string]any{"verifier_result": map[string]any{"rewards": map[string]any{"reward": reward}}, "exception_info": nil}
	switch mode {
	case "exception":
		result = map[string]any{"verifier_result": nil, "exception_info": map[string]any{
			"exception_type": "VerifierTimeoutError", "exception_message": "the verifier timed out"}}
	case "no-result":
		result["verifier_result"] = nil
	case "other-key":
		result["verifier_result"] = map[string]any{"rewards": map[string]any{"accuracy": 1}}
	}
	trial := filepath.Join(job.Jobs, job.Name, "task__abc")
	if err := os.MkdirAll(trial, 0o755); err != nil {
		return err
	}
	data, _ = json.Marshal(result)
	return os.WriteFile(filepath.Join(trial, "result.json"), data, 0o644)
}

// docker is the fake docker command.
func docker(_ string, args []string) error {
	switch {
	case len(args) > 0 && args[0] == "ps":
		if os.Getenv(dockerProjects) == "fail" {
			return errors.New("cannot list containers")
		}
		fmt.Print(strings.ReplaceAll(os.Getenv(dockerProjects), ",", "\n"))
		return nil
	case len(args) > 1 && args[0] == "network" && args[1] == "ls":
		if os.Getenv(dockerNetworks) == "fail" {
			return errors.New("cannot list networks")
		}
		fmt.Print(strings.ReplaceAll(os.Getenv(dockerNetworks), ",", "\n"))
		return nil
	case len(args) == 6 && args[0] == "compose" && args[1] == "-p" && args[3] == "down":
		f, err := os.OpenFile(os.Getenv(dockerLog), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = fmt.Fprintln(f, args[2])
		return err
	}
	return fmt.Errorf("docker arguments %q", args)
}

func task(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "task.toml"), []byte("[task]\nname = \"fixture/a\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fake(t *testing.T, mode string) verifier.Harbor {
	t.Helper()
	t.Setenv(fakeHarbor, mode)
	return verifier.Harbor{Command: os.Args[0], Jobs: t.TempDir()}
}

func TestTheVerifierScoresTheAnswerAsGiven(t *testing.T) {
	h := fake(t, "score")
	dir := task(t)
	for answer, want := range map[string]float64{"NL": 1, "NL\n": 0, "BE": 0, "": 0} {
		got, err := h.Verify(context.Background(), dir, "/app/answer.txt", answer)
		if err != nil || got != want {
			t.Errorf("answer %q: reward %v, %v; want %v", answer, got, err, want)
		}
	}
	jobs, _ := os.ReadDir(h.Jobs)
	if len(jobs) != 4 {
		t.Errorf("%d jobs kept, want one for each answer scored", len(jobs))
	}
}

func TestAVerifierWithoutARewardIsAnError(t *testing.T) {
	for mode, want := range map[string]string{
		"exception": "VerifierTimeoutError",
		"no-result": "no result",
		"other-key": "no reward",
		"crash":     "docker is not running",
	} {
		got, err := fake(t, mode).Verify(context.Background(), task(t), "/app/answer.txt", "NL")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: reward %v, %v; want an error saying %q", mode, got, err, want)
		}
	}
	if _, err := (verifier.Harbor{Jobs: t.TempDir()}).Verify(context.Background(), task(t), "/app/answer.txt", "NL"); err == nil {
		t.Error("scored without a harbor command")
	}
}

func TestTheVerifierEndsWithItsContext(t *testing.T) {
	h := fake(t, "hang")
	h.Docker = os.Args[0]
	log := filepath.Join(t.TempDir(), "down.log")
	t.Setenv(dockerLog, log)
	// Harbor's projects for the trial, one of them listed for each of its containers, and another's.
	t.Setenv(dockerProjects, "task-5__abc__env,task-5__abc__env,task-5__abc-verifier,task-50__xyz__env")
	// And a project of the trial with a network made, but no container yet.
	t.Setenv(dockerNetworks, "task-5__abc__env,task-5__abc__verifier__1,other_default")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	if _, err := h.Verify(ctx, task(t), "/app/answer.txt", "NL"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Verify: %v, want the context's end", err)
	}
	if d := time.Since(started); d > 30*time.Second {
		t.Errorf("Verify took %s after its context ended", d)
	}
	down, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Fields(string(down)), []string{"task-5__abc__env", "task-5__abc-verifier", "task-5__abc__verifier__1"}; !slices.Equal(got, want) {
		t.Errorf("took down %q, want the trial's projects once each, %q", got, want)
	}
}

// TestWhatOneListFindsIsRemovedWhenTheOtherFails: either list of docker's
// failing, the trial's projects the other finds are removed, and Verify says
// what could not be listed.
func TestWhatOneListFindsIsRemovedWhenTheOtherFails(t *testing.T) {
	for _, c := range []struct{ containers, networks, says string }{
		{"task-5__abc__env", "fail", "docker network ls"},
		{"fail", "task-5__abc__env", "docker ps -a"},
	} {
		h := fake(t, "hang")
		h.Docker = os.Args[0]
		log := filepath.Join(t.TempDir(), "down.log")
		t.Setenv(dockerLog, log)
		t.Setenv(dockerProjects, c.containers)
		t.Setenv(dockerNetworks, c.networks)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := h.Verify(ctx, task(t), "/app/answer.txt", "NL")
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s failing: Verify: %v, want the context's end and what could not be listed", c.says, err)
		}
		if down, _ := os.ReadFile(log); strings.TrimSpace(string(down)) != "task-5__abc__env" {
			t.Errorf("%s failing: took down %q, want the project the other list found", c.says, down)
		}
	}
}

// TestHarborScoresDABstep runs the real harbor command, which
// FUWALLS_HARBOR names, on DABstep's question 5, its data fetched (go run
// ./cmd/fetch in backend/entry): the right answer is rewarded 1, a wrong one
// 0. It needs Docker.
func TestHarborScoresDABstep(t *testing.T) {
	command := os.Getenv("FUWALLS_HARBOR")
	if command == "" {
		t.Skip("FUWALLS_HARBOR does not name the harbor command")
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "entry", "packages", "dabstep", "task-5"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "environment", "context", "payments.csv")); err != nil {
		t.Fatalf("DABstep's data is not fetched: %v", err)
	}
	h := verifier.Harbor{Command: command, Jobs: t.TempDir()}
	for answer, want := range map[string]float64{"NL": 1, "BE": 0} {
		got, err := h.Verify(context.Background(), dir, "/app/answer.txt", answer)
		if err != nil || got != want {
			t.Errorf("answer %q: reward %v, %v; want %v", answer, got, err, want)
		}
	}
}
