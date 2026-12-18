package metricseries

import (
	"context"
	"sort"
	"sync"
)

// Row is one pre-aggregated metric row as the Store returns it. SumValue and
// MaxValue are nil when the underlying column is NULL (a pure counter has both
// NULL; a gauge has both set). MinuteCount is the metric_hour.minute_count
// column: nil when NULL (rows aggregated before the column existed), which
// makes the hour-counter path fall back to event_count.
type Row struct {
	Metric      string
	Tag         string
	BucketUnix  int64 // bucket_start as unix seconds (minute/hour epoch)
	EventCount  int64
	SumValue    *float64
	MaxValue    *float64
	MinuteCount *int64
}

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 metric_minute / metric_hour tables; MemoryStore
// backs tests and local development.
type Store interface {
	// SelectRows reads the pre-aggregated metric table for granularity ("min"
	// | "hour") and returns the rows whose (metric, tag) matches one of pairs
	// exactly and whose bucket_start falls in [fromUnix, toUnix] (both ends
	// inclusive, unix seconds), ordered by bucket_start.
	SelectRows(ctx context.Context, granularity string, pairs []Pair, fromUnix, toUnix int64) ([]Row, error)
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// faithfully emulates the exact-(metric,tag) matching and the bucket window the
// GORM adapter provides.
type MemoryStore struct {
	mu   sync.Mutex
	rows []memRow
}

type memRow struct {
	granularity string
	metric      string
	tag         string
	bucketUnix  int64
	eventCount  int64
	sumValue    *float64
	maxValue    *float64
	minuteCount *int64
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// Seed inserts one synthetic metric row. bucketUnix is bucket_start as unix
// seconds. Only pass minuteCount for hour granularity.
func (m *MemoryStore) Seed(granularity, metric, tag string, bucketUnix int64, eventCount int64, sumValue, maxValue *float64, minuteCount *int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append(m.rows, memRow{
		granularity: granularity,
		metric:      metric,
		tag:         tag,
		bucketUnix:  bucketUnix,
		eventCount:  eventCount,
		sumValue:    sumValue,
		maxValue:    maxValue,
		minuteCount: minuteCount,
	})
}

// SelectRows implements Store.
func (m *MemoryStore) SelectRows(_ context.Context, granularity string, pairs []Pair, fromUnix, toUnix int64) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	want := make(map[string]struct{}, len(pairs))
	for _, p := range pairs {
		want[p.Metric+"|"+p.Tag] = struct{}{}
	}

	out := make([]Row, 0)
	for _, r := range m.rows {
		if r.granularity != granularity {
			continue
		}
		if _, ok := want[r.metric+"|"+r.tag]; !ok {
			continue
		}
		if r.bucketUnix < fromUnix || r.bucketUnix > toUnix {
			continue
		}
		out = append(out, Row{
			Metric:      r.metric,
			Tag:         r.tag,
			BucketUnix:  r.bucketUnix,
			EventCount:  r.eventCount,
			SumValue:    r.sumValue,
			MaxValue:    r.maxValue,
			MinuteCount: r.minuteCount,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BucketUnix != out[j].BucketUnix {
			return out[i].BucketUnix < out[j].BucketUnix
		}
		return out[i].Metric < out[j].Metric
	})
	return out, nil
}
