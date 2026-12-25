// Package verifier scores an answer by its task's own verifier, the way
// Harbor does: in the task's environment, in Docker, the answer delivered at
// the task's artifact, the verifier's tests/ run on it, and its reward read.
package verifier

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// deliver is the Harbor agent that delivers the answer, the module
// fuwalls_deliver.
//
//go:embed fuwalls_deliver.py
var deliver []byte

// Harbor runs the harbor command, Harbor's CLI, to score answers. The machine
// it runs on has Docker, and the harbor command can import Harbor's agents.
type Harbor struct {
	Command string // the harbor executable
	// Docker is the docker executable, "docker" if empty: Verify removes
	// with it what a harbor command it ended left running.
	Docker string
	// Jobs is where Harbor keeps a job for every answer scored, with the
	// verifier's output, for whoever wants to see how it scored.
	Jobs string
}

// Verify delivers answer at artifact in the environment of the Harbor task in
// dir, runs the task's verifier on it, and returns its reward. A verifier
// that does not end, or ends without a reward, is an error, not a reward of
// zero. Verify ends the harbor command when ctx ends, and then removes the
// containers and networks it left: ended at once, harbor cannot stop them
// itself.
func (h Harbor) Verify(ctx context.Context, dir, artifact, answer string) (float64, error) {
	if h.Command == "" || h.Jobs == "" {
		return 0, errors.New("verifier: Harbor needs its command and where to keep its jobs")
	}
	work, err := os.MkdirTemp("", "fuwalls-verify-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(work)
	jobs, err := filepath.Abs(h.Jobs)
	if err != nil {
		return 0, err
	}
	task, err := filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	answerFile := filepath.Join(work, "answer")
	agents := filepath.Join(work, "agents")
	config := filepath.Join(work, "job.json")
	name := jobName()
	job, err := json.Marshal(map[string]any{
		"job_name":            name,
		"jobs_dir":            jobs,
		"quiet":               true,
		"n_concurrent_trials": 1,
		"tasks":               []any{map[string]any{"path": task}},
		"agents": []any{map[string]any{
			"import_path": "fuwalls_deliver:Deliver",
			"kwargs":      map[string]any{"answer": answerFile, "artifact": artifact},
		}},
	})
	if err != nil {
		return 0, err
	}
	err = errors.Join(
		os.WriteFile(answerFile, []byte(answer), 0o644),
		os.Mkdir(agents, 0o755),
		os.WriteFile(filepath.Join(agents, "fuwalls_deliver.py"), deliver, 0o644),
		os.WriteFile(config, job, 0o644),
	)
	if err != nil {
		return 0, err
	}
	cmd := exec.CommandContext(ctx, h.Command, "run", "-c", config, "-y")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "PYTHONPATH="+agents)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return 0, errors.Join(context.Cause(ctx), h.clean(filepath.Join(jobs, name)))
	}
	reward, err := readReward(filepath.Join(jobs, name))
	if err != nil {
		if runErr != nil {
			err = fmt.Errorf("%w (harbor: %v: %s)", err, runErr, tail(out.String()))
		}
		return 0, fmt.Errorf("verifier: %s: %w", task, err)
	}
	return reward, nil
}

// clean removes the Docker Compose projects of the trials of the job in dir:
// Harbor names each project of a trial after it, beginning with its name.
func (h Harbor) clean(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil // ended before its trial began
	}
	if err != nil {
		return err
	}
	var trials []string
	for _, e := range entries {
		if e.IsDir() {
			trials = append(trials, composeName(e.Name()))
		}
	}
	if len(trials) == 0 {
		return nil
	}
	docker := h.Docker
	if docker == "" {
		docker = "docker"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// A project is found by its containers, or, made before any of them, by
	// its networks.
	var projects []string
	var problems []error
	for _, list := range [][]string{{"ps", "-a"}, {"network", "ls"}} {
		out, err := exec.CommandContext(ctx, docker, append(list, "--filter", "label=com.docker.compose.project",
			"--format", `{{.Label "com.docker.compose.project"}}`)...).Output()
		if err != nil {
			// What the other list finds is still removed.
			problems = append(problems, fmt.Errorf("verifier: listing what harbor left running (docker %s): %w", strings.Join(list, " "), err))
			continue
		}
		projects = append(projects, strings.Fields(string(out))...)
	}
	done := map[string]bool{}
	for _, project := range projects {
		if done[project] || !slices.ContainsFunc(trials, func(t string) bool { return strings.HasPrefix(project, t) }) {
			continue
		}
		done[project] = true
		if out, err := exec.CommandContext(ctx, docker, "compose", "-p", project, "down", "--volumes", "--remove-orphans").CombinedOutput(); err != nil {
			problems = append(problems, fmt.Errorf("verifier: removing %s, which harbor left running: %w: %s", project, err, tail(string(out))))
		}
	}
	return errors.Join(problems...)
}

// composeName is name as Harbor makes a Docker Compose project's name of it.
func composeName(name string) string {
	name = strings.ToLower(name)
	if name == "" || !isAlnum(name[0]) {
		name = "0" + name
	}
	b := []byte(name)
	for i, c := range b {
		if !isAlnum(c) && c != '-' && c != '_' {
			b[i] = '-'
		}
	}
	return string(b)
}

func isAlnum(c byte) bool { return 'a' <= c && c <= 'z' || '0' <= c && c <= '9' }

// readReward reads the reward of the one trial of the job in dir.
func readReward(dir string) (float64, error) {
	trials, err := filepath.Glob(filepath.Join(dir, "*", "result.json"))
	if err != nil {
		return 0, err
	}
	if len(trials) != 1 {
		return 0, fmt.Errorf("the job in %s has %d trials' results, not 1", dir, len(trials))
	}
	data, err := os.ReadFile(trials[0])
	if err != nil {
		return 0, err
	}
	var r struct {
		Verifier *struct {
			Rewards map[string]float64 `json:"rewards"`
		} `json:"verifier_result"`
		Exception *struct {
			Type    string `json:"exception_type"`
			Message string `json:"exception_message"`
		} `json:"exception_info"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return 0, fmt.Errorf("%s: %w", trials[0], err)
	}
	if r.Exception != nil {
		return 0, fmt.Errorf("the trial failed: %s: %s (%s)", r.Exception.Type, r.Exception.Message, trials[0])
	}
	if r.Verifier == nil {
		return 0, fmt.Errorf("the verifier gave no result (%s)", trials[0])
	}
	reward, ok := r.Verifier.Rewards["reward"]
	if !ok {
		return 0, fmt.Errorf("the verifier gave no reward (%s)", trials[0])
	}
	return reward, nil
}

// jobName names a job of its own.
func jobName() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return "fuwalls-" + hex.EncodeToString(b[:])
}

// tail is the end of what the harbor command said, enough to say why it
// failed.
func tail(s string) string {
	const most = 2000
	s = strings.TrimSpace(s)
	if len(s) > most {
		s = "…" + s[len(s)-most:]
	}
	return s
}
