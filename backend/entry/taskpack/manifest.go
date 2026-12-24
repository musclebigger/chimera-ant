// Package taskpack is the external test task package (blueprint object 52):
// a test task together with the execution environment it brings. The agents
// assembled to work on it bring none of that themselves: the package says
// what task type it is, which data sources there are and what their fields
// mean, how much one may compute on them, the task's parameters, and the
// questions with their answers; it lets a task query the data sources it is
// granted, read-only, where the data lives (see Env), served to an agent's
// harness as tools over MCP (see Serve).
//
// A package is a directory with a manifest, package.json, naming every file
// it is made of with where to download it and its checksum. The data is not
// kept in the repository: Fetch downloads it next to the manifest.
package taskpack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Package is a task package's manifest.
type Package struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	TaskType string `json:"task_type"` // required: it decides which prompts and Skills a task is worked with
	Summary  string `json:"summary"`

	DataSources []Source       `json:"data_sources"`
	Documents   []Document     `json:"documents"`
	Tasks       []TaskSet      `json:"tasks"`
	Compute     Compute        `json:"compute"`
	Parameters  map[string]any `json:"parameters,omitempty"` // the task's parameters, such as a significance level

	Source      string `json:"source"`
	License     string `json:"license"`
	Attribution string `json:"attribution"`
	Files       []File `json:"files"`
}

// Source is a data source: a CSV file with a header row, or a JSON array of
// objects, queried as a table of its name.
type Source struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Kind        string `json:"kind"`
	Rows        int    `json:"rows"`
	Dictionary  string `json:"dictionary,omitempty"` // a document saying what its fields mean
	Description string `json:"description"`
}

// Document is a document of the package, such as a manual the questions'
// terms are defined by.
type Document struct {
	Path        string `json:"path"`
	Description string `json:"description"`
}

// TaskSet is a file of questions, one JSON object a line (see Question).
type TaskSet struct {
	Path    string         `json:"path"`
	Count   int            `json:"count"`
	Answers bool           `json:"answers"` // whether each question has its answer
	Levels  map[string]int `json:"levels,omitempty"`
	Scoring string         `json:"scoring"`
}

// Compute is how much one task may compute on the data: how long one query
// may run, how many rows and bytes it brings back (the rest are counted or
// cut, not returned, so that a query brings back results, not the data), and
// how many queries the task may run in all.
type Compute struct {
	QueryTimeoutSeconds int `json:"query_timeout_seconds"`
	MaxRows             int `json:"max_rows"`
	MaxResultBytes      int `json:"max_result_bytes"`
	MaxQueries          int `json:"max_queries"`
}

// File is one file of a package: its path in the package's directory,
// slash-separated, where to download it, its size and its SHA-256.
type File struct {
	Path   string `json:"path"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// manifestFile is the manifest's name in a package's directory.
const manifestFile = "package.json"

// databases is the directory, in a package's directory, its data sources'
// databases are built in (see build): the package's own, holding none of its
// files.
const databases = ".taskpack"

var (
	packageName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	tableName   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	sha256Hex   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Load reads the manifest of the package in dir, and refuses one that is not
// whole: a package without a task type, a data source, document or question
// file that is not among its files (and so cannot be checked), a file outside
// the package or in its databases' directory, or a compute limit not set.
func Load(dir string) (Package, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Package{}, err
	}
	defer root.Close()
	return load(root, dir)
}

// load reads the manifest of the package in dir, opened as root. A package's
// files are read and written through its root, so that none is reached
// outside its directory, as through a link in it to elsewhere.
func load(root *os.Root, dir string) (Package, error) {
	data, err := root.ReadFile(manifestFile)
	if err != nil {
		return Package{}, err
	}
	var p Package
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Package{}, fmt.Errorf("taskpack: %s: %w", filepath.Join(dir, manifestFile), err)
	}
	if err := p.check(); err != nil {
		return Package{}, fmt.Errorf("taskpack: %s: %w", filepath.Join(dir, manifestFile), err)
	}
	return p, nil
}

func (p Package) check() error {
	var problems []error
	bad := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }
	if !packageName.MatchString(p.Name) {
		bad("name %q: a-z, 0-9, _ and -, starting with a letter", p.Name)
	}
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
			bad("file %q must be a path inside the package", f.Path)
		// Windows drops the dots and spaces a name ends in.
		case strings.EqualFold(strings.TrimRight(strings.Split(f.Path, "/")[0], ". "), databases):
			bad("file %q is in %s, where the package's databases are built", f.Path, databases)
		case folded[fold(f.Path)]:
			bad("file %q is listed twice", f.Path)
		case f.URL == "":
			bad("file %q has no url", f.Path)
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
	// The answers of a task set are not for the agents answering it.
	answers := map[string]string{} // a set's file, folded, and its checksum -> the file
	for _, t := range p.Tasks {
		if t.Answers {
			answers[fold(t.Path)] = t.Path
			if sum, ok := sums[t.Path]; ok {
				answers[sum] = t.Path
			}
		}
	}
	// A document or dictionary is read by its name (see documentName): one
	// name, one file; and never a data source's data, read with its grant
	// alone, nor a task set's answers, whether the same file or a copy of it.
	named := map[string]string{} // a name, folded -> its file
	name := func(what, path string) {
		if set, ok := answers[fold(path)]; ok {
			bad("%s %q is task set %q, its answers not for the agents answering it", what, path, set)
			return
		}
		if set, ok := answers[sums[path]]; ok {
			bad("%s %q holds task set %q, its answers not for the agents answering it", what, path, set)
			return
		}
		if source, ok := data[fold(path)]; ok {
			bad("%s %q is data source %s's data, read with its grant alone", what, path, source)
			return
		}
		if source, ok := held[sums[path]]; ok {
			bad("%s %q holds data source %s's data, read with its grant alone", what, path, source)
			return
		}
		n := documentName(path)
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
	for _, t := range p.Tasks {
		listed("question file", t.Path)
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
// package's directory.
func inside(p string) bool {
	return p != "" && !strings.Contains(p, `\`) && !path.IsAbs(p) && !filepath.IsAbs(p) &&
		path.Clean(p) == p && p != "." && !strings.HasPrefix(p, "../") && p != ".."
}
