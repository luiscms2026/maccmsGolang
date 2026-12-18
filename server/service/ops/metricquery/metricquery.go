// Package metricquery implements the D15「监控指标查询」slice of the ops
// domain: MetricQueryService (v11 app/common/service/metric/MetricQueryService.php),
// the read side of GET /admin/metrics/timeseries|snapshot (casbin metric.read).
//
//   - Timeseries reads the pre-aggregated tables metric_minute / metric_hour /
//     metric_day (written by metric:flush-minute and metric:rollup, never
//     computed in the request path). Granularity range caps are rejected
//     outright with 422 rather than silently truncated (阶段 16 取舍 6): minute
//     3 days, hour 31 days, day 366 days. A from-after-to, a malformed date,
//     or an over-limit span is 422; an unknown metric name is 422 (validated
//     against metrics.KNOWN_METRICS, the single authoritative whitelist — this
//     package does not keep a second copy).
//   - Snapshot is a real-time read that does NOT touch metric_hour/metric_day
//     (those answer "a completed hour/day in the past", not "now"): queue_backlog
//     comes from a BacklogProbe seam (v11 QueueBacklogProbe, 12B) and
//     sse_connections from an SseConnectionCounter seam (v11
//     SseConnectionLimiter::count(), 9A). The SSE count is per-node (the
//     limiter's counter key is scoped by node id) — under a multi-node
//     deployment this endpoint reflects only the node handling the request,
//     never a fake global total.
//
// The granularity parameter falls back to "day" for any unrecognised value,
// exactly like v11's match ... default branches (for both the range cap and the
// table selection).
package metricquery

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// Granularities recognised by Timeseries. Any other string falls back to Day.
const (
	GranularityMinute = "minute"
	GranularityHour   = "hour"
	GranularityDay    = "day"
)

// Range caps (v11 MetricQueryService TIMESERIES_MAX_RANGE_DAYS_*).
const (
	MaxRangeDaysMinute = 3
	MaxRangeDaysHour   = 31
	MaxRangeDaysDay    = 366
)

// Date layouts mirroring v11 date('Y-m-d') / date('Y-m-d H:i:s').
const (
	DateLayout     = "2006-01-02"
	DateTimeLayout = "2006-01-02 15:04:05"
)

// MetricTimeseriesQuery is the input for Timeseries (v11 timeseries() args).
type MetricTimeseriesQuery struct {
	Metric      string  // metric name, must be in metrics.KNOWN_METRICS
	Granularity string  // "minute" | "hour" | "day"; anything else → "day"
	From        string  // "Y-m-d" inclusive start
	To          string  // "Y-m-d" inclusive end
	Tag         *string // optional single-tag filter (nil = all tags)
	MergeTags   bool    // collapse all tags into one row per bucket
}

// MetricBucket is one output row (v11 timeseries() result element).
type MetricBucket struct {
	Bucket     string   `json:"bucket"`
	Metric     string   `json:"metric"`
	Tag        string   `json:"tag"`
	EventCount int64    `json:"event_count"`
	SumValue   *float64 `json:"sum_value"`
	MaxValue   *float64 `json:"max_value"`
	MinValue   *float64 `json:"min_value"`
	AvgValue   *float64 `json:"avg_value"`
}

// MetricSnapshot is the Snapshot result (v11 snapshot() return shape).
type MetricSnapshot struct {
	GeneratedAt    string                    `json:"generated_at"`
	QueueBacklog   map[string]map[string]int `json:"queue_backlog"`
	SSEConnections int64                     `json:"sse_connections"`
}

// BacklogProbe is the queue-backlog seam (v11 QueueBacklogProbe::collect):
// connection name → queue name → backlog count. The production adapter is wired
// by the integrator (12B); a nil probe reports an empty map.
type BacklogProbe interface {
	Collect(ctx context.Context) (map[string]map[string]int, error)
}

// SseConnectionCounter is the per-node SSE connection counter seam (v11
// SseConnectionLimiter::count). *sse.SseConnectionLimiter satisfies it via its
// Count method; the count is scoped to the current node, not the whole site.
type SseConnectionCounter interface {
	Count(ctx context.Context, now int64) (int64, error)
}

