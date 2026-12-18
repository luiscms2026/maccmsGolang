package metricseries

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testNowUnix is a minute-aligned frozen "now" (1750000020 = 60 * 29166667).
const testNowUnix = int64(1750000020)

func fixedClock() func() time.Time {
	return func() time.Time { return time.Unix(testNowUnix, 0) }
}

func newTestService(store Store, opts ...Option) *MetricSeriesService {
	opts = append([]Option{WithClock(fixedClock())}, opts...)
	return New(store, opts...)
}

func fpv(v float64) *float64 { return &v }
func ipv(v int64) *int64     { return &v }

func wantFloatPtr(t *testing.T, got, want *float64) {
	t.Helper()
	if got == nil || want == nil {
		if got != want {
			t.Fatalf("float pointer = %v, want %v", got, want)
		}
		return
	}
	if math.Abs(*got-*want) > 1e-9 {
		t.Fatalf("float = %v, want %v", *got, *want)
	}
}

// assertAxis checks Data[0] against the programmatically-built axis and returns
// it for index lookups.
func assertAxis(t *testing.T, res *SeriesResult, span, step int64) []int64 {
	t.Helper()
	from := testNowUnix - span
	start := from - from%step
	var want []int64
	for ts := start; ts <= testNowUnix; ts += step {
		want = append(want, ts)
	}
	if len(res.Data) == 0 || len(res.Data[0]) != len(want) {
		t.Fatalf("axis length = %d, want %d", len(res.Data[0]), len(want))
	}
	for i, ts := range want {
		if res.Data[0][i] == nil || *res.Data[0][i] != float64(ts) {
			t.Fatalf("axis[%d] = %v, want %d", i, res.Data[0][i], ts)
		}
	}
	return want
}

func indexOf(axis []int64, ts int64) int {
	for i, a := range axis {
		if a == ts {
			return i
		}
	}
	return -1
}

// fakeStore returns a fixed error to prove store failures propagate untouched.
type fakeStore struct{ err error }

func (f *fakeStore) SelectRows(context.Context, string, []Pair, int64, int64) ([]Row, error) {
	return nil, f.err
}

// ---------------------------------------------------------------------------
// TestD15 / V44155 — GET /admin/metrics/series (trace.tsv V44155, 15-ops.md A4)
// ---------------------------------------------------------------------------

func TestD15(t *testing.T) {
	t.Run("V44155", func(t *testing.T) {
		t.Run("series_invalid_range_rejected", TestInvalidRangeRejected)
		t.Run("series_empty_keys_rejected", TestEmptyKeysRejected)
		t.Run("series_over_20_keys_rejected", TestOverMaxKeysRejected)
		t.Run("series_columnar_curve_missing_bucket_null", TestColumnarCurveMissingBucketNull)
		t.Run("series_gauge_sum_over_count", TestGaugeSumOverCount)
		t.Run("series_counter_minute_and_hour", TestCounterMinuteAndHour)
		t.Run("series_p95_histogram_percentile", TestP95HistogramPercentile)
		t.Run("series_unknown_key_all_null", TestUnknownKeyAllNull)
		t.Run("series_exact_tag_match_no_leak", TestExactTagMatchNoLeak)
		t.Run("series_time_axis_aligned", TestTimeAxisAligned)
	})
}

