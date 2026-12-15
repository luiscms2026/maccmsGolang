package retention

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 `stat_session` and `stat_retention` tables;
// MemoryStore backs tests and local development.
type Store interface {
	// DistinctVisitors returns the set of distinct (ip_truncated,
	// device_category) visitors whose stat_session.started_at falls in the
	// half-open [from, to) window. from/to are "Y-m-d H:i:s" strings so the
	// comparison is a plain lexicographic one, exactly like v11's string
	// datetimes.
	DistinctVisitors(ctx context.Context, from, to string) (map[VisitorKey]struct{}, error)

	// UpsertCell replaces the cell for (cohort_date, cohort_type,
	// interval_days): in one transaction DELETE the existing row then INSERT
	// the new one. The uk_cohort_type_interval unique key backs this
	// idempotent design (no conditional update). computed_at/created_at/
	// updated_at are stamped by the store's own clock.
	UpsertCell(ctx context.Context, cell Cell) error
}

// cellKey builds the map key for one retention cell: the columns of the
// uk_cohort_type_interval unique index.
func cellKey(cohortDate, cohortType string, interval int) string {
	return cohortDate + "|" + cohortType + "|" + strconv.Itoa(interval)
}

// sessionRow is a stat_session row as far as this slice needs it: the
// approximate-visitor identity and the started_at timestamp used to place the
// visitor in a cohort/return window.
type sessionRow struct {
	IPTruncated    string
	DeviceCategory string
	StartedAt      string
}

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the window deduplication and the DELETE+INSERT
// upsert semantics the GORM adapter provides.
type MemoryStore struct {
	mu       sync.Mutex
	sessions []sessionRow
	cells    map[string]Cell

	// Now produces the upsert timestamp; override in tests. Defaults to
	// time.Now.
	Now func() time.Time
}

// NewMemoryStore returns an empty in-memory Store with Now = time.Now.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		cells: make(map[string]Cell),
		Now:   time.Now,
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// SeedSession inserts a synthetic stat_session row for test setup. startedAt
// must be in "2006-01-02 15:04:05" layout so the window comparison is correct.
func (m *MemoryStore) SeedSession(ipTruncated, deviceCategory, startedAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = append(m.sessions, sessionRow{
		IPTruncated:    ipTruncated,
		DeviceCategory: deviceCategory,
		StartedAt:      startedAt,
	})
}

// DistinctVisitors implements Store.
func (m *MemoryStore) DistinctVisitors(_ context.Context, from, to string) (map[VisitorKey]struct{}, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	set := make(map[VisitorKey]struct{})
	for _, s := range m.sessions {
		if s.StartedAt >= from && s.StartedAt < to {
			set[VisitorKey{IPTruncated: s.IPTruncated, DeviceCategory: s.DeviceCategory}] = struct{}{}
		}
	}
	return set, nil
}

// UpsertCell implements Store: delete the existing cell for the unique key,
// then insert the new one (the v11 DELETE+INSERT idempotency design).
func (m *MemoryStore) UpsertCell(_ context.Context, cell Cell) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := cellKey(cell.CohortDate, cell.CohortType, cell.IntervalDays)
	delete(m.cells, key)
	m.cells[key] = cell
	return nil
}

// Cells returns a defensive copy of every persisted cell, ordered by
// (cohort_date, interval_days) so test assertions are deterministic.
func (m *MemoryStore) Cells() []Cell {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Cell, 0, len(m.cells))
	for _, c := range m.cells {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CohortDate != out[j].CohortDate {
			return out[i].CohortDate < out[j].CohortDate
		}
		return out[i].IntervalDays < out[j].IntervalDays
	})
	return out
}

// CellCount returns the number of persisted cells.
func (m *MemoryStore) CellCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.cells)
}

// Cell returns the persisted cell for (cohortDate, cohortType, interval), or
// false when absent.
func (m *MemoryStore) Cell(cohortDate, cohortType string, interval int) (Cell, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cells[cellKey(cohortDate, cohortType, interval)]
	return c, ok
}
