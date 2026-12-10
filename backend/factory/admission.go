package factory

import (
	"errors"
	"fmt"

	"orchestrator"
	"permission"
)

// admission is the orchestrator Admission of an assembly: it keeps write
// access exclusive. A task whose writes overlap those of a running task
// unrelated to it waits in the queue until that task's run ends, and so does a
// task whose writes overlap those of an unrelated task waiting ahead of it, so
// that a task needing a wide area is not starved by narrower ones.
type admission struct {
	b *bridge
}

func (a admission) Admit(task orchestrator.Snapshot, ahead []orchestrator.Snapshot) error {
	lineage, grants, err := a.b.authorityOf(task.Meta)
	if err != nil {
		return err
	}
	for _, q := range ahead {
		qLineage, qGrants, err := a.b.authorityOf(q.Meta)
		if err == nil && !permission.Related(task.ID, lineage, q.ID, qLineage) && permission.Conflicts(grants, qGrants) {
			return &orchestrator.Blocked{
				By:     []string{q.ID},
				Reason: fmt.Sprintf("task %s, queued ahead, needs overlapping write access", q.ID),
			}
		}
	}
	err = a.b.leases.Acquire(task.ID, lineage, grants)
	if conflict := (*permission.ConflictError)(nil); errors.As(err, &conflict) {
		return &orchestrator.Blocked{By: conflict.Holders, Reason: conflict.Error()}
	}
	return err
}

func (a admission) Release(taskID string) {
	a.b.leases.Release(taskID)
}
