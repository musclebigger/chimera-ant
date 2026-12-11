package factory

import (
	"errors"
	"fmt"

	"orchestrator"
	"permission"
)

// admission is the orchestrator Admission of an assembly: it keeps workspace
// write access exclusive. A task whose writes overlap those of a running task
// unrelated to it waits in the queue until that task's run ends, and so does a
// task whose writes overlap those of an unrelated task waiting ahead of it, so
// that a task needing a wide area is not starved by narrower ones. Warehouse
// access is not considered: concurrent writers there are the storage's
// concern.
type admission struct {
	b *bridge
}

func (a admission) Admit(task orchestrator.Snapshot, ahead []orchestrator.Snapshot) error {
	auth, err := a.b.authorityOf(task.Meta)
	if err != nil {
		return err
	}
	for _, q := range ahead {
		qAuth, err := a.b.authorityOf(q.Meta)
		if err == nil && !permission.Related(task.ID, auth.lineage, q.ID, qAuth.lineage) && permission.Conflicts(auth.files, qAuth.files) {
			return &orchestrator.Blocked{
				By:     []string{q.ID},
				Reason: fmt.Sprintf("task %s, queued ahead, needs overlapping write access", q.ID),
			}
		}
	}
	err = a.b.leases.Acquire(task.ID, auth.lineage, auth.files)
	if conflict := (*permission.ConflictError)(nil); errors.As(err, &conflict) {
		return &orchestrator.Blocked{By: conflict.Holders, Reason: conflict.Error()}
	}
	return err
}

func (a admission) Release(taskID string) {
	a.b.leases.Release(taskID)
}
