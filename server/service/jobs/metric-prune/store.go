package metricprune

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Store is the persistence boundary for the prune slice. The integrator
// implements it against the `metric_hour` / `metric_minute` tables; MemoryStore
// backs tests and local development. The two methods are deliberately separate
// so the service can reproduce the v11 command's two passes (hour prune first,
// then the minute prune) and the GORM adapter can express each DELETE 1:1.
type Store interface {
	// DeleteHourOlderThan physically removes every metric_hour row whose
	// bucket_start is strictly older than threshold, returning the rows
	// affected (v11 `where('bucket_start', '<', $threshold)->delete()`).
	DeleteHourOlderThan(ctx context.Context, threshold time.Time) (int64, error)

	// DeleteMinuteOlderThan physically removes every metric_minute row whose
	// bucket_start is strictly older than threshold, returning the rows
	// affected.
	DeleteMinuteOlderThan(ctx context.Context, threshold time.Time) (int64, error)
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// models the SQL semantics faithfully: only rows with `bucket_start <
// threshold` are removed (the boundary row survives).
type MemoryStore struct {
	mu      sync.Mutex
	hours   []time.Time
	minutes []time.Time
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// SeedHour inserts one synthetic metric_hour row at the given bucket start.
func (m *MemoryStore) SeedHour(bucket time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hours = append(m.hours, bucket)
}

// SeedMinute inserts one synthetic metric_minute row at the given bucket start.
func (m *MemoryStore) SeedMinute(bucket time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.minutes = append(m.minutes, bucket)
}

// DeleteHourOlderThan implements Store.
func (m *MemoryStore) DeleteHourOlderThan(_ context.Context, threshold time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.hours[:0:0]
	var deleted int64
	for _, b := range m.hours {
		if b.Before(threshold) {
			deleted++
			continue
		}
		kept = append(kept, b)
	}
	m.hours = kept
	return deleted, nil
}

// DeleteMinuteOlderThan implements Store.
func (m *MemoryStore) DeleteMinuteOlderThan(_ context.Context, threshold time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.minutes[:0:0]
	var deleted int64
	for _, b := range m.minutes {
		if b.Before(threshold) {
			deleted++
			continue
		}
		kept = append(kept, b)
	}
	m.minutes = kept
	return deleted, nil
}

// HourBuckets returns the surviving metric_hour bucket starts in ascending
// order (test helper).
func (m *MemoryStore) HourBuckets() []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append([]time.Time(nil), m.hours...)
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

// MinuteBuckets returns the surviving metric_minute bucket starts in ascending
// order (test helper).
func (m *MemoryStore) MinuteBuckets() []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append([]time.Time(nil), m.minutes...)
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

// HourCount returns the number of surviving metric_hour rows (test helper).
func (m *MemoryStore) HourCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.hours)
}

// MinuteCount returns the number of surviving metric_minute rows (test helper).
func (m *MemoryStore) MinuteCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.minutes)
}
