package taskpack

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Question is one question of a package: what is asked, how the answer is to
// be given, how hard it is, and its answer when the package has it. How an
// answer is scored is not the package's to decide: it only says, in its task
// set, how its questions are meant to be scored.
type Question struct {
	ID         string
	Question   string
	Guidelines string
	Level      string
	Answer     string // empty when the set has no answers
}

// question is a question as a question file has it, a JSON object a line.
type question struct {
	TaskID     json.RawMessage `json:"task_id"`
	Question   string          `json:"question"`
	Guidelines string          `json:"guidelines"`
	Level      string          `json:"level"`
	Answer     *string         `json:"answer"`
}

// Questions reads the questions of the package in dir's task set at path, and
// refuses a file that does not match the manifest or has not as many as it
// says, a question without its ID or text, or, in a set with answers, one
// without its answer.
func Questions(dir, path string) ([]Question, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	p, err := load(root, dir)
	if err != nil {
		return nil, err
	}
	var set *TaskSet
	for i := range p.Tasks {
		if p.Tasks[i].Path == path {
			set = &p.Tasks[i]
		}
	}
	if set == nil {
		return nil, fmt.Errorf("taskpack: %s has no task set %q", p.Name, path)
	}
	data, err := root.ReadFile(filepath.FromSlash(path))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if err := matches(int64(len(data)), sum[:], p.file(path)); err != nil {
		return nil, fmt.Errorf("taskpack: %s: %s: %w", p.Name, path, err)
	}
	var out []Question
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for n := 1; scanner.Scan(); n++ {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		q, err := read(line, set.Answers)
		if err != nil {
			return nil, fmt.Errorf("taskpack: %s: %s, line %d: %w", p.Name, path, n, err)
		}
		out = append(out, q)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(out) != set.Count {
		return nil, fmt.Errorf("taskpack: %s: %s has %d questions, the manifest says %d", p.Name, path, len(out), set.Count)
	}
	return out, nil
}

func read(line []byte, answers bool) (Question, error) {
	var q question
	if err := json.Unmarshal(line, &q); err != nil {
		return Question{}, err
	}
	id, err := taskID(q.TaskID)
	if err != nil {
		return Question{}, err
	}
	if q.Question == "" {
		return Question{}, errors.New("no question")
	}
	out := Question{ID: id, Question: q.Question, Guidelines: q.Guidelines, Level: q.Level}
	if answers {
		if q.Answer == nil {
			return Question{}, errors.New("no answer, in a set that has its answers")
		}
		out.Answer = *q.Answer
	}
	return out, nil
}

// taskID reads a question's ID, which sets write as a string or a number.
func taskID(raw json.RawMessage) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return s, nil
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		if _, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
			return n.String(), nil
		}
	}
	return "", errors.New("no task_id")
}