func TestInvalidRangeRejected(t *testing.T) {
	s := newTestService(NewMemoryStore())
	if _, err := s.Series(context.Background(), "sys.cpu.pct", "99h"); Code(err) != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func TestEmptyKeysRejected(t *testing.T) {
	s := newTestService(NewMemoryStore())
	for _, keys := range []string{"", "  ,  , ", "bad!key"} {
		if _, err := s.Series(context.Background(), keys, "1h"); Code(err) != CodeValidationFailed {
			t.Fatalf("Code(err) = %q for keys %q, want %q (err=%v)", Code(err), keys, CodeValidationFailed, err)
		}
	}
}

func TestOverMaxKeysRejected(t *testing.T) {
	s := newTestService(NewMemoryStore())

	var many []string
	for i := 0; i < MaxKeys+1; i++ {
		many = append(many, "sys.cpu.pct"+strconv.Itoa(i))
	}
	if _, err := s.Series(context.Background(), strings.Join(many, ","), "1h"); Code(err) != CodeValidationFailed {
		t.Fatalf("21 keys must be rejected, got %v", err)
	}

	var exactly []string
	for i := 0; i < MaxKeys; i++ {
		exactly = append(exactly, "sys.cpu.pct"+strconv.Itoa(i))
	}
	res, err := s.Series(context.Background(), strings.Join(exactly, ","), "1h")
	if err != nil {
		t.Fatalf("20 keys must be accepted, got %v", err)
	}
	if len(res.Keys) != MaxKeys {
		t.Fatalf("len(Keys) = %d, want %d", len(res.Keys), MaxKeys)
	}
}

func TestColumnarCurveMissingBucketNull(t *testing.T) {
	store := NewMemoryStore()
	// A minute counter at axis index 1 (start+60); the buckets around it have
	// no sample and must be nil, not interpolated.
	store.Seed(GranularityMinute, "http.req", "", testNowUnix-3600+60, 5, nil, nil, nil)

	s := newTestService(store)
	res, err := s.Series(context.Background(), "http.req", "1h")
	if err != nil {
		t.Fatalf("Series error = %v", err)
	}
	axis := assertAxis(t, res, 3600, 60)
	if len(res.Data) != 2 {
		t.Fatalf("len(Data) = %d, want 2 (axis + one key)", len(res.Data))
	}
	if len(res.Keys) != 1 || res.Keys[0] != "http.req" {
		t.Fatalf("Keys = %v", res.Keys)
	}
	if res.Granularity != GranularityMinute || res.Step != 60 {
		t.Fatalf("granularity=%s step=%d, want min/60", res.Granularity, res.Step)
	}
	col := res.Data[1]
	if len(col) != len(axis) {
		t.Fatalf("column length = %d, want %d", len(col), len(axis))
	}
	idx := indexOf(axis, testNowUnix-3600+60)
	if idx != 1 {
		t.Fatalf("seeded bucket index = %d, want 1", idx)
	}
	wantFloatPtr(t, col[idx], fpv(5.0))
	for i, v := range col {
		if i == idx {
			continue
		}
		if v != nil {
			t.Fatalf("missing bucket col[%d] = %v, want nil", i, *v)
		}
	}
}

func TestGaugeSumOverCount(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityMinute, "sys.cpu.pct", "", testNowUnix-3600, 4, fpv(80.0), fpv(25.0), nil)

	s := newTestService(store)
	res, err := s.Series(context.Background(), "sys.cpu.pct", "1h")
	if err != nil {
		t.Fatalf("Series error = %v", err)
	}
	axis := assertAxis(t, res, 3600, 60)
	idx := indexOf(axis, testNowUnix-3600)
	wantFloatPtr(t, res.Data[1][idx], fpv(20.0)) // sum(80)/count(4)
}

func TestCounterMinuteAndHour(t *testing.T) {
	// Minute counter: value == event_count.
	minStore := NewMemoryStore()
	minStore.Seed(GranularityMinute, "http.req", "", testNowUnix-3600, 5, nil, nil, nil)
	s := newTestService(minStore)
	res, err := s.Series(context.Background(), "http.req", "1h")
	if err != nil {
		t.Fatalf("minute Series error = %v", err)
	}
	axis := assertAxis(t, res, 3600, 60)
	wantFloatPtr(t, res.Data[1][indexOf(axis, testNowUnix-3600)], fpv(5.0))

	// Hour counter: value == event_count/minute_count; minute_count NULL/0
	// falls back to event_count (v10 rows before the column existed).
	hourStore := NewMemoryStore()
	hourStore.Seed(GranularityHour, "http.req", "", 1749744000, 120, nil, nil, ipv(60))
	hourStore.Seed(GranularityHour, "http.req", "", 1749751200, 7, nil, nil, nil)
	s = newTestService(hourStore)
	res, err = s.Series(context.Background(), "http.req", "72h")
	if err != nil {
		t.Fatalf("hour Series error = %v", err)
	}
	if res.Granularity != GranularityHour || res.Step != 3600 {
		t.Fatalf("granularity=%s step=%d, want hour/3600", res.Granularity, res.Step)
	}
	axis = assertAxis(t, res, 259200, 3600)
	wantFloatPtr(t, res.Data[1][indexOf(axis, 1749744000)], fpv(2.0)) // 120/60
	wantFloatPtr(t, res.Data[1][indexOf(axis, 1749751200)], fpv(7.0)) // minute_count NULL → count
}

