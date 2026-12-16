package customschedule

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Task status values (v11 tinyint 0=停用 1=启用).
const (
	StatusDisabled = 0
	StatusEnabled  = 1
)

// Task is the public view of one custom_schedule_task row (v11
// CustomScheduleTaskService::format). Param is decoded back into a JSON object;
// IntervalSec/Weeks/Hours are nullable; LastRunAt/LastStatus/LastError are null
// until the task has run.
type Task struct {
	ID           int64
	Name         string
	Description  string
	ActionType   string
	Param        map[string]any
	ScheduleType string
	IntervalSec  *int64
	Weeks        *string
	Hours        *string
	Status       int
	LastRunAt    *time.Time
	LastStatus   *string
	LastError    *string
	NextRunAt    time.Time
	ClaimSeq     int64
	CreatedBy    int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TaskPage is one page of List.
type TaskPage struct {
	Items []Task
	Total int64
}

// TaskAttrs is the set of editable fields a Store.Update persists. The service
// has already produced the full normalized effective state, so every field is
// written verbatim (next_run_at included; the service computes it — either the
// recomputed value when a schedule field was touched, or the preserved value
// otherwise).
type TaskAttrs struct {
	Name         string
	Description  string
	ActionType   string
	Param        map[string]any
	ScheduleType string
	IntervalSec  *int64
	Weeks        *string
	Hours        *string
	Status       int
	NextRunAt    time.Time
}

// Store is the persistence boundary for this slice. Each method mirrors one v11
// CustomScheduleTaskService operation. A GORM adapter implements Store in
// production against `custom_schedule_task`; MemoryStore backs tests and local
// dev. ClaimRun owns the optimistic-concurrency condition update (WHERE
// next_run_at = <read value> AND claim_seq = <read value>), exactly as v11
// CustomScheduleTaskService::runNow.
type Store interface {
	// List returns one page of tasks (id ascending), optionally filtered by
	// status and/or action_type. It performs no validation (v11 service.list
	// also does not; the controller validates the query keys).
	List(ctx context.Context, page, perPage int, status *int, actionType *string) (TaskPage, error)

	// Get returns the task by id, or ErrNotFound.
	Get(ctx context.Context, id int64) (Task, error)

	// Create inserts a new task and returns it with the assigned ID. Sentinel:
	// ErrNameDuplicate on a duplicate name (unique key uk_name).
	Create(ctx context.Context, task Task) (Task, error)

	// Update persists the given attributes plus updated_at for the task, then
	// returns the fresh row. Sentinel: ErrNotFound, ErrNameDuplicate.
	Update(ctx context.Context, id int64, attrs TaskAttrs, now time.Time) (Task, error)

	// Delete removes the task. Sentinel: ErrNotFound.
	Delete(ctx context.Context, id int64) error

	// BatchStatus sets status on the existing ids, returning the count of ids
	// that actually exist (not the affected-row count — rows already at the
	// target status still count, matching v10/v11).
	BatchStatus(ctx context.Context, ids []int64, status int) (int, error)

	// ClaimRun performs the optimistic-concurrency condition update
	// (WHERE id AND next_run_at = expectedNextRunAt AND claim_seq =
	// expectedClaimSeq) that advances next_run_at/last_run_at/claim_seq. It
	// returns the updated task, or ErrBusy when the condition update matched
	// zero rows (the dispatcher or a concurrent run already claimed it).
	ClaimRun(ctx context.Context, id int64, expectedNextRunAt time.Time, expectedClaimSeq int64, now time.Time, nextRunAt time.Time) (Task, error)
}

// normalizePage clamps page/perPage to the v11 Pagination defaults (page>=1,
// perPage default 20).
func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return page, perPage
}

// MemoryStore is an in-memory Store for tests and local dev. A single mutex
// serializes every write, faithfully emulating the atomic condition-update
// semantics the GORM adapter must provide; the name uniqueness index is
// enforced against a name→id map.
type MemoryStore struct {
	mu     sync.Mutex
	tasks  map[int64]Task
	byName map[string]int64
	nextID int64
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		tasks:  make(map[int64]Task),
		byName: make(map[string]int64),
		nextID: 1,
	}
}

