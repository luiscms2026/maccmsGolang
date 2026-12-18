package cachewarm

import (
	"context"
	"sort"
	"sync"
	"time"
)

// NewTask is the register insert payload. URLs is already validated and
// deduplicated by the service; TotalPlanned is len(URLs).
type NewTask struct {
	URLs         []string
	ForceRefresh bool
	AdminID      *int64
	TotalPlanned int
}

// Store is the persistence boundary for this slice. It mirrors the v11
// StaticWarmTaskService write/read operations against `static_warm_task` and
// the single-row `static_warm_lock` carrier. RegisterTask is one atomic
// operation: it locks the certainly-existing lock row, rejects when a warm task
// is running (ErrStaticWarmAlreadyRunning, no row, no lock change), otherwise
// inserts a queued task and flips the lock to running. MarkRegisterFailed
// releases the lock and marks the task failed for the fail-closed enqueue path.
type Store interface {
	// RegisterTask atomically inserts one queued task and takes the single-run
	// lock. It returns the inserted row, or ErrStaticWarmAlreadyRunning when
	// the lock is already running (no side effect).
	RegisterTask(ctx context.Context, p NewTask, now time.Time) (Task, error)

	// MarkRegisterFailed marks the task failed (status=failed, error_message,
	// finished_at) and releases the lock iff it still points at this task. It
	// is the rollback for a failed static.warm enqueue (fail-closed).
	MarkRegisterFailed(ctx context.Context, id int64, message string, now time.Time) error

	// FindTask returns the task row, or (nil, nil) when the id does not exist.
	FindTask(ctx context.Context, id int64) (*Task, error)

	// ListTasks returns one page of rows ordered id desc plus the total count.
	ListTasks(ctx context.Context, page, perPage int) ([]Task, int64, error)
}

// MemoryStore is an in-memory Store for tests and local development. A single
// mutex serializes RegisterTask exactly as the static_warm_lock row lock
// serializes concurrent registers in production; it must not be used to
// persist real data.
type MemoryStore struct {
	mu    sync.Mutex
	tasks map[int64]Task
	next  int64

	// single-run lock carrier (mirrors the static_warm_lock row).
	running       bool
	currentTaskID *int64
}

// NewMemoryStore returns an empty in-memory store with the lock idle.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{tasks: make(map[int64]Task), next: 1}
}

// SeedTask inserts (or overwrites) a task row with the given id. It is a
// test/dev helper mirroring rows already committed by earlier registers or by
// the D16 worker (running/done/failed with progress counters). id 0 assigns
// the next id and returns the seeded row. Seeding a running row does not touch
// the lock; use SetRunning for that.
func (m *MemoryStore) SeedTask(row Task) Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.next
		m.next++
	} else if row.ID >= m.next {
		m.next = row.ID + 1
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now()
	}
	m.tasks[row.ID] = row
	return row
}

// IsRunning reports whether the single-run lock is currently held (test helper).
func (m *MemoryStore) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// RegisterTask implements Store.
func (m *MemoryStore) RegisterTask(_ context.Context, p NewTask, now time.Time) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return Task{}, ErrStaticWarmAlreadyRunning
	}

	row := Task{
		ID:           m.next,
		Status:       StatusQueued,
		RequestedBy:  p.AdminID,
		URLs:         append([]string(nil), p.URLs...),
		ForceRefresh: p.ForceRefresh,
		TotalPlanned: newInt(p.TotalPlanned),
		SuccessCount: 0,
		FailedCount:  0,
		CreatedAt:    now,
	}
	m.next++
	m.tasks[row.ID] = row
	m.running = true
	m.currentTaskID = newInt64(row.ID)
	return row, nil
}

// MarkRegisterFailed implements Store.
func (m *MemoryStore) MarkRegisterFailed(_ context.Context, id int64, message string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if row, ok := m.tasks[id]; ok {
		row.Status = StatusFailed
		row.ErrorMessage = &message
		row.FinishedAt = &now
		m.tasks[id] = row
	}
	if m.currentTaskID != nil && *m.currentTaskID == id {
		m.running = false
		m.currentTaskID = nil
	}
	return nil
}

// FindTask implements Store.
func (m *MemoryStore) FindTask(_ context.Context, id int64) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.tasks[id]
	if !ok {
		return nil, nil
	}
	cp := row
	return &cp, nil
}

// ListTasks implements Store.
func (m *MemoryStore) ListTasks(_ context.Context, page, perPage int) ([]Task, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	all := make([]Task, 0, len(m.tasks))
	for _, row := range m.tasks {
		all = append(all, row)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID > all[j].ID })

	total := int64(len(all))
	page, perPage = normalizePage(page, perPage)
	start := (page - 1) * perPage
	if start >= len(all) {
		return []Task{}, total, nil
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	items := make([]Task, end-start)
	copy(items, all[start:end])
	return items, total, nil
}

// TaskCount returns the number of persisted rows (test helper).
func (m *MemoryStore) TaskCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.tasks)
}

// Tasks returns a defensive copy of every persisted row in ascending id order
// (test helper).
func (m *MemoryStore) Tasks() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, 0, len(m.tasks))
	for _, row := range m.tasks {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return page, perPage
}

func newInt64(v int64) *int64 { return &v }