// MetricQueryService is the read contract for monitoring metrics. Construct
// with NewMetricQueryService; the zero value is not usable (store must be
// non-nil).
type MetricQueryService struct {
	store      Store
	backlog    BacklogProbe
	sseCounter SseConnectionCounter
	now        func() time.Time
}

// Option configures a MetricQueryService.
type Option func(*MetricQueryService)

// WithClock overrides the time source (used by tests to freeze Snapshot's
// generated_at and the SSE-count now timestamp).
func WithClock(now func() time.Time) Option {
	return func(s *MetricQueryService) { s.now = now }
}

// NewMetricQueryService builds a MetricQueryService. backlog/sseCounter may be
// nil (Snapshot then reports an empty backlog / zero connections); store must
// be non-nil for Timeseries.
func NewMetricQueryService(store Store, backlog BacklogProbe, sseCounter SseConnectionCounter, opts ...Option) *MetricQueryService {
	s := &MetricQueryService{
		store:      store,
		backlog:    backlog,
		sseCounter: sseCounter,
		now:        time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Timeseries returns the pre-aggregated metric buckets for q. It rejects an
// unknown metric, an invalid/reversed range, or a span over the granularity cap
// with a validation_failed error (422) before touching the store. A nil query
// is a validation_failed rejection rather than a panic.
func (s *MetricQueryService) Timeseries(ctx context.Context, q *MetricTimeseriesQuery) ([]*MetricBucket, error) {
	if q == nil {
		return nil, wrapValidation("nil query")
	}
	if !knownMetric(q.Metric) {
		return nil, wrapValidation("unknown metric: " + q.Metric)
	}
	granularity := normalizeGranularity(q.Granularity)
	if err := assertRange(q.From, q.To, maxRangeDays(granularity)); err != nil {
		return nil, err
	}

	rows, err := s.store.SelectRows(ctx, granularity, q.Metric, q.From, q.To, q.Tag)
	if err != nil {
		return nil, err
	}
	if q.MergeTags {
		rows = mergeRows(rows)
	}
	return buildBuckets(q.Metric, rows), nil
}

// Snapshot returns a real-time snapshot: the queue backlog (via the probe) and
// the per-node SSE connection count. It never reads metric_hour/metric_day.
func (s *MetricQueryService) Snapshot(ctx context.Context) (*MetricSnapshot, error) {
	now := s.now()
	unix := now.Unix()

	var backlog map[string]map[string]int
	if s.backlog != nil {
		var err error
		backlog, err = s.backlog.Collect(ctx)
		if err != nil {
			return nil, err
		}
	}
	if backlog == nil {
		backlog = map[string]map[string]int{}
	}

	var sse int64
	if s.sseCounter != nil {
		var err error
		sse, err = s.sseCounter.Count(ctx, unix)
		if err != nil {
			return nil, err
		}
	}

	return &MetricSnapshot{
		GeneratedAt:    now.Format(DateTimeLayout),
		QueueBacklog:   backlog,
		SSEConnections: sse,
	}, nil
}

// normalizeGranularity maps any non-minute/hour granularity to "day", the v11
// match ... default for both the range cap and the table selection.
func normalizeGranularity(g string) string {
	switch g {
	case GranularityMinute, GranularityHour:
		return g
	default:
		return GranularityDay
	}
}

// maxRangeDays returns the inclusive day-span cap for granularity.
func maxRangeDays(granularity string) int {
	switch granularity {
	case GranularityMinute:
		return MaxRangeDaysMinute
	case GranularityHour:
		return MaxRangeDaysHour
	default:
		return MaxRangeDaysDay
	}
}

// knownMetric reports whether metric is in metrics.KNOWN_METRICS (the single
// authoritative whitelist owned by the metrics package).
func knownMetric(metric string) bool {
	for _, m := range metrics.KNOWN_METRICS {
		if m == metric {
			return true
		}
	}
	return false
}

// assertRange mirrors v11 MetricQueryService::assertRange: both endpoints must
// parse as "Y-m-d", from must not be after to, and the inclusive day count
// ((to-from)/86400 + 1) must not exceed maxDays.
func assertRange(from, to string, maxDays int) error {
	fromT, ok := parseDay(from)
	if !ok {
		return wrapValidation("invalid from date")
	}
	toT, ok := parseDay(to)
	if !ok {
		return wrapValidation("invalid to date")
	}
	if toT.Before(fromT) {
		return wrapValidation("from must not be after to")
	}
	spanDays := int(toT.Sub(fromT)/(24*time.Hour)) + 1
	if spanDays > maxDays {
		return wrapValidation("range exceeds maximum days")
	}
	return nil
}

func parseDay(s string) (time.Time, bool) {
	t, err := time.Parse(DateLayout, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// mergeRows collapses all tags within one bucket into a single row with tag ""
// (v11 merge_tags): event_count summed, sum_value summed (NULL when all NULL),
// max_value the maximum, min_value the minimum (NULL when all NULL). Output is
// ordered by bucket.
func mergeRows(rows []Row) []Row {
	if len(rows) == 0 {
		return nil
	}
	type agg struct {
		eventCount int64
		sumValue   *float64
		maxValue   *float64
		minValue   *float64
	}
	byBucket := make(map[string]*agg)
	order := make([]string, 0, len(rows))
	for _, r := range rows {
		a, ok := byBucket[r.Bucket]
		if !ok {
			a = &agg{}
			byBucket[r.Bucket] = a
			order = append(order, r.Bucket)
		}
		a.eventCount += r.EventCount
		a.sumValue = sumPtr(a.sumValue, r.SumValue)
		a.maxValue = maxPtr(a.maxValue, r.MaxValue)
		a.minValue = minPtr(a.minValue, r.MinValue)
	}
	sort.Strings(order)
	out := make([]Row, 0, len(order))
	for _, b := range order {
		a := byBucket[b]
		out = append(out, Row{
			Bucket:     b,
			Tag:        "",
			EventCount: a.eventCount,
			SumValue:   a.sumValue,
			MaxValue:   a.maxValue,
			MinValue:   a.minValue,
		})
	}
	return out
}

// buildBuckets maps store rows to output buckets, filling metric and deriving
// avg_value = round(sum/count, 4) (nil when sum is nil or count <= 0).
func buildBuckets(metric string, rows []Row) []*MetricBucket {
	out := make([]*MetricBucket, 0, len(rows))
	for _, r := range rows {
		out = append(out, &MetricBucket{
			Bucket:     r.Bucket,
			Metric:     metric,
			Tag:        r.Tag,
			EventCount: r.EventCount,
			SumValue:   r.SumValue,
			MaxValue:   r.MaxValue,
			MinValue:   r.MinValue,
			AvgValue:   avgValue(r.EventCount, r.SumValue),
		})
	}
	return out
}

// avgValue mirrors v11: round(sum/event_count, 4) when sum is present and
// count > 0, else nil.
func avgValue(count int64, sum *float64) *float64 {
	if sum == nil || count <= 0 {
		return nil
	}
	v := math.Round((*sum)/float64(count)*10000) / 10000
	return &v
}

func clonePtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func sumPtr(a, b *float64) *float64 {
	if a == nil && b == nil {
		return nil
	}
	if a == nil {
		return clonePtr(b)
	}
	if b == nil {
		return clonePtr(a)
	}
	v := *a + *b
	return &v
}

func maxPtr(a, b *float64) *float64 {
	if a == nil {
		return clonePtr(b)
	}
	if b == nil {
		return clonePtr(a)
	}
	if *b > *a {
		return clonePtr(b)
	}
	return clonePtr(a)
}

func minPtr(a, b *float64) *float64 {
	if a == nil {
		return clonePtr(b)
	}
	if b == nil {
		return clonePtr(a)
	}
	if *b < *a {
		return clonePtr(b)
	}
	return clonePtr(a)
}
