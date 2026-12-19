package statrollup

import (
	"context"
	"sync"
)

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 stat_session / stat_pv / stat_event /
// stat_hour / stat_day tables (created by migrations, not here); MemoryStore
// backs tests and local development.
type Store interface {
	// ComputeMetrics computes the aggregate metrics for the half-open
	// [from, to) window (from/to are "Y-m-d H:i:s" strings so the comparison
	// is a plain lexicographic one, exactly like v11's string datetimes):
	//
	//   - pv_count  = COUNT(stat_pv) in [from, to);
	//   - session_count / uv_count = one scan over stat_session whose
	//     started_at is in [from, to), with uv_count = COUNT(DISTINCT
	//     NULLIF(visitor_id, empty-string));
	//   - bounce_session_count = those sessions whose session_id has at most
	//     one stat_pv row across its entire lifetime (correlated subquery,
	//     not limited to the window);
	//   - event_counts = GROUP BY event_name over stat_event in [from, to).
	ComputeMetrics(ctx context.Context, from, to string) (Metrics, error)

	// UpsertHour replaces the stat_hour row for bucketStart: in one
	// transaction DELETE the existing row then INSERT the new one (the
	// uk_bucket_start unique key backs this idempotent design). The
	// computed_at/created_at/updated_at timestamps are stamped by the store's
	// own clock.
	UpsertHour(ctx context.Context, bucketStart string, m Metrics) error

	// UpsertDay replaces the stat_day row for bucketDate, with the same
	// DELETE+INSERT idempotent semantics backed by uk_bucket_date.
	UpsertDay(ctx context.Context, bucketDate string, m Metrics) error
}

// sessionRow is a stat_session row as far as this slice needs it: the session
// identity, the anonymous visitor_id (issue #1950 UV), and the started_at
// timestamp that places the session in a bucket.
type sessionRow struct {
	SessionID string
	VisitorID string
	StartedAt string
}

// pvRow is a stat_pv row: the session it belongs to and its created_at.
type pvRow struct {
	SessionID string
	CreatedAt string
}

// eventRow is a stat_event row: the event name and its created_at.
type eventRow struct {
	EventName string
	CreatedAt string
}

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the window aggregation and the DELETE+INSERT
// upsert semantics the GORM adapter provides.
type MemoryStore struct {
	mu       sync.Mutex
	sessions []sessionRow
	pvs      []pvRow
	events   []eventRow
	hours    map[string]Metrics
	days     map[string]Metrics
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		hours: make(map[string]Metrics),
		days:  make(map[string]Metrics),
	}
}

// SeedSession inserts a synthetic stat_session row for test setup. startedAt
// must be in "2006-01-02 15:04:05" layout so the window comparison is correct.
func (m *MemoryStore) SeedSession(sessionID, visitorID, startedAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = append(m.sessions, sessionRow{
		SessionID: sessionID,
		VisitorID: visitorID,
		StartedAt: startedAt,
	})
}

// SeedPV inserts a synthetic stat_pv row for test setup. createdAt must be in
// "2006-01-02 15:04:05" layout.
func (m *MemoryStore) SeedPV(sessionID, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pvs = append(m.pvs, pvRow{SessionID: sessionID, CreatedAt: createdAt})
}

// SeedEvent inserts a synthetic stat_event row for test setup.
func (m *MemoryStore) SeedEvent(eventName, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, eventRow{EventName: eventName, CreatedAt: createdAt})
}

// ComputeMetrics implements Store.
func (m *MemoryStore) ComputeMetrics(_ context.Context, from, to string) (Metrics, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	pv := 0
	for _, r := range m.pvs {
		if r.CreatedAt >= from && r.CreatedAt < to {
			pv++
		}
	}

	sessionCount := 0
	uvSet := make(map[string]struct{})
	bounce := 0
	for _, r := range m.sessions {
		if r.StartedAt < from || r.StartedAt >= to {
			continue
		}
		sessionCount++
		if r.VisitorID != "" {
			uvSet[r.VisitorID] = struct{}{}
		}
		if m.lifetimePVCount(r.SessionID) <= 1 {
			bounce++
		}
	}

	events := make(map[string]int)
	for _, r := range m.events {
		if r.CreatedAt >= from && r.CreatedAt < to {
			events[r.EventName]++
		}
	}

	return Metrics{
		PvCount:            pv,
		UvCount:            len(uvSet),
		SessionCount:       sessionCount,
		BounceSessionCount: bounce,
		EventCounts:        events,
	}, nil
}

// lifetimePVCount returns the total number of stat_pv rows for sessionID across
// the session's entire lifetime (not limited to any window), matching v11's
// correlated subquery for the bounce definition.
func (m *MemoryStore) lifetimePVCount(sessionID string) int {
	n := 0
	for _, r := range m.pvs {
		if r.SessionID == sessionID {
			n++
		}
	}
	return n
}

// UpsertHour implements Store: overwrite the bucket's metrics (delete+insert
// is a no-op on a map key, exactly the idempotent effect of the GORM adapter).
func (m *MemoryStore) UpsertHour(_ context.Context, bucketStart string, mm Metrics) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hours[bucketStart] = cloneMetrics(mm)
	return nil
}

// UpsertDay implements Store.
func (m *MemoryStore) UpsertDay(_ context.Context, bucketDate string, mm Metrics) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.days[bucketDate] = cloneMetrics(mm)
	return nil
}

// HourCount returns the number of persisted stat_hour buckets (test helper).
func (m *MemoryStore) HourCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.hours)
}

// DayCount returns the number of persisted stat_day buckets (test helper).
func (m *MemoryStore) DayCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.days)
}

// Hour returns the persisted stat_hour metrics for bucketStart, or false when
// absent (test helper).
func (m *MemoryStore) Hour(bucketStart string) (Metrics, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mm, ok := m.hours[bucketStart]
	return cloneMetrics(mm), ok
}

// Day returns the persisted stat_day metrics for bucketDate, or false when
// absent (test helper).
func (m *MemoryStore) Day(bucketDate string) (Metrics, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mm, ok := m.days[bucketDate]
	return cloneMetrics(mm), ok
}

// cloneMetrics returns a defensive copy of mm (the EventCounts map is copied so
// callers cannot mutate the store through a returned reference).
func cloneMetrics(mm Metrics) Metrics {
	mm.EventCounts = cloneEventCounts(mm.EventCounts)
	return mm
}

// cloneEventCounts returns a defensive copy of a map (nil-safe).
func cloneEventCounts(m map[string]int) map[string]int {
	if m == nil {
		return nil
	}
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
