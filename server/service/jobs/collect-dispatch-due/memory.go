package collectdispatchdue

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the SQL semantics faithfully:
//
//   - a sync job whose next_run_at is nil is never due (SQL `<=` on NULL is
//     not true); a row whose type is federation_recent or whose status is not
//     enabled is excluded; the due selection is ordered id ascending and
//     capped at limit;
//   - Claim is a conditional write: it only advances a row whose next_run_at
//     still equals the value the caller read, and reports false otherwise
//     (mirroring a 0-row conditional UPDATE);
//   - ResetStuckCollectRuns only touches running rows whose updated_at is
//     strictly older than threshold.
type MemoryStore struct {
	mu   sync.RWMutex
	jobs map[int64]*syncJob
	runs map[int64]*collectRun
}

type syncJob struct {
	id          int64
	typ         string
	status      int
	intervalSec int
	lastRunAt   *string
	nextRunAt   *string
	updatedAt   string
}

type collectRun struct {
	id        int64
	status    int
	updatedAt string
	lastError *string
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		jobs: make(map[int64]*syncJob),
		runs: make(map[int64]*collectRun),
	}
}

// SeedSyncJob registers an ext_sync_job row. nextRunAt is the next_run_at
// datetime string (nil = NULL = never due); typ defaults to "feed_recent" when
// empty; status is taken verbatim (pass 1 for enabled, 0 for disabled). A
// repeated Seed for the same id overwrites the row.
func (m *MemoryStore) SeedSyncJob(id int64, typ string, status int, intervalSec int, nextRunAt *string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if typ == "" {
		typ = "feed_recent"
	}
	m.jobs[id] = &syncJob{
		id:          id,
		typ:         typ,
		status:      status,
		intervalSec: intervalSec,
		nextRunAt:   cloneStr(nextRunAt),
		updatedAt:   "",
	}
}

// SeedCollectRun registers a collect_run row with the given status and
// updatedAt datetime string.
func (m *MemoryStore) SeedCollectRun(id int64, status int, updatedAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[id] = &collectRun{id: id, status: status, updatedAt: updatedAt}
}

// DueSyncJobs implements Store.
func (m *MemoryStore) DueSyncJobs(_ context.Context, now string, limit int) ([]SyncJobRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var due []SyncJobRow
	for _, j := range m.jobs {
		if j.typ == federationJobType {
			continue
		}
		if j.status != syncJobStatusEnabled {
			continue
		}
		if j.nextRunAt == nil {
			continue
		}
		if *j.nextRunAt > now {
			continue
		}
		due = append(due, SyncJobRow{ID: j.id, NextRunAt: *j.nextRunAt, IntervalSec: j.intervalSec})
	}
	sort.Slice(due, func(a, b int) bool { return due[a].ID < due[b].ID })
	if limit > 0 && len(due) > limit {
		due = due[:limit]
	}
	return due, nil
}

// Claim implements Store: a conditional write guarded by prevNextRunAt.
func (m *MemoryStore) Claim(_ context.Context, id int64, prevNextRunAt, now, nextRunAt string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	j, ok := m.jobs[id]
	if !ok {
		return false, nil
	}
	if j.nextRunAt == nil || *j.nextRunAt != prevNextRunAt {
		return false, nil
	}
	j.lastRunAt = &now
	j.nextRunAt = &nextRunAt
	j.updatedAt = now
	return true, nil
}

// ResetStuckCollectRuns implements Store: flips running runs whose updated_at
// is strictly older than threshold to failed with the watchdog message.
func (m *MemoryStore) ResetStuckCollectRuns(_ context.Context, threshold, now string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	reset := 0
	for _, r := range m.runs {
		if r.status != collectRunStatusRunning {
			continue
		}
		if r.updatedAt >= threshold {
			continue
		}
		r.status = collectRunStatusFailed
		msg := watchdogMessage
		r.lastError = &msg
		r.updatedAt = now
		reset++
	}
	return reset, nil
}

// SyncJobAfter returns the stored sync job's last_run_at/next_run_at/updated_at
// after a run, for test assertions (nil when the id is absent).
func (m *MemoryStore) SyncJobAfter(id int64) (lastRunAt, nextRunAt, updatedAt *string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil, nil, nil
	}
	return j.lastRunAt, j.nextRunAt, &j.updatedAt
}

// CollectRunAfter returns the stored collect_run's status/lastError/updatedAt
// after a run, for test assertions (nil when the id is absent).
func (m *MemoryStore) CollectRunAfter(id int64) (status int, lastError *string, updatedAt string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.runs[id]
	if !ok {
		return 0, nil, ""
	}
	return r.status, r.lastError, r.updatedAt
}

// cloneStr returns a copy of s (nil-safe), so MemoryStore never aliases a
// caller's string pointer.
func cloneStr(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

// Compile-time assertion that MemoryStore satisfies Store.
var _ Store = (*MemoryStore)(nil)
