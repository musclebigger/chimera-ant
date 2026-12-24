package production

import (
	"fmt"
	"slices"

	"knowledge/semantic"
)

// Field is a field of the data a task package brings, that a candidate rests
// on: the data source and its type, the field, where in the source, and the
// version of the source it was read from. A database's field is a column, and
// where in it may go unsaid; any other source's field is a part of it, told
// by where it is: a page and a paragraph, a cell, a response's field path.
type Field struct {
	Source  string
	Type    semantic.SourceType
	Name    string
	Locator string `json:",omitempty"`
	Version string
}

// Candidate is a candidate node, as a Worker produced it under the Node
// Contract: what kind of statement it makes, the statement, the fields it
// rests on, the Worker's first proposal of how to classify it, and how sure
// the Worker is. It is a fact of production, not a node of the semantic
// layer.
type Candidate struct {
	ID          string
	Kind        semantic.NodeKind
	Statement   string
	Fields      []Field
	Proposal    string `json:",omitempty"`
	Uncertainty string `json:",omitempty"`
}

// Acceptance is Task Agents accepting a Worker's work for a task, which the
// Worker shows when it writes the work.
type Acceptance struct {
	Task   string
	Worker string
	// By is the Task Agents' instance that accepted the work.
	By string
}

// Work is what a Worker group produced for a task, written once Task Agents
// accepted it, to the Worker's own place. It is never changed afterwards.
type Work struct {
	ID         string
	Worker     string
	Task       string
	Candidates []Candidate
	Accepted   Acceptance
	Written    semantic.Stamp
}

// NewWork returns work to write: caller, a Worker group, writes to its own
// place what it produced for task, which acceptance shows Task Agents
// accepted.
func NewWork(id, task string, candidates []Candidate, acceptance Acceptance, at semantic.Stamp) (*Work, error) {
	caller := at.By
	switch {
	case caller.Role != semantic.RoleWorker || caller.Name == "":
		return nil, fmt.Errorf("%w: only a Worker group writes work, to its own place", semantic.ErrForbidden)
	case acceptance.By == "" || acceptance.Worker != caller.Name || acceptance.Task != task:
		return nil, fmt.Errorf("%w: Task Agents have not accepted %s's work for task %s", semantic.ErrForbidden, caller.Name, task)
	case id == "" || task == "":
		return nil, fmt.Errorf("%w: work needs an ID and a task", semantic.ErrInvalid)
	}
	if err := Check(candidates); err != nil {
		return nil, fmt.Errorf("work %s: %w", id, err)
	}
	return &Work{ID: id, Worker: caller.Name, Task: task, Candidates: candidates, Accepted: acceptance, Written: at}, nil
}

// Check reports whether candidates hold under the Node Contract, as work is
// made of them: at least one, each named once, each a fact, an entity or a
// claim with a statement, resting on fields each named once, every one saying
// its source, the source's type, itself and the source's version, and, but in
// a database, where in the source it is. Whoever hands candidates on checks
// them by it, as work is written.
func Check(candidates []Candidate) error {
	if len(candidates) == 0 {
		return fmt.Errorf("%w: there is no candidate", semantic.ErrInvalid)
	}
	var ids []string
	for _, c := range candidates {
		if err := c.validate(); err != nil {
			return err
		}
		if slices.Contains(ids, c.ID) {
			return fmt.Errorf("%w: candidate %s is named twice", semantic.ErrInvalid, c.ID)
		}
		ids = append(ids, c.ID)
	}
	return nil
}

func (c Candidate) validate() error {
	switch {
	case c.ID == "" || c.Statement == "":
		return fmt.Errorf("%w: a candidate needs an ID and a statement", semantic.ErrInvalid)
	case c.Kind != semantic.Fact && c.Kind != semantic.Entity && c.Kind != semantic.Claim:
		return fmt.Errorf("%w: candidate %s: a candidate is a fact, an entity or a claim, not %q", semantic.ErrInvalid, c.ID, c.Kind)
	case len(c.Fields) == 0:
		return fmt.Errorf("%w: candidate %s rests on no field", semantic.ErrInvalid, c.ID)
	}
	for i, f := range c.Fields {
		switch {
		case f.Source == "" || f.Type == "" || f.Name == "" || f.Version == "":
			return fmt.Errorf("%w: candidate %s: a field names its source, the source's type, itself and the source's version", semantic.ErrInvalid, c.ID)
		case f.Type != semantic.Database && f.Locator == "":
			return fmt.Errorf("%w: candidate %s: field %s.%s of a %s says where in it it is", semantic.ErrInvalid, c.ID, f.Source, f.Name, f.Type)
		}
		// Evidence names a field by its source and itself, and takes its
		// version from it: which field it is must be certain.
		if slices.ContainsFunc(c.Fields[:i], func(g Field) bool { return g.Source == f.Source && g.Name == f.Name }) {
			return fmt.Errorf("%w: candidate %s rests on field %s.%s twice", semantic.ErrInvalid, c.ID, f.Source, f.Name)
		}
	}
	return nil
}

// Candidate returns the candidate with the given ID.
func (w *Work) Candidate(id string) (Candidate, bool) {
	i := slices.IndexFunc(w.Candidates, func(c Candidate) bool { return c.ID == id })
	if i < 0 {
		return Candidate{}, false
	}
	return w.Candidates[i], true
}
