package customscheduledispatch

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully:
//
//   - a task whose status is not enabled (1) is excluded from due selection; a
//     task whose next_run_at is after now is not yet due; the due selection is
//     ordered id ascending and capped at limit;
//   - Claim is a conditional write: it only advances a row whose next_run_at
//     still equals the value the caller read, and reports false otherwise
//     (mirroring a 0-row conditional UPDATE); claim_seq is bumped on every
//     successful claim (v11 claim_seq+1 version signal).
type MemoryStore struct {
	mu    sync.RWMutex
	tasks map[int64]*task
}

type task struct {
	id           int64
	name         string
	scheduleType string
	intervalSec  *int64
	weeks        *string
	hours        *string
	status       int
	lastRunAt    *time.Time
	nextRunAt    time.Time
	updatedAt    time.Time
	claimSeq     int64
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{tasks: make(map[int64]*task)}
}

// Seed registers a custom_schedule_task row. nextRunAt is the next_run_at
// instant; status is taken verbatim (pass taskStatusEnabled for enabled, 0 for
// disabled); scheduleType must be one of the customschedule schedule types and
// intervalSec/weeks/hours are the nullable schedule fields. A repeated Seed for
// the same id overwrites the row.
func (m *MemoryStore) Seed(id int64, name, scheduleType string, status int, intervalSec *int64, weeks, hours *string, nextRunAt time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[id] = &task{
		id:           id,
		name:         name,
		scheduleType: scheduleType,
		intervalSec:  cloneInt64Ptr(intervalSec),
		weeks:        cloneStringPtr(weeks),
		hours:        cloneStringPtr(hours),
		status:       status,
		nextRunAt:    nextRunAt,
	}
}

// DueTasks implements Store.
func (m *MemoryStore) DueTasks(_ context.Context, now time.Time, limit int) ([]DueTask, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var due []DueTask
	for _, t := range m.tasks {
		if t.status != taskStatusEnabled {
			continue
		}
		if t.nextRunAt.After(now) {
			continue
		}
		due = append(due, DueTask{
			ID:           t.id,
			Name:         t.name,
			ScheduleType: t.scheduleType,
			IntervalSec:  cloneInt64Ptr(t.intervalSec),
			Weeks:        cloneStringPtr(t.weeks),
			Hours:        cloneStringPtr(t.hours),
			NextRunAt:    t.nextRunAt,
			LastRunAt:    cloneTimePtr(t.lastRunAt),
		})
	}
	sort.Slice(due, func(a, b int) bool { return due[a].ID < due[b].ID })
	if limit > 0 && len(due) > limit {
		due = due[:limit]
	}
	return due, nil
}

// Claim implements Store: a conditional write guarded by prevNextRunAt,
// advancing next_run_at/last_run_at/updated_at and bumping claim_seq.
func (m *MemoryStore) Claim(_ context.Context, id int64, prevNextRunAt, now, nextRunAt time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	t, ok := m.tasks[id]
	if !ok {
		return false, nil
	}
	if !t.nextRunAt.Equal(prevNextRunAt) {
		return false, nil
	}
	t.lastRunAt = &now
	t.nextRunAt = nextRunAt
	t.updatedAt = now
	t.claimSeq++
	return true, nil
}

// TaskAfter returns the stored task's last_run_at/next_run_at/updated_at/
// claim_seq after a run, for test assertions (zero values when the id is
// absent).
func (m *MemoryStore) TaskAfter(id int64) (lastRunAt *time.Time, nextRunAt time.Time, updatedAt time.Time, claimSeq int64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.tasks[id]
	if !ok {
		return nil, time.Time{}, time.Time{}, 0
	}
	return cloneTimePtr(t.lastRunAt), t.nextRunAt, t.updatedAt, t.claimSeq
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

// Compile-time assertion that MemoryStore satisfies Store.
var _ Store = (*MemoryStore)(nil)
