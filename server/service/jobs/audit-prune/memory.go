package auditprune

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the strict `< threshold` delete and the
// append-only self-record insertion the GORM adapter provides.
type MemoryStore struct {
	mu      sync.Mutex
	nextID  int64
	rows    map[int64]memoryRow
	records []PruneRecord
}

// memoryRow is the minimal admin_audit row view the prune slice needs: the
// identity and the retention timestamp. The self-record is tracked separately
// (records) so tests can assert its exact field values.
type memoryRow struct {
	ID        int64
	CreatedAt time.Time
}

// NewMemoryStore returns an empty in-memory Store seeded with the given rows'
// created_at timestamps. IDs are assigned 1..N in seed order.
func NewMemoryStore(createdAt ...time.Time) *MemoryStore {
	m := &MemoryStore{rows: make(map[int64]memoryRow)}
	for _, c := range createdAt {
		m.nextID++
		m.rows[m.nextID] = memoryRow{ID: m.nextID, CreatedAt: c}
	}
	return m
}

// DeleteOlderThan implements Store: remove rows whose CreatedAt is strictly
// before threshold (v11 `where created_at < threshold`).
func (m *MemoryStore) DeleteOlderThan(_ context.Context, threshold time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var deleted int64
	for id, r := range m.rows {
		if r.CreatedAt.Before(threshold) {
			delete(m.rows, id)
			deleted++
		}
	}
	return deleted, nil
}

// InsertPruneRecord implements Store: append the self-record.
func (m *MemoryStore) InsertPruneRecord(_ context.Context, rec PruneRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, rec)
	return nil
}

// Snapshot returns the surviving row ids (sorted ascending) and the appended
// self-records, for test assertions. The caller must not mutate the returned
// slice.
func (m *MemoryStore) Snapshot() (ids []int64, records []PruneRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids = make([]int64, 0, len(m.rows))
	for _, r := range m.rows {
		ids = append(ids, r.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, append([]PruneRecord(nil), m.records...)
}
