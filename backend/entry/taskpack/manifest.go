// Package taskpack is the external test task package (blueprint object 52):
// a test task together with the execution environment it brings. The agents
// assembled to work on it bring none of that themselves: the package says
// what task type it is, which data sources there are and what their fields
// mean, how much one may compute on them, the task's parameters, the
// question, and the verifier that scores its answer; it lets a task query
// the data sources it is granted, read-only, where the data lives (see Env),
// served to an agent's harness as tools over MCP (see Serve).
//
// A package is a Harbor task: a directory with instruction.md, what is asked;
// task.toml, Harbor's configuration of the task, whose metadata keeps, in its
// fuwalls table, what the agents need of its environment (see Package), and
// whatever else Harbor's tasks keep there; environment/, the files an
// agent may see; and, when the task is scored, tests/, its verifier, which
// with solution/, its reference solution, is never the agents' to see. Every
// file of the environment the agents read is listed in the metadata with its
// checksum, and, when it is not kept with the task, where to download it:
// Fetch downloads those.
package taskpack

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Package is what a task package says of itself: its name, what is asked,
// where the answer is delivered and whether it is scored, from the Harbor
// task, with its difficulty, as Harbor's metadata has it; and, from the
// fuwalls table of that metadata, [metadata.fuwalls], its task type and the
// execution environment it brings. The paths of that table are in the task's
// environment/ directory.
type Package struct {
	Name        string `toml:"-"` // the task's name, org/name, as task.toml's [task] has it
	Instruction string `toml:"-"` // instruction.md: what is asked, and how the answer is to be given
	Artifact    string `toml:"-"` // the one path the answer is delivered at, as task.toml's artifacts have it
	Scored      bool   `toml:"-"` // whether the task has a verifier, tests/; one without is answered blind
	Level       string `toml:"-"` // its difficulty, metadata's difficulty, as Harbor's tasks give it

	TaskType string `toml:"task_type"` // required: it decides which prompts and Skills a task is worked with
	Summary  string `toml:"summary"`

	DataSources []Source       `toml:"data_sources"`
	Documents   []Document     `toml:"documents"`
	Compute     Compute        `toml:"compute"`
	Parameters  map[string]any `toml:"parameters"` // the task's parameters, such as a significance level

	Source      string `toml:"source"`
	License     string `toml:"license"`
	Attribution string `toml:"attribution"`
	Files       []File `toml:"files"`
}

// Source is a data source: a CSV file with a header row, or a JSON array of
// objects, queried as a table of its name.
type Source struct {
	Name        string `toml:"name"`
	Path        string `toml:"path"`
	Kind        string `toml:"kind"`
	Rows        int    `toml:"rows"`
	Dictionary  string `toml:"dictionary"` // a document saying what its fields mean
	Description string `toml:"description"`
}

// Document is a document of the package, such as a manual the questions'
// terms are defined by.
type Document struct {
	Path        string `toml:"path"`
	Description string `toml:"description"`
}

// Compute is how much one task may compute on the data: how long one query
// may run, how many rows and bytes it brings back (the rest are counted or
// cut, not returned, so that a query brings back results, not the data), and
// how many queries the task may run in all.
type Compute struct {
	QueryTimeoutSeconds int `toml:"query_timeout_seconds"`
	MaxRows             int `toml:"max_rows"`
	MaxResultBytes      int `toml:"max_result_bytes"`
	MaxQueries          int `toml:"max_queries"`
}

// File is one file of a package's environment: its path in the environment
// directory, slash-separated, where to download it when it is not kept with
// the task, its size and its SHA-256.
type File struct {
	Path   string `toml:"path"`
	URL    string `toml:"url"` // empty when the file is kept with the task
	Size   int64  `toml:"size"`
	SHA256 string `toml:"sha256"`
}

// The files and directories of the Harbor task a package is.
const (
	configFile      = "task.toml"
	instructionFile = "instruction.md"
	environmentDir  = "environment"
	testsDir        = "tests"
	testScript      = "tests/test.sh"
	solutionDir     = "solution"
)

