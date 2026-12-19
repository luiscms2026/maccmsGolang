package statrolluphour

import (
	"context"
	"sort"
	"sync"
)

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 `stat_session` / `stat_pv` / `stat_event`
// detail tables (read) and `stat_hour` / `stat_hour_dim` aggregates (write);
// MemoryStore backs tests and local development.
type Store interface {
	// Metrics computes the window aggregates over the half-open [from, to)
	// window (v11 StatRollupService::computeMetrics). from/to are "Y-m-d H:i:s"
	// strings, so the comparison is a plain lexicographic one.
	Metrics(ctx context.Context, from, to string) (Metrics, error)

	// HourDims computes the stat_hour_dim rows for the window: one "all" row
	// plus one "device" row per distinct device_type (v11
	// StatReportRollup::computeHourDims).
	HourDims(ctx context.Context, from, to string) ([]DimRow, error)

	// UpsertHour replaces the aggregate rows for bucket_start: in one
	// transaction DELETE the existing stat_hour_dim rows, INSERT the new dim
	// rows, DELETE the existing stat_hour row, INSERT the new one. The
	// uk_bucket_start / uk_bucket_dim unique keys back this idempotent design
	// (no conditional update).
	UpsertHour(ctx context.Context, bucketStart string, metrics Metrics, dims []DimRow) error
}

// Detail row shapes (as far as this slice needs them). The v11 detail tables
// carry more columns; only the columns read by rollupHour are modelled.
type sessionRow struct {
	SessionID  string
	VisitorID  string
	DeviceType string
	StartedAt  string
}

type pvRow struct {
	SessionID string
	VisitorID string
	CreatedAt string
}

type eventRow struct {
	EventName string
	CreatedAt string
}

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the window selection, the UV/bounce/device
// grouping and the DELETE+INSERT upsert semantics the GORM adapter provides.
type MemoryStore struct {
	mu       sync.Mutex
	sessions []sessionRow
	pvs      []pvRow
	events   []eventRow
	hours    map[string]Metrics
	hourDims map[string][]DimRow
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		hours:    make(map[string]Metrics),
		hourDims: make(map[string][]DimRow),
	}
}

// SeedSession inserts a synthetic stat_session row for test setup. startedAt
// must be in "2006-01-02 15:04:05" layout so the window comparison is correct.
func (m *MemoryStore) SeedSession(sessionID, visitorID, deviceType, startedAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = append(m.sessions, sessionRow{
		SessionID:  sessionID,
		VisitorID:  visitorID,
		DeviceType: deviceType,
		StartedAt:  startedAt,
	})
}

// SeedPV inserts a synthetic stat_pv row for test setup. createdAt must be in
// "2006-01-02 15:04:05" layout.
func (m *MemoryStore) SeedPV(sessionID, visitorID, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pvs = append(m.pvs, pvRow{SessionID: sessionID, VisitorID: visitorID, CreatedAt: createdAt})
}

// SeedEvent inserts a synthetic stat_event row for test setup. createdAt must
// be in "2006-01-02 15:04:05" layout.
func (m *MemoryStore) SeedEvent(eventName, createdAt string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, eventRow{EventName: eventName, CreatedAt: createdAt})
}

// Metrics implements Store.
func (m *MemoryStore) Metrics(_ context.Context, from, to string) (Metrics, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out Metrics
	out.EventCounts = make(map[string]int)

	for _, p := range m.pvs {
		if p.CreatedAt >= from && p.CreatedAt < to {
			out.PVCount++
		}
	}

	uvSet := make(map[string]struct{})
	for _, s := range m.sessions {
		if s.StartedAt >= from && s.StartedAt < to {
			out.SessionCount++
			if s.VisitorID != "" {
				uvSet[s.VisitorID] = struct{}{}
			}
		}
	}
	out.UVCount = len(uvSet)

	// Bounce: sessions started in the window whose session_id appears at most
	// once across the whole stat_pv table (v11 correlated subquery, no window
	// bound on the PV count).
	for _, s := range m.sessions {
		if s.StartedAt < from || s.StartedAt >= to {
			continue
		}
		total := 0
		for _, p := range m.pvs {
			if p.SessionID == s.SessionID {
				total++
			}
		}
		if total <= 1 {
			out.BounceSessionCount++
		}
	}

	for _, e := range m.events {
		if e.CreatedAt >= from && e.CreatedAt < to {
			out.EventCounts[e.EventName]++
		}
	}

	return out, nil
}