func TestP95HistogramPercentile(t *testing.T) {
	store := NewMemoryStore()
	// 12 buckets with counts 10/20/30 in b0/b1/b2: total 60, p95 target 57 lands
	// in b2 ([100,200]) at 100 + 100*(57-30)/30 = 190.
	store.Seed(GranularityMinute, "http.lat.b0", "", testNowUnix-3600, 10, nil, nil, nil)
	store.Seed(GranularityMinute, "http.lat.b1", "", testNowUnix-3600, 20, nil, nil, nil)
	store.Seed(GranularityMinute, "http.lat.b2", "", testNowUnix-3600, 30, nil, nil, nil)

	s := newTestService(store)
	res, err := s.Series(context.Background(), P95Key, "1h")
	if err != nil {
		t.Fatalf("Series error = %v", err)
	}
	axis := assertAxis(t, res, 3600, 60)
	wantFloatPtr(t, res.Data[1][indexOf(axis, testNowUnix-3600)], fpv(190.0))
	for i, v := range res.Data[1] {
		if axis[i] != testNowUnix-3600 && v != nil {
			t.Fatalf("p95 at empty bucket axis[%d] = %v, want nil", i, *v)
		}
	}
}

func TestP95ClampedLastBucket(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityMinute, "http.lat.b11", "", testNowUnix-3600, 5, nil, nil, nil)

	s := newTestService(store)
	res, err := s.Series(context.Background(), P95Key, "1h")
	if err != nil {
		t.Fatalf("Series error = %v", err)
	}
	axis := assertAxis(t, res, 3600, 60)
	wantFloatPtr(t, res.Data[1][indexOf(axis, testNowUnix-3600)], fpv(8000.0)) // clamped
}

func TestUnknownKeyAllNull(t *testing.T) {
	s := newTestService(NewMemoryStore())
	res, err := s.Series(context.Background(), "foo.bar", "1h")
	if err != nil {
		t.Fatalf("Series error = %v", err)
	}
	axis := assertAxis(t, res, 3600, 60)
	if len(res.Data[1]) != len(axis) {
		t.Fatalf("column length = %d, want %d", len(res.Data[1]), len(axis))
	}
	for _, v := range res.Data[1] {
		if v != nil {
			t.Fatalf("unknown key must be all-null, got %v", *v)
		}
	}
}

func TestExactTagMatchNoLeak(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityMinute, "sys.disk.used_pct", "/", testNowUnix-3600+120, 1, fpv(40.0), fpv(40.0), nil)
	store.Seed(GranularityMinute, "sys.disk.used_pct", "/home", testNowUnix-3600+120, 1, fpv(90.0), fpv(90.0), nil)

	s := newTestService(store)
	res, err := s.Series(context.Background(), "sys.disk.used_pct|/", "1h")
	if err != nil {
		t.Fatalf("Series error = %v", err)
	}
	axis := assertAxis(t, res, 3600, 60)
	idx := indexOf(axis, testNowUnix-3600+120)
	wantFloatPtr(t, res.Data[1][idx], fpv(40.0)) // exact tag "/", not the "/home" row
	for i, v := range res.Data[1] {
		if i != idx && v != nil {
			t.Fatalf("col[%d] = %v, want nil", i, *v)
		}
	}
}