var (
	taskName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*/[a-zA-Z0-9][a-zA-Z0-9._-]*$`) // as Harbor names a task
	tableName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Load reads the package in dir, and refuses one that is not whole: a task
// without its name, its instruction, its environment, the one artifact its
// answer is delivered at or its task type; a verifier without its script; a data
// source, document or dictionary that is not among its files (and so cannot
// be checked); a file outside the environment, or holding what the verifier
// or the solution holds; or a compute limit not set.
func Load(dir string) (Package, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Package{}, err
	}
	defer root.Close()
	return load(root, dir)
}

// openTask reads the package in dir, and opens its environment, through
// which every file of the package is read and written, so that none is
// reached outside the environment, as through a link in it to elsewhere.
func openTask(dir string) (*os.Root, Package, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, Package{}, err
	}
	defer root.Close()
	p, err := load(root, dir)
	if err != nil {
		return nil, Package{}, err
	}
	env, err := root.OpenRoot(environmentDir)
	if err != nil {
		return nil, Package{}, fmt.Errorf("taskpack: %s: %w", p.Name, err)
	}
	return env, p, nil
}

// config is what a package reads of its task.toml; Harbor's other settings
// are Harbor's.
type config struct {
	Task *struct {
		Name string `toml:"name"`
	} `toml:"task"`
	Metadata struct {
		Fuwalls    Package `toml:"fuwalls"`
		Difficulty any     `toml:"difficulty"`
	} `toml:"metadata"`
	Artifacts []any `toml:"artifacts"`
	Steps     []any `toml:"steps"`
}

// load reads the package in dir, opened as root.
func load(root *os.Root, dir string) (Package, error) {
	where := filepath.Join(dir, configFile)
	data, err := root.ReadFile(configFile)
	if err != nil {
		return Package{}, err
	}
	var c config
	md, err := toml.Decode(string(data), &c)
	if err != nil {
		return Package{}, fmt.Errorf("taskpack: %s: %w", where, err)
	}
	var problems []error
	// Metadata is any task's to keep what it will in; the fuwalls table is
	// read whole, a key it does not know a mistake. Its parameters are the
	// task's own, however deep: the decoder does not count the keys of a
	// table among them as read.
	for _, k := range md.Undecoded() {
		if len(k) > 2 && k[0] == "metadata" && k[1] == "fuwalls" && k[2] != "parameters" {
			problems = append(problems, fmt.Errorf("unknown field %q", k.String()))
		}
	}
	p := c.Metadata.Fuwalls
	switch level := c.Metadata.Difficulty.(type) {
	case nil:
	case string:
		p.Level = level
	default:
		problems = append(problems, fmt.Errorf("[metadata] difficulty %v is not a word, as Harbor's tasks give it", level))
	}
	if c.Task != nil {
		p.Name = c.Task.Name
	}
	if !taskName.MatchString(p.Name) || strings.Contains(p.Name, "..") {
		problems = append(problems, fmt.Errorf("[task] name %q: org/name, without .., as Harbor names a task", p.Name))
	}
	if len(c.Steps) > 0 {
		problems = append(problems, errors.New("a task of steps is not answered here: a task is one question, answered once"))
	}
	if p.Artifact, err = artifact(c.Artifacts); err != nil {
		problems = append(problems, err)
	}
	instruction, err := root.ReadFile(instructionFile)
	if err != nil || strings.TrimSpace(string(instruction)) == "" {
		problems = append(problems, fmt.Errorf("%s is required: what is asked", instructionFile))
	}
	p.Instruction = string(instruction)
	if info, err := root.Stat(environmentDir); err != nil || !info.IsDir() {
		problems = append(problems, fmt.Errorf("%s/ is required: what an agent may see", environmentDir))
	}
	if p.Scored, err = scored(root); err != nil {
		problems = append(problems, err)
	}
	hidden, err := hiddenFiles(root)
	if err != nil {
		return Package{}, fmt.Errorf("taskpack: %s: %w", dir, err)
	}
	problems = append(problems, p.check(hidden))
	if err := errors.Join(problems...); err != nil {
		return Package{}, fmt.Errorf("taskpack: %s: %w", where, err)
	}
	return p, nil
}

// artifact is the one path a task's answer is delivered at: the artifact of
// its task.toml, a path or a table of its source.
func artifact(artifacts []any) (string, error) {
	if len(artifacts) != 1 {
		return "", fmt.Errorf("artifacts: %d, want the one path the answer is delivered at", len(artifacts))
	}
	a := artifacts[0]
	if t, ok := a.(map[string]any); ok {
		a = t["source"]
	}
	s, ok := a.(string)
	if !ok || !path.IsAbs(s) || path.Clean(s) != s || s == "/" {
		return "", fmt.Errorf("artifacts: %v is not an absolute path", artifacts[0])
	}
	return s, nil
}

// scored says whether the task in root has a verifier: tests/, run by its
// script tests/test.sh.
func scored(root *os.Root) (bool, error) {
	info, err := root.Stat(testsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s is not a directory", testsDir)
	}
	if info, err := root.Stat(testScript); err != nil || !info.Mode().IsRegular() {
		return false, fmt.Errorf("the verifier has no %s", testScript)
	}
	return true, nil
}

// hiddenFiles are the files of the verifier and the solution of the task in
// root, by their checksums: what the agents answering it are not to see. An
// empty file holds nothing to hide, and is like any other empty file.
func hiddenFiles(root *os.Root) (map[string]string, error) {
	sums := map[string]string{}
	for _, d := range []string{testsDir, solutionDir} {
		err := fs.WalkDir(root.FS(), d, func(name string, e fs.DirEntry, err error) error {
			if name == d && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipDir
			}
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			if info, err := e.Info(); err != nil || info.Size() == 0 {
				return err
			}
			in, err := root.Open(filepath.FromSlash(name))
			if err != nil {
				return err
			}
			defer in.Close()
			h := sha256.New()
			if _, err := io.Copy(h, in); err != nil {
				return err
			}
			sums[hex.EncodeToString(h.Sum(nil))] = name
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return sums, nil
}

// check checks the metadata, and that no file of the environment holds one
// of hidden, the files the agents are not to see.
func (p Package) check(hidden map[string]string) error {
	var problems []error
	bad := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }
	if strings.TrimSpace(p.TaskType) == "" {
		bad("task_type is required")
	}
	// Paths that differ in case alone name one file where file systems do not
	// tell case apart, as on Windows and macOS: they are compared folded.
	fold := strings.ToLower
	files := map[string]bool{}  // as listed
	folded := map[string]bool{} // as file systems may take them
	sums := map[string]string{} // a file's path -> its checksum
	for _, f := range p.Files {
		switch {
		case !inside(f.Path):
			bad("file %q must be a path inside the environment", f.Path)
		case folded[fold(f.Path)]:
			bad("file %q is listed twice", f.Path)
		case hidden[f.SHA256] != "":
			bad("file %q holds %s, which is not for the agents answering the task", f.Path, hidden[f.SHA256])
		case f.Size < 0:
			bad("file %q has a negative size", f.Path)
		case !sha256Hex.MatchString(f.SHA256):
			bad("file %q: sha256 must be 64 lower-case hex digits", f.Path)
		}
		files[f.Path] = true
		folded[fold(f.Path)] = true
		sums[f.Path] = f.SHA256
	}
	listed := func(what, p string) {
		if !files[p] {
			bad("%s %q is not among the package's files", what, p)
		}
	}
	if len(p.DataSources) == 0 {
		bad("there is no data source")
	}
	names := map[string]bool{}
	data := map[string]string{} // a data source's file, folded -> the source
	held := map[string]string{} // a data source's checksum -> the source
	for _, s := range p.DataSources {
		switch {
		case !tableName.MatchString(s.Name):
			bad("data source %q: a-z, 0-9 and _, starting with a letter", s.Name)
		case reserved(s.Name):
			bad("data source %q is named as SQLite names something of its own", s.Name)
		case names[s.Name]:
			bad("data source %q is named twice", s.Name)
		}
		names[s.Name] = true
		data[fold(s.Path)] = s.Name
		if sum, ok := sums[s.Path]; ok {
			held[sum] = s.Name
		}
		if ext := strings.ToLower(path.Ext(s.Path)); ext != ".csv" && ext != ".json" {
			bad("data source %q: %q is neither CSV nor JSON", s.Name, s.Path)
		}
		listed("data source", s.Path)
		if s.Dictionary != "" {
			listed("dictionary", s.Dictionary)
		}
	}
	// A document or dictionary is read by its name (see DocumentName): one
	// name, one file; and never a data source's data, read with its grant
	// alone, whether the same file or a copy of it.
	named := map[string]string{} // a name, folded -> its file
	name := func(what, path string) {
		if source, ok := data[fold(path)]; ok {
			bad("%s %q is data source %s's data, read with its grant alone", what, path, source)
			return
		}
		if source, ok := held[sums[path]]; ok {
			bad("%s %q holds data source %s's data, read with its grant alone", what, path, source)
			return
		}
		n := DocumentName(path)
		if other, ok := named[fold(n)]; ok && !strings.EqualFold(other, path) {
			bad("%s %q is called %q, as %q is", what, path, n, other)
		}
		named[fold(n)] = path
	}
	for _, s := range p.DataSources {
		if s.Dictionary != "" {
			name("dictionary", s.Dictionary)
		}
	}
	for _, d := range p.Documents {
		listed("document", d.Path)
		// A document is every task's to read; a dictionary only with its
		// source's grant.
		if slices.ContainsFunc(p.DataSources, func(s Source) bool { return s.Dictionary != "" && strings.EqualFold(s.Dictionary, d.Path) }) {
			bad("document %q is a data source's dictionary, read with the source's grant alone", d.Path)
			continue
		}
		if i := slices.IndexFunc(p.DataSources, func(s Source) bool { return s.Dictionary != "" && sums[s.Dictionary] == sums[d.Path] }); i >= 0 {
			bad("document %q holds data source %s's dictionary, read with the source's grant alone", d.Path, p.DataSources[i].Name)
			continue
		}
		name("document", d.Path)
	}
	c := p.Compute
	if c.QueryTimeoutSeconds <= 0 || c.MaxRows <= 0 || c.MaxResultBytes <= 0 || c.MaxQueries <= 0 {
		bad("compute: query_timeout_seconds, max_rows, max_result_bytes and max_queries must each be set above 0")
	}
	return errors.Join(problems...)
}

// reserved says whether name is one SQLite gives something of its own: its
// databases, its tables, the JSON table-valued functions a query may read.
func reserved(name string) bool {
	return name == "main" || name == "temp" || strings.HasPrefix(name, "sqlite_") || name == "json_each" || name == "json_tree"
}

// inside says whether p is a slash-separated path that stays inside a
// package's environment.
func inside(p string) bool {
	return p != "" && !strings.Contains(p, `\`) && !path.IsAbs(p) && !filepath.IsAbs(p) &&
		path.Clean(p) == p && p != "." && !strings.HasPrefix(p, "../") && p != ".."
}
