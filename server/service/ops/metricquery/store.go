package metricquery

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Row is one pre-aggregated metric row as the Store returns it (v11
// MetricQueryService::selectRows result element). SumValue/MaxValue/MinValue
// are nil when the underlying column is NULL: a pure counter has sum_value
// NULL, and only gauge metrics carry max_value/min_value. After the final v11
// migration set all three metric_* tables carry nullable
// sum_value/max_value/min_value columns, so the Store returns whatever is
// actually present in the row.
type Row struct {
	Bucket     string   `gorm:"column:bucket"`
	Tag        string   `gorm:"column:tag"`
	EventCount int64    `gorm:"column:event_count"`
	SumValue   *float64 `gorm:"column:sum_value"`
	MaxValue   *float64 `gorm:"column:max_value"`
	MinValue   *float64 `gorm:"column:min_value"`
}

// Store is the persistence boundary for this slice. A GORM adapter implements
// it in production over the v11 metric_minute / metric_hour / metric_day
// tables; MemoryStore backs tests and local development.
//
// By the time Timeseries calls SelectRows, granularity is already normalized to
// "minute"/"hour"/"day" and from/to are already validated "Y-m-d" dates.
type Store interface {
	// SelectRows reads the pre-aggregated metric table for granularity and
	// returns the rows for metric within the window, ordered by bucket then
	// tag. When tag != nil only that tag is returned; when nil every tag is.
	//
	// minute/hour window on bucket_start: [from 00:00:00, to+1day 00:00:00);
	// day window on bucket_date: [from, to] inclusive.
	SelectRows(ctx context.Context, granularity, metric, from, to string, tag *string) ([]Row, error)
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// faithfully emulates the per-granularity windowing and the bucket/tag ordering
// the GORM adapter provides.
type MemoryStore struct {
	mu   sync.Mutex
	rows []memRow
}

type memRow struct {
	granularity string
	metric      string
	tag         string
	bucket      string
	eventCount  int64
	sumValue    *float64
	maxValue    *float64
	minValue    *float64
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// Seed inserts one synthetic metric row. bucket is "Y-m-d H:i:s" for
// minute/hour granularity and "Y-m-d" for day granularity.
func (m *MemoryStore) Seed(granularity, metric, tag, bucket string, eventCount int64, sumValue, maxValue, minValue *float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append(m.rows, memRow{
		granularity: granularity,
		metric:      metric,
		tag:         tag,
		bucket:      bucket,
		eventCount:  eventCount,
		sumValue:    sumValue,
		maxValue:    maxValue,
		minValue:    minValue,
	})
}

// SelectRows implements Store.
func (m *MemoryStore) SelectRows(_ context.Context, granularity, metric, from, to string, tag *string) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Row, 0)
	for _, r := range m.rows {
		if r.granularity != granularity || r.metric != metric {
			continue
		}
		if tag != nil && r.tag != *tag {
			continue
		}
		if !inWindow(granularity, r.bucket, from, to) {
			continue
		}
		out = append(out, Row{
			Bucket:     r.bucket,
			Tag:        r.tag,
			EventCount: r.eventCount,
			SumValue:   r.sumValue,
			MaxValue:   r.maxValue,
			MinValue:   r.minValue,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bucket != out[j].Bucket {
			return out[i].Bucket < out[j].Bucket
		}
		return out[i].Tag < out[j].Tag
	})
	return out, nil
}

// inWindow mirrors v11 selectRows: minute/hour compare bucket_start in
// [from 00:00:00, to+1day 00:00:00); day compares bucket_date in [from, to].
// All values are fixed-width "Y-m-d" / "Y-m-d H:i:s" strings, so a lexicographic
// compare is exact (the same trick as v11's string datetimes).
func inWindow(granularity, bucket, from, to string) bool {
	if granularity == GranularityDay {
		return bucket >= from && bucket <= to
	}
	lo := from + " 00:00:00"
	hi := nextDay(to) + " 00:00:00"
	return bucket >= lo && bucket < hi
}

// nextDay returns the "Y-m-d" date one day after d. It is a pure date shift, so
// it cannot cross a DST boundary the way a 24h-duration add would.
func nextDay(d string) string {
	t, err := time.Parse(DateLayout, d)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, 1).Format(DateLayout)
}
