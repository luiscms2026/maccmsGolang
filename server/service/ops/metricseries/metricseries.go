// Package metricseries implements the D15「监控曲线」slice of the ops domain:
// MetricSeriesService::series (v11 app/common/service/metric/MetricSeriesService.php,
// issue #743), which reproduces v10 admin/controller/Monitor.php:79-139 `series`
// over the v11 pre-aggregated metric_minute / metric_hour tables.
//
// Keys are v10 monitor metric keys (sys.cpu.pct, http.req, sys.disk.used_pct|/, …):
// split() cuts the first `|` into the exact (metric, tag) pair the store is
// queried for. A well-formed key that is simply not present in the table yields
// an all-null column (v10 returns an empty series for a key the collector never
// wrote — "not collected" is distinct from "collected and zero" and is rendered
// as a broken line, never interpolated).
//
// Window/granularity: RANGES is the v10 six-tier window (1h/6h/24h/72h/7d/30d,
// MAX_KEYS=20). The granularity follows the minute-table retention policy: when
// the window start still lies inside the minute retention period (now -
// retain_min_days*86400 + 43200, the v10 half-day margin) it reads metric_minute,
// otherwise metric_hour. Values mirror v10 fetchSeries: a gauge (max_value
// present) is sum_value/event_count; a minute counter is event_count; an hour
// counter is event_count/minute_count (v10 val_avg, the per-minute average),
// falling back to event_count when minute_count is NULL (rows rolled up before
// the column existed). The time axis is aligned to the step (60s/3600s) and
// missing buckets are null — cron-gap minutes stay visibly broken.
//
// The pseudo-key http.lat.p95 (P95Key) expands to the 12 latency-bucket counters
// and, per time bucket, estimates the 0.95 quantile from the merged histogram
// (uniform-within-bucket + linear interpolation; the (8000,+inf) tail clamps to
// 8000).
package metricseries

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Granularity names returned by Series (v11 pickGranularity's "min"/"hour").
const (
	GranularityMinute = "min"
	GranularityHour   = "hour"
)

// RANGES is the v11 MetricSeriesService::RANGES six-tier window (seconds),
// keyed by the `range` query parameter of GET /admin/metrics/series. An
// unrecognised range is a 422 validation_failed (v10 silently defaulted to
// "6h"; v11 issue #743 made it a rejection).
var RANGES = map[string]int64{
	"1h":  3600,
	"6h":  21600,
	"24h": 86400,
	"72h": 259200,
	"7d":  604800,
	"30d": 2592000,
}

// MaxKeys is the v11 MetricSeriesService::MAX_KEYS upper bound on the number of
// requested keys. More than MaxKeys (after pattern filtering and dedup) is a
// 422 validation_failed.
const MaxKeys = 20

// DefaultRetainMinDays is the monitor.retain_min_days used when no override is
// configured (v11 pickGranularity's `?? 3` default). The value is clamped to
// 1..14 at use time.
const DefaultRetainMinDays = 3

// P95Key is the pseudo-key accepted by Series: per time bucket, the 0.95
// percentile of the 12-latency-bucket histogram (v11 MonitorMetricKeys::P95_KEY).
const P95Key = "http.lat.p95"

// latencyBounds are the 11 histogram bucket upper bounds (milliseconds):
// 11 bounds => 12 buckets b0..b11, the last being (8000, +inf). They are a fixed
// constant — changing them swaps the ruler and makes migrated v10 history and
// new data incomparable (v10 MonitorMetric::LATENCY_BOUNDS).
var latencyBounds = []int{50, 100, 200, 300, 500, 800, 1200, 2000, 3000, 5000, 8000}

// keyPattern is the v10 Monitor::series key charset (v11
// MonitorMetricKeys::KEY_PATTERN): alnum, dot, underscore, dash, the dimension
// separator `|` and the path `/`, 1..64 characters. A key failing the pattern
// is silently dropped (v10 skipped it), which can make the key set empty → 422.
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_.\-|/]{1,64}$`)

// SeriesResult is the columnar curve returned by Series (v11 series() return
// shape {keys, granularity, step, data}). Data[0] is the aligned time axis
// (unix seconds, one entry per bucket); Data[1..len(Keys)] are the per-key
// value columns, each aligned with the axis, nil where the bucket has no sample
// (a missing bucket is null, never interpolated).
type SeriesResult struct {
	Keys        []string     `json:"keys"`
	Granularity string       `json:"granularity"` // "min" | "hour"
	Step        int64        `json:"step"`        // 60 | 3600
	Data        [][]*float64 `json:"data"`        // [axis, key1, key2, ...]
}

// Pair is one exact (metric, tag) key as produced by splitKey.
type Pair struct {
	Metric string
	Tag    string
}

// MetricSeriesService is the read contract for GET /admin/metrics/series
// (casbin metric.read, enforced by the HTTP adapter). Construct with New; the
// zero value is not usable (store must be non-nil).
type MetricSeriesService struct {
	store         Store
	now           func() time.Time
	retainMinDays int
}

// Option configures a MetricSeriesService.
type Option func(*MetricSeriesService)

// WithClock overrides the time source (used by tests to freeze the window end).
func WithClock(now func() time.Time) Option {
	return func(s *MetricSeriesService) { s.now = now }
}

// WithRetainMinDays overrides monitor.retain_min_days (clamped to 1..14 at use
// time). Defaults to DefaultRetainMinDays.
func WithRetainMinDays(days int) Option {
	return func(s *MetricSeriesService) { s.retainMinDays = days }
}

// New builds a MetricSeriesService backed by store.
func New(store Store, opts ...Option) *MetricSeriesService {
	s := &MetricSeriesService{
		store:         store,
		now:           time.Now,
		retainMinDays: DefaultRetainMinDays,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Series returns the columnar curve for the comma-separated keysParam over the
// rangeName window. It rejects an unknown range, an empty key set (after
// pattern filtering and dedup) or more than MaxKeys keys with a
// validation_failed error (422) before touching the store, mirroring v11
// MetricSeriesService::series.
func (s *MetricSeriesService) Series(ctx context.Context, keysParam, rangeName string) (*SeriesResult, error) {
	span, ok := RANGES[rangeName]
	if !ok {
		return nil, wrapValidation("unknown range: " + rangeName)
	}
	keys := parseKeys(keysParam)
	if len(keys) == 0 || len(keys) > MaxKeys {
		return nil, wrapValidation("keys must be non-empty and at most 20")
	}

	to := s.now().Unix()
	from := to - span
	granularity := s.pickGranularity(from, to)
	step := int64(3600)
	if granularity != GranularityHour {
		step = 60
	}

	points, err := s.fetch(ctx, buildPairs(keys), granularity, from, to)
	if err != nil {
		return nil, err
	}

	// intdiv(from, step) * step — the aligned axis start equals the store
	// window's lower bound.
	start := from - from%step
	axis := make([]int64, 0)
	for t := start; t <= to; t += step {
		axis = append(axis, t)
	}

	data := make([][]*float64, 0, len(keys)+1)
	axisRow := make([]*float64, len(axis))
	for i, t := range axis {
		v := float64(t)
		axisRow[i] = &v
	}
	data = append(data, axisRow)

	for _, key := range keys {
		col := make([]*float64, len(axis))
		for i, t := range axis {
			if key == P95Key {
				col[i] = s.p95At(points, t)
				continue
			}
			if pt, ok := points[key][t]; ok {
				v := pt.value
				col[i] = &v
			}
		}
		data = append(data, col)
	}

	return &SeriesResult{Keys: keys, Granularity: granularity, Step: step, Data: data}, nil
}

// pickGranularity is the v10 pickGranularity(): the retain-days value clamped
// to 1..14 with a half-day margin, so a window whose start is still inside the
// minute retention period reads metric_minute, otherwise metric_hour.
func (s *MetricSeriesService) pickGranularity(from, now int64) string {
	days := s.retainMinDays
	if days < 1 {
		days = 1
	}
	if days > 14 {
		days = 14
	}
	if from >= now-int64(days)*86400+43200 {
		return GranularityMinute
	}
	return GranularityHour
}

// parseKeys splits keysParam on commas, trims, keeps only keys matching the
// v10 charset, and dedups preserving first-seen order (v11 series()).
func parseKeys(keysParam string) []string {
	var keys []string
	seen := make(map[string]struct{})
	for _, part := range strings.Split(keysParam, ",") {
		key := strings.TrimSpace(part)
		if key == "" || !keyPattern.MatchString(key) {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return keys
}

// splitKey cuts a v10 metric key on the first `|`: before is metric, after is
// tag (v11 MonitorMetricKeys::split). No `|` means tag "".
func splitKey(key string) (metric, tag string) {
	if i := strings.IndexByte(key, '|'); i >= 0 {
		return key[:i], key[i+1:]
	}
	return key, ""
}

func latencyBucketKey(index int) string {
	return "http.lat.b" + strconv.Itoa(index)
}

// pair is one resolved key: key is the points-map key (the original series key,
// or a latency bucket key for the p95 expansion); metric/tag are the exact
// (metric, tag) the store is queried for.
type pair struct {
	key    string
	metric string
	tag    string
}

// buildPairs resolves every requested key to its (metric, tag) query pairs.
// The p95 pseudo-key expands to the 12 latency-bucket counters; a normal key
// splits into its exact (metric, tag).
func buildPairs(keys []string) []pair {
	pairs := make([]pair, 0, len(keys))
	for _, key := range keys {
		if key == P95Key {
			for i := 0; i <= len(latencyBounds); i++ {
				bk := latencyBucketKey(i)
				pairs = append(pairs, pair{key: bk, metric: bk, tag: ""})
			}
			continue
		}
		m, t := splitKey(key)
		pairs = append(pairs, pair{key: key, metric: m, tag: t})
	}
	return pairs
}

// point is one (metric, tag) sample at one bucket timestamp.
type point struct {
	value float64
	count int64
}

// fetch reads the pre-aggregated table for granularity and pivots rows into
// points keyed by the pair key then bucket unix seconds. The exact
// (metric, tag) match is enforced against the store result (the v11 byPair
// map), so a row sharing a requested metric but carrying a different tag is
// discarded.
func (s *MetricSeriesService) fetch(ctx context.Context, pairs []pair, granularity string, from, to int64) (map[string]map[int64]point, error) {
	step := int64(3600)
	if granularity != GranularityHour {
		step = 60
	}
	fromAligned := from - from%step

	storePairs := make([]Pair, 0, len(pairs))
	byPair := make(map[string]string, len(pairs))
	for _, p := range pairs {
		storePairs = append(storePairs, Pair{Metric: p.metric, Tag: p.tag})
		byPair[p.metric+"|"+p.tag] = p.key
	}

	rows, err := s.store.SelectRows(ctx, granularity, storePairs, fromAligned, to)
	if err != nil {
		return nil, err
	}

	points := make(map[string]map[int64]point, len(pairs))
	for _, r := range rows {
		key, ok := byPair[r.Metric+"|"+r.Tag]
		if !ok {
			continue
		}
		if points[key] == nil {
			points[key] = make(map[int64]point)
		}
		points[key][r.BucketUnix] = point{value: pointValue(r, granularity), count: r.EventCount}
	}
	return points, nil
}

// pointValue is the v10 fetchSeries value selection (v11 MetricSeriesService::
// pointValue): a gauge (max_value and sum_value present) is sum_value/count; an
// hour counter is count/minute_count (v10 val_avg is the per-minute average),
// falling back to count when minute_count is NULL/0; a minute counter is count.
// Rounded to 4 decimals like PHP round(..., 4).
func pointValue(r Row, granularity string) float64 {
	count := r.EventCount
	if r.MaxValue != nil && r.SumValue != nil && count > 0 {
		return round4(*r.SumValue / float64(count))
	}
	if granularity == GranularityHour && r.MinuteCount != nil && *r.MinuteCount > 0 {
		return round4(float64(count) / float64(*r.MinuteCount))
	}
	return round4(float64(count))
}

// p95At estimates the 0.95 quantile of the merged latency histogram at bucket t
// (v11 MetricSeriesService::p95At): the 12 bucket counters at that bucket are
// combined, the quantile is estimated, and the result rounded to 2 decimals
// (nil when the bucket has no latency sample).
func (s *MetricSeriesService) p95At(points map[string]map[int64]point, t int64) *float64 {
	n := len(latencyBounds) + 1
	buckets := make([]int, n)
	for i := 0; i < n; i++ {
		if m := points[latencyBucketKey(i)]; m != nil {
			buckets[i] = int(m[t].count)
		}
	}
	p := estimatePercentile(buckets, 0.95)
	if p == nil {
		return nil
	}
	v := round2(p.value)
	return &v
}

// percentileResult is the estimatePercentile output (v11
// MonitorMetricKeys::estimatePercentile).
type percentileResult struct {
	value   float64
	clamped bool
	total   int
}

// estimatePercentile estimates a quantile from the fixed-bound latency histogram
// (v10 MonitorMetric::estimatePercentile): uniform-within-bucket assumption +
// linear interpolation. A target in the last bucket (8000, +inf) cannot bound
// its upper edge, so it clamps to 8000. nil when there are no samples.
func estimatePercentile(buckets []int, q float64) *percentileResult {
	n := len(latencyBounds) + 1
	total := 0
	for i := 0; i < n; i++ {
		total += bucketCount(buckets, i)
	}
	if total <= 0 {
		return nil
	}
	if q < 0 {
		q = 0
	}
	if q > 1 {
		q = 1
	}
	target := q * float64(total)
	cum := 0
	for i := 0; i < n; i++ {
		c := bucketCount(buckets, i)
		if c <= 0 {
			continue
		}
		if float64(cum)+float64(c) >= target {
			if i == n-1 {
				return &percentileResult{value: float64(latencyBounds[n-2]), clamped: true, total: total}
			}
			lo := 0.0
			if i > 0 {
				lo = float64(latencyBounds[i-1])
			}
			hi := float64(latencyBounds[i])
			frac := (target - float64(cum)) / float64(c)
			frac = math.Min(1.0, math.Max(0.0, frac))
			return &percentileResult{value: lo + (hi-lo)*frac, clamped: false, total: total}
		}
		cum += c
	}
	return &percentileResult{value: float64(latencyBounds[n-2]), clamped: true, total: total}
}

func bucketCount(buckets []int, i int) int {
	if i < 0 || i >= len(buckets) {
		return 0
	}
	return buckets[i]
}

// round4/round2 mirror PHP round(..., 4) / round(..., 2) (PHP_ROUND_HALF_UP).
// Counts and sums are non-negative, so Go's math.Round (half away from zero)
// matches exactly.
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