// HourDims implements Store.
func (m *MemoryStore) HourDims(_ context.Context, from, to string) ([]DimRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// session_id → device_type, with ''/missing mapped to "other" (v11
	// IFNULL(NULLIF(s.device_type, ''), 'other')).
	devType := make(map[string]string, len(m.sessions))
	for _, s := range m.sessions {
		d := s.DeviceType
		if d == "" {
			d = "other"
		}
		devType[s.SessionID] = d
	}

	all := DimRow{DimType: "all", DimKey: ""}
	allUV := make(map[string]struct{})
	allSess := make(map[string]struct{})

	type group struct {
		row  DimRow
		uv   map[string]struct{}
		sess map[string]struct{}
	}
	devices := make(map[string]*group)

	for _, p := range m.pvs {
		if p.CreatedAt < from || p.CreatedAt >= to {
			continue
		}
		all.PVCount++
		if p.VisitorID != "" {
			allUV[p.VisitorID] = struct{}{}
		}
		allSess[p.SessionID] = struct{}{}

		key := devType[p.SessionID]
		if key == "" {
			key = "other"
		}
		g := devices[key]
		if g == nil {
			g = &group{
				row:  DimRow{DimType: "device", DimKey: key},
				uv:   make(map[string]struct{}),
				sess: make(map[string]struct{}),
			}
			devices[key] = g
		}
		g.row.PVCount++
		if p.VisitorID != "" {
			g.uv[p.VisitorID] = struct{}{}
		}
		g.sess[p.SessionID] = struct{}{}
	}

	all.UVCount = len(allUV)
	all.SessionCount = len(allSess)

	out := []DimRow{all}
	for _, g := range devices {
		g.row.UVCount = len(g.uv)
		g.row.SessionCount = len(g.sess)
		out = append(out, g.row)
	}
	// Deterministic device ordering for stable assertions.
	sort.Slice(out[1:], func(i, j int) bool { return out[1+i].DimKey < out[1+j].DimKey })

	return out, nil
}

// UpsertHour implements Store: delete the existing dim/aggregate rows for the
// bucket, then insert the freshly computed ones (the v11 DELETE+INSERT
// idempotency design).
func (m *MemoryStore) UpsertHour(_ context.Context, bucketStart string, metrics Metrics, dims []DimRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := metrics
	cp.EventCounts = make(map[string]int, len(metrics.EventCounts))
	for k, v := range metrics.EventCounts {
		cp.EventCounts[k] = v
	}
	m.hours[bucketStart] = cp
	m.hourDims[bucketStart] = append([]DimRow(nil), dims...)
	return nil
}

// Hour returns the persisted stat_hour metrics for bucketStart, or false when
// absent.
func (m *MemoryStore) Hour(bucketStart string) (Metrics, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.hours[bucketStart]
	if !ok {
		return Metrics{}, false
	}
	out := v
	out.EventCounts = make(map[string]int, len(v.EventCounts))
	for k, n := range v.EventCounts {
		out.EventCounts[k] = n
	}
	return out, true
}

// HourDimsAt returns the persisted dim rows for bucketStart.
func (m *MemoryStore) HourDimsAt(bucketStart string) []DimRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]DimRow(nil), m.hourDims[bucketStart]...)
}

// HourBucketCount returns the number of distinct persisted hour buckets.
func (m *MemoryStore) HourBucketCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.hours)
}