func TestTimeAxisAligned(t *testing.T) {
	// 72h → hour granularity with default retain 3 days; the axis starts at the
	// aligned hour boundary, not at the raw window start (to - 72h = ...420).
	s := newTestService(NewMemoryStore())
	res, err := s.Series(context.Background(), "http.req", "72h")
	if err != nil {
		t.Fatalf("Series error = %v", err)
	}
	axis := assertAxis(t, res, 259200, 3600)
	if axis[0]%3600 != 0 {
		t.Fatalf("axis[0] = %d, want hour-aligned", axis[0])
	}
	if res.Step != 3600 || res.Granularity != GranularityHour {
		t.Fatalf("step=%d granularity=%s, want 3600/hour", res.Step, res.Granularity)
	}
}

func TestStoreErrorPropagates(t *testing.T) {
	want := errors.New("mysql down")
	s := newTestService(&fakeStore{err: want})
	_, err := s.Series(context.Background(), "http.req", "1h")
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	if Code(err) != "" {
		t.Fatalf("store error must not be a validation error, Code=%q", Code(err))
	}
}

// ---------------------------------------------------------------------------
// parseKeys / splitKey / keyPattern
// ---------------------------------------------------------------------------

func TestParseKeysTrimPatternDedup(t *testing.T) {
	got := parseKeys("sys.cpu.pct, sys.cpu.pct , bad!key, sys.disk.used_pct|/ ,")
	want := []string{"sys.cpu.pct", "sys.disk.used_pct|/"}
	if len(got) != len(want) {
		t.Fatalf("parseKeys = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseKeys[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSplitKey(t *testing.T) {
	cases := []struct{ key, metric, tag string }{
		{"sys.cpu.pct", "sys.cpu.pct", ""},
		{"sys.disk.used_pct|/", "sys.disk.used_pct", "/"},
		{"a|b|c", "a", "b|c"},
	}
	for _, c := range cases {
		m, tg := splitKey(c.key)
		if m != c.metric || tg != c.tag {
			t.Fatalf("splitKey(%q) = (%q, %q), want (%q, %q)", c.key, m, tg, c.metric, c.tag)
		}
	}
}

// ---------------------------------------------------------------------------
// estimatePercentile / pointValue
// ---------------------------------------------------------------------------

func TestEstimatePercentileNoSamples(t *testing.T) {
	if p := estimatePercentile(make([]int, len(latencyBounds)+1), 0.95); p != nil {
		t.Fatalf("estimatePercentile(empty) = %+v, want nil", p)
	}
}

func TestEstimatePercentileClampsTail(t *testing.T) {
	buckets := make([]int, len(latencyBounds)+1)
	buckets[len(latencyBounds)] = 5 // only the (8000,+inf) tail has samples
	p := estimatePercentile(buckets, 0.95)
	if p == nil || !p.clamped || p.value != 8000.0 || p.total != 5 {
		t.Fatalf("estimatePercentile = %+v, want clamped value=8000 total=5", p)
	}
}

func TestPointValue(t *testing.T) {
	cases := []struct {
		name string
		row  Row
		g    string
		want float64
	}{
		{"gauge", Row{EventCount: 4, SumValue: fpv(80), MaxValue: fpv(25)}, GranularityMinute, 20.0},
		{"gauge zero count", Row{EventCount: 0, SumValue: fpv(80), MaxValue: fpv(25)}, GranularityMinute, 0.0},
		{"minute counter", Row{EventCount: 5}, GranularityMinute, 5.0},
		{"hour counter by minute_count", Row{EventCount: 120, MinuteCount: ipv(60)}, GranularityHour, 2.0},
		{"hour counter fallback", Row{EventCount: 7}, GranularityHour, 7.0},
		{"hour counter minute_count zero", Row{EventCount: 9, MinuteCount: ipv(0)}, GranularityHour, 9.0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := pointValue(c.row, c.g); math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("pointValue = %v, want %v", got, c.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// parseBucketUnix — the parseTime=true P1 normalisation
// ---------------------------------------------------------------------------

func TestParseBucketUnix(t *testing.T) {
	literal := "2026-01-02 03:04:05"
	wantLiteral := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local).Unix()
	if got := parseBucketUnix(literal); got != wantLiteral {
		t.Fatalf("parseBucketUnix(%q) = %d, want %d", literal, got, wantLiteral)
	}

	rfc := "2026-01-02T03:04:05Z"
	wantRFC := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Unix()
	if got := parseBucketUnix(rfc); got != wantRFC {
		t.Fatalf("parseBucketUnix(%q) = %d, want %d", rfc, got, wantRFC)
	}

	if got := parseBucketUnix(""); got != 0 {
		t.Fatalf("parseBucketUnix(empty) = %d, want 0", got)
	}
	if got := parseBucketUnix("not a time"); got != 0 {
		t.Fatalf("parseBucketUnix(garbage) = %d, want 0", got)
	}
}

// ---------------------------------------------------------------------------
// GormStore against a SQLite double — proves the real SQL: exact-(metric,tag)
// matching, the bucket window and the unix conversion, without external infra.
// ---------------------------------------------------------------------------

var metricSeriesDDL = []string{
	`CREATE TABLE metric_minute (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_start TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL NULL,
		max_value REAL NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE metric_hour (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_start TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL NULL,
		max_value REAL NULL,
		minute_count INTEGER NULL,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
}

func openSeriesDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "series.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range metricSeriesDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func TestGormStoreSelectRowsExactPairAndWindow(t *testing.T) {
	db := openSeriesDB(t)
	store := NewGormStore(db)

	base := time.Date(2026, 1, 2, 3, 0, 0, 0, time.Local)
	baseUnix := base.Unix()
	seed := []string{
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, sum_value, max_value, created_at) VALUES ('http.req', '', '2026-01-02 03:00:00', 5, NULL, NULL, 'x')`,
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, sum_value, max_value, created_at) VALUES ('http.req', 'POST /x', '2026-01-02 03:00:00', 9, NULL, NULL, 'x')`,
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, sum_value, max_value, created_at) VALUES ('http.error', '', '2026-01-02 03:00:00', 3, NULL, NULL, 'x')`,
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, sum_value, max_value, created_at) VALUES ('http.req', '', '2026-01-02 04:00:00', 99, NULL, NULL, 'x')`,
	}
	for _, s := range seed {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	rows, err := store.SelectRows(context.Background(), GranularityMinute, []Pair{{Metric: "http.req", Tag: ""}}, baseUnix-60, baseUnix+60)
	if err != nil {
		t.Fatalf("SelectRows error = %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len(rows) = %d, want 1 (exact tag match, no other-tag/metric/window leak)", len(rows))
	}
	if rows[0].Metric != "http.req" || rows[0].Tag != "" || rows[0].BucketUnix != baseUnix || rows[0].EventCount != 5 {
		t.Fatalf("rows[0] = %+v", rows[0])
	}
}

func TestGormStoreSelectRowsHourMinuteCount(t *testing.T) {
	db := openSeriesDB(t)
	store := NewGormStore(db)

	if err := db.Exec(
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, max_value, minute_count, computed_at, created_at, updated_at) VALUES ('http.req', '', '2026-01-02 03:00:00', 120, NULL, NULL, 60, 'x', 'x', 'x')`,
	).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	base := time.Date(2026, 1, 2, 3, 0, 0, 0, time.Local).Unix()
	rows, err := store.SelectRows(context.Background(), GranularityHour, []Pair{{Metric: "http.req", Tag: ""}}, base, base)
	if err != nil {
		t.Fatalf("SelectRows error = %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len(rows) = %d, want 1", len(rows))
	}
	if rows[0].MinuteCount == nil || *rows[0].MinuteCount != 60 {
		t.Fatalf("MinuteCount = %v, want 60", rows[0].MinuteCount)
	}
}
