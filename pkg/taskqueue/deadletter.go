package taskqueue

import (
	"context"
	"sync"
	"time"
)

// DeadTask is a task that exhausted its delivery attempts, with the failure
// that sent it to the dead-letter queue.
type DeadTask struct {
	Task     Task
	Reason   error
	Attempts int
	DeadAt   time.Time
}

// DeadLetter stores tasks that exhausted their delivery attempts. It is an
// independent seam from Backend so it can target a different store.
type DeadLetter interface {
	Add(ctx context.Context, task Task, reason error) error
	List(ctx context.Context, limit int) ([]DeadTask, error)
	Remove(ctx context.Context, id uint64) error
	Len(ctx context.Context) (int, error)
}

// LeaseMover is an optional DeadLetter extension that dead-letters a lease in
// one atomic step. When the DeadLetter given to New implements LeaseMover and
// MovesFrom reports true for the Queue's Backend, the Queue calls MoveLease
// instead of Add followed by Backend.Nack(token, false). Because the move is
// scoped to the lease token, a settler holding a stale lease cannot
// dead-letter a task that has since been redriven, and a failure cannot leave
// a task both dead-lettered and still in the backend.
type LeaseMover interface {
	// MovesFrom reports whether MoveLease can remove leases issued by backend.
	MovesFrom(backend Backend) bool
	// MoveLease atomically removes the task holding lease's token from the
	// backend and stores it with reason. It returns ErrLeaseNotFound, storing
	// nothing, when no task holds the token.
	MoveLease(ctx context.Context, lease Lease, reason error) error
}

// EntryRemover is an optional DeadLetter extension that removes one listed
// entry instead of whatever entry currently holds its task ID. When the
// DeadLetter given to New implements EntryRemover, Redrive calls RemoveEntry
// with the entry it re-enqueued instead of Remove(id), so an entry written by
// a newer death of the same task, after the re-enqueue, is kept.
type EntryRemover interface {
	// RemoveEntry deletes entry only while it is still the stored entry for
	// its task ID. A missing or newer entry is left as it is and is not an
	// error.
	RemoveEntry(ctx context.Context, entry DeadTask) error
}

// MemoryDeadLetter is the default in-memory DeadLetter, keyed by task ID. It
// implements EntryRemover, matching entries by task ID and DeadAt.
type MemoryDeadLetter struct {
	mu    sync.Mutex
	tasks map[uint64]DeadTask
	now   func() time.Time
}

var _ EntryRemover = (*MemoryDeadLetter)(nil)

// NewMemoryDeadLetter returns an empty in-memory dead-letter queue.
func NewMemoryDeadLetter() *MemoryDeadLetter {
	return &MemoryDeadLetter{tasks: make(map[uint64]DeadTask), now: time.Now}
}

func (d *MemoryDeadLetter) Add(ctx context.Context, task Task, reason error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if task == nil {
		return ErrTaskNil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	deadAt := d.now().UTC()
	if prev, exists := d.tasks[task.ID()]; exists && !deadAt.After(prev.DeadAt) {
		deadAt = prev.DeadAt.Add(time.Nanosecond)
	}
	d.tasks[task.ID()] = DeadTask{
		Task:   task,
		Reason: reason,
		DeadAt: deadAt,
	}
	return nil
}

func (d *MemoryDeadLetter) List(ctx context.Context, limit int) ([]DeadTask, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	listed := make([]DeadTask, 0, len(d.tasks))
	for _, dead := range d.tasks {
		if limit > 0 && len(listed) >= limit {
			break
		}
		listed = append(listed, dead)
	}
	return listed, nil
}

func (d *MemoryDeadLetter) Remove(ctx context.Context, id uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.tasks, id)
	return nil
}

// RemoveEntry deletes entry while it is still the stored entry for its task ID,
// compared by DeadAt. Add keeps DeadAt strictly later for each newer death of
// the same ID, so a newer entry never matches an older listed one.
func (d *MemoryDeadLetter) RemoveEntry(ctx context.Context, entry DeadTask) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if entry.Task == nil {
		return ErrTaskNil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	id := entry.Task.ID()
	if stored, exists := d.tasks[id]; exists && stored.DeadAt.Equal(entry.DeadAt) {
		delete(d.tasks, id)
	}
	return nil
}

func (d *MemoryDeadLetter) Len(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.tasks), nil
}
