package orchestrator

import "context"

// Store is the persistence plug point, and also the persistence switch:
//
//   - without a Store (the default) all state lives in memory and is lost
//     when the process exits;
//   - with one (WithStore) every state change is written through it, and
//     Start restores unfinished tasks and trigger cursors from it.
//
// The framework ships no implementation. The engine serializes all calls into
// a Store, and implementations must not call back into the engine.
type Store interface {
	// SaveTask upserts the record for s.ID.
	SaveTask(ctx context.Context, s Snapshot) error
	// ListTasks returns every stored record.
	ListTasks(ctx context.Context) ([]Snapshot, error)
	// DeleteTask removes a record. Deleting a missing record is not an error.
	DeleteTask(ctx context.Context, id string) error
	// GetCursor returns a trigger cursor, or "" if it was never set.
	GetCursor(ctx context.Context, key string) (string, error)
	// SetCursor stores a trigger cursor.
	SetCursor(ctx context.Context, key, value string) error
}