// List implements Store.
func (m *MemoryStore) List(_ context.Context, page, perPage int, status *int, actionType *string) (TaskPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	page, perPage = normalizePage(page, perPage)
	all := make([]Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		if status != nil && t.Status != *status {
			continue
		}
		if actionType != nil && t.ActionType != *actionType {
			continue
		}
		all = append(all, t)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })

	total := int64(len(all))
	start := (page - 1) * perPage
	if start >= len(all) {
		return TaskPage{Items: []Task{}, Total: total}, nil
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	items := make([]Task, end-start)
	copy(items, all[start:end])
	return TaskPage{Items: items, Total: total}, nil
}

// Get implements Store.
func (m *MemoryStore) Get(_ context.Context, id int64) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	return cloneTask(t), nil
}

// Create implements Store.
func (m *MemoryStore) Create(_ context.Context, task Task) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.byName[task.Name]; dup {
		return Task{}, ErrNameDuplicate
	}
	task.ID = m.nextID
	m.nextID++
	m.tasks[task.ID] = cloneTask(task)
	m.byName[task.Name] = task.ID
	return cloneTask(task), nil
}

// Update implements Store.
func (m *MemoryStore) Update(_ context.Context, id int64, attrs TaskAttrs, now time.Time) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	if other, dup := m.byName[attrs.Name]; dup && other != id {
		return Task{}, ErrNameDuplicate
	}
	delete(m.byName, cur.Name)

	cur.Name = attrs.Name
	cur.Description = attrs.Description
	cur.ActionType = attrs.ActionType
	cur.Param = cloneParam(attrs.Param)
	cur.ScheduleType = attrs.ScheduleType
	cur.IntervalSec = cloneInt64Ptr(attrs.IntervalSec)
	cur.Weeks = cloneStringPtr(attrs.Weeks)
	cur.Hours = cloneStringPtr(attrs.Hours)
	cur.Status = attrs.Status
	cur.NextRunAt = attrs.NextRunAt
	cur.UpdatedAt = now

	m.tasks[id] = cur
	m.byName[cur.Name] = id
	return cloneTask(cur), nil
}

// Delete implements Store.
func (m *MemoryStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.tasks[id]
	if !ok {
		return ErrNotFound
	}
	delete(m.tasks, id)
	delete(m.byName, cur.Name)
	return nil
}

// BatchStatus implements Store.
func (m *MemoryStore) BatchStatus(_ context.Context, ids []int64, status int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	seen := map[int64]bool{}
	var existing []int64
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, ok := m.tasks[id]; ok {
			existing = append(existing, id)
		}
	}
	for _, id := range existing {
		t := m.tasks[id]
		t.Status = status
		m.tasks[id] = t
	}
	return len(existing), nil
}

// ClaimRun implements Store.
func (m *MemoryStore) ClaimRun(_ context.Context, id int64, expectedNextRunAt time.Time, expectedClaimSeq int64, now time.Time, nextRunAt time.Time) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	if !cur.NextRunAt.Equal(expectedNextRunAt) || cur.ClaimSeq != expectedClaimSeq {
		return Task{}, ErrBusy
	}
	cur.NextRunAt = nextRunAt
	cur.LastRunAt = &now
	cur.UpdatedAt = now
	cur.ClaimSeq++
	m.tasks[id] = cur
	return cloneTask(cur), nil
}

// Seed inserts (or overwrites) a task. It is a test/dev helper: when Task.ID is
// 0 an id is assigned and returned.
func (m *MemoryStore) Seed(t Task) Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.ID == 0 {
		t.ID = m.nextID
		m.nextID++
	} else if t.ID >= m.nextID {
		m.nextID = t.ID + 1
	}
	m.tasks[t.ID] = cloneTask(t)
	m.byName[t.Name] = t.ID
	return cloneTask(t)
}

// cloneTask returns a defensive deep copy of a Task (Param map included).
func cloneTask(t Task) Task {
	t.Param = cloneParam(t.Param)
	t.IntervalSec = cloneInt64Ptr(t.IntervalSec)
	t.Weeks = cloneStringPtr(t.Weeks)
	t.Hours = cloneStringPtr(t.Hours)
	t.LastRunAt = cloneTimePtr(t.LastRunAt)
	t.LastStatus = cloneStringPtr(t.LastStatus)
	t.LastError = cloneStringPtr(t.LastError)
	return t
}

func cloneParam(p map[string]any) map[string]any {
	if p == nil {
		return nil
	}
	out := make(map[string]any, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneTimePtr(p *time.Time) *time.Time {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
