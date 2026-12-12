package runner

import (
	"errors"
	"fmt"

	"factory"
	"permission"
	"runner/orchestrator"
)

// admission is the orchestrator Admission of a unit: it keeps workspace write
// access exclusive. A task whose writes overlap those of a running task waits
// in the queue until that task's run ends, and so does a task whose writes
// overlap those of a task waiting ahead of it, so that a task needing a wide
// area is not starved by narrower ones. Warehouse access is not considered:
// concurrent writers there are the storage's concern. A collaboration task
// accesses nothing itself; its rounds are admitted like any other task.
type admission struct {
	u      *factory.Unit
	leases *permission.Leases
}

func (a admission) Admit(task orchestrator.Snapshot, ahead []orchestrator.Snapshot) error {
	files := a.files(task)
	for _, q := range ahead {
		if permission.Conflicts(files, a.files(q)) {
			return &orchestrator.Blocked{
				By:     []string{q.ID},
				Reason: fmt.Sprintf("task %s, queued ahead, needs overlapping write access", q.ID),
			}
		}
	}
	err := a.leases.Acquire(task.ID, files)
	if conflict := (*permission.ConflictError)(nil); errors.As(err, &conflict) {
		return &orchestrator.Blocked{By: conflict.Holders, Reason: conflict.Error()}
	}
	return err
}

func (a admission) Release(taskID string) {
	a.leases.Release(taskID)
}

// files returns the workspace access a task's runs have.
func (a admission) files(task orchestrator.Snapshot) permission.Grants {
	return a.u.Files(task.Meta[HarnessKey])
}
