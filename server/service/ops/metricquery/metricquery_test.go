package metricquery

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedClock returns a clock frozen at a fixed UTC instant.
func fixedClock() func() time.Time {
	t := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return func() time.Time { return t }
}

// fpv builds a *float64 from a literal.
func fpv(v float64) *float64 { return &v }

// sp returns a *string for s.
func sp(s string) *string { return &s }

// ---------------------------------------------------------------------------
// fakes
// ---------------------------------------------------------------------------

type fakeBacklog struct {
	out map[string]map[string]int
	err error
}

func (f *fakeBacklog) Collect(_ context.Context) (map[string]map[string]int, error) {
	return f.out, f.err
}

type fakeSseCounter struct {
	n   int64
	err error
}

func (f *fakeSseCounter) Count(_ context.Context, _ int64) (int64, error) {
	return f.n, f.err
}

func newTestService(store Store, backlog BacklogProbe, sse SseConnectionCounter) *MetricQueryService {
	return NewMetricQueryService(store, backlog, sse, WithClock(fixedClock()))
}

func wantFloat(t *testing.T, got, want *float64) {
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

// ---------------------------------------------------------------------------
// TestD15 / G04 — cases.tsv TestD15/G04 (15-ops.md:106)
// ---------------------------------------------------------------------------

func TestD15(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("metric_hour_span_32_days_rejected", TestHourSpan32DaysRejected)
		t.Run("metric_unknown_name_rejected", TestUnknownMetricRejected)
		t.Run("metric_minute_span_4_days_rejected", TestMinuteSpan4DaysRejected)
	})
}

func TestHourSpan32DaysRejected(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)
	_, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityHour,
		From:        "2026-01-01",
		To:          "2026-02-01", // 31-day diff → 32 inclusive days > 31
	})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func TestUnknownMetricRejected(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)
	_, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "foo",
		Granularity: GranularityHour,
		From:        "2026-01-01",
		To:          "2026-01-01",
	})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func TestMinuteSpan4DaysRejected(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)
	_, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityMinute,
		From:        "2026-01-01",
		To:          "2026-01-04", // 3-day diff → 4 inclusive days > 3
	})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

// ---------------------------------------------------------------------------
// Timeseries validation
// ---------------------------------------------------------------------------

func TestTimeseriesNilQueryRejected(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)
	_, err := s.Timeseries(context.Background(), nil)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func TestTimeseriesFromAfterToRejected(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)
	_, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityHour,
		From:        "2026-01-02",
		To:          "2026-01-01",
	})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func TestTimeseriesMalformedDateRejected(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)
	for _, q := range []MetricTimeseriesQuery{
		{Metric: "http_request", Granularity: GranularityHour, From: "not-a-date", To: "2026-01-01"},
		{Metric: "http_request", Granularity: GranularityHour, From: "2026-01-01", To: "2026-13-40"},
	} {
		_, err := s.Timeseries(context.Background(), &q)
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(err) = %q, want %q for %+v (err=%v)", Code(err), CodeValidationFailed, q, err)
		}
	}
}

func TestTimeseriesBoundaryAccepted(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)

	// hour: exactly 31 inclusive days is accepted.
	_, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityHour,
		From:        "2026-01-01",
		To:          "2026-01-31",
	})
	if err != nil {
		t.Fatalf("hour 31-day span must be accepted, got %v", err)
	}

	// minute: exactly 3 inclusive days is accepted.
	_, err = s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityMinute,
		From:        "2026-01-01",
		To:          "2026-01-03",
	})
	if err != nil {
		t.Fatalf("minute 3-day span must be accepted, got %v", err)
	}

	// day: exactly 366 inclusive days is accepted.
	_, err = s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityDay,
		From:        "2026-01-01",
		To:          "2027-01-01", // 365-day diff → 366 inclusive days
	})
	if err != nil {
		t.Fatalf("day 366-day span must be accepted, got %v", err)
	}
}

func TestTimeseriesUnknownGranularityFallsBackToDay(t *testing.T) {
	store := NewMemoryStore()
	// Seed a day-granularity row; a "week" granularity must read metric_day.
	store.Seed(GranularityDay, "http_request", "", "2026-01-01", 7, nil, nil, nil)
	s := newTestService(store, nil, nil)

	buckets, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: "week",
		From:        "2026-01-01",
		To:          "2026-01-01",
	})
	if err != nil {
		t.Fatalf("unknown granularity must fall back to day, got %v", err)
	}
	if len(buckets) != 1 || buckets[0].Bucket != "2026-01-01" || buckets[0].EventCount != 7 {
		t.Fatalf("buckets = %+v, want one day bucket with count 7", buckets)
	}
}

// ---------------------------------------------------------------------------
// Timeseries positive reads
// ---------------------------------------------------------------------------

func TestTimeseriesHourCounter(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityHour, "http_request", "GET /", "2026-01-01 10:00:00", 10, nil, nil, nil)
	store.Seed(GranularityHour, "http_request", "POST /x", "2026-01-01 10:00:00", 5, nil, nil, nil)
	store.Seed(GranularityHour, "http_request", "GET /", "2026-01-01 11:00:00", 2, nil, nil, nil)
	s := newTestService(store, nil, nil)

	buckets, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityHour,
		From:        "2026-01-01",
		To:          "2026-01-01",
	})
	if err != nil {
		t.Fatalf("Timeseries error = %v", err)
	}
	if len(buckets) != 3 {
		t.Fatalf("len(buckets) = %d, want 3", len(buckets))
	}
	if buckets[0].Tag != "GET /" || buckets[0].EventCount != 10 {
		t.Fatalf("buckets[0] = %+v", buckets[0])
	}
	if buckets[1].Tag != "POST /x" || buckets[1].EventCount != 5 {
		t.Fatalf("buckets[1] = %+v", buckets[1])
	}
	if buckets[2].Bucket != "2026-01-01 11:00:00" || buckets[2].EventCount != 2 {
		t.Fatalf("buckets[2] = %+v", buckets[2])
	}
	for _, b := range buckets {
		if b.Metric != "http_request" {
			t.Fatalf("bucket.Metric = %q, want http_request", b.Metric)
		}
		if b.SumValue != nil || b.AvgValue != nil {
			t.Fatalf("counter bucket must have nil sum/avg, got sum=%v avg=%v", b.SumValue, b.AvgValue)
		}
	}
}

func TestTimeseriesDurationAvgValue(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityHour, "queue_job_duration", "collect.fetch", "2026-01-01 10:00:00", 3, fpv(10.5), nil, nil)
	s := newTestService(store, nil, nil)

	buckets, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "queue_job_duration",
		Granularity: GranularityHour,
		From:        "2026-01-01",
		To:          "2026-01-01",
	})
	if err != nil {
		t.Fatalf("Timeseries error = %v", err)
	}
	if len(buckets) != 1 {
		t.Fatalf("len(buckets) = %d, want 1", len(buckets))
	}
	wantFloat(t, buckets[0].SumValue, fpv(10.5))
	wantFloat(t, buckets[0].AvgValue, fpv(3.5)) // round(10.5/3, 4)
}

func TestTimeseriesTagFilter(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityHour, "http_request", "GET /", "2026-01-01 10:00:00", 10, nil, nil, nil)
	store.Seed(GranularityHour, "http_request", "POST /x", "2026-01-01 10:00:00", 5, nil, nil, nil)
	s := newTestService(store, nil, nil)

	buckets, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityHour,
		From:        "2026-01-01",
		To:          "2026-01-01",
		Tag:         sp("POST /x"),
	})
	if err != nil {
		t.Fatalf("Timeseries error = %v", err)
	}
	if len(buckets) != 1 || buckets[0].Tag != "POST /x" {
		t.Fatalf("buckets = %+v, want single POST /x row", buckets)
	}
}

func TestTimeseriesMinuteGaugeMaxMinValue(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityMinute, "host_cpu_percent", "node1", "2026-01-01 10:00:00", 2, fpv(60.0), fpv(40.0), fpv(20.0))
	s := newTestService(store, nil, nil)

	buckets, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "host_cpu_percent",
		Granularity: GranularityMinute,
		From:        "2026-01-01",
		To:          "2026-01-01",
	})
	if err != nil {
		t.Fatalf("Timeseries error = %v", err)
	}
	if len(buckets) != 1 {
		t.Fatalf("len(buckets) = %d, want 1", len(buckets))
	}
	wantFloat(t, buckets[0].MaxValue, fpv(40.0))
	wantFloat(t, buckets[0].MinValue, fpv(20.0))
	wantFloat(t, buckets[0].AvgValue, fpv(30.0)) // round(60/2, 4)
}

func TestTimeseriesMergeTags(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityHour, "http_request", "GET /", "2026-01-01 10:00:00", 10, nil, nil, nil)
	store.Seed(GranularityHour, "http_request", "POST /x", "2026-01-01 10:00:00", 5, nil, nil, nil)
	store.Seed(GranularityHour, "http_request", "GET /", "2026-01-01 11:00:00", 2, nil, nil, nil)
	s := newTestService(store, nil, nil)

	buckets, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityHour,
		From:        "2026-01-01",
		To:          "2026-01-01",
		MergeTags:   true,
	})
	if err != nil {
		t.Fatalf("Timeseries error = %v", err)
	}
	if len(buckets) != 2 {
		t.Fatalf("len(buckets) = %d, want 2 (one per bucket)", len(buckets))
	}
	if buckets[0].Bucket != "2026-01-01 10:00:00" || buckets[0].Tag != "" || buckets[0].EventCount != 15 {
		t.Fatalf("buckets[0] = %+v, want merged count 15 tag \"\"", buckets[0])
	}
	if buckets[1].Bucket != "2026-01-01 11:00:00" || buckets[1].EventCount != 2 {
		t.Fatalf("buckets[1] = %+v", buckets[1])
	}
}

func TestTimeseriesDayWindowInclusive(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(GranularityDay, "http_request", "", "2026-01-01", 1, nil, nil, nil)
	store.Seed(GranularityDay, "http_request", "", "2026-01-03", 3, nil, nil, nil)
	store.Seed(GranularityDay, "http_request", "", "2026-01-04", 4, nil, nil, nil)
	s := newTestService(store, nil, nil)

	buckets, err := s.Timeseries(context.Background(), &MetricTimeseriesQuery{
		Metric:      "http_request",
		Granularity: GranularityDay,
		From:        "2026-01-01",
		To:          "2026-01-03",
	})
	if err != nil {
		t.Fatalf("Timeseries error = %v", err)
	}
	if len(buckets) != 2 {
		t.Fatalf("len(buckets) = %d, want 2 (day window inclusive of both ends)", len(buckets))
	}
	if buckets[0].Bucket != "2026-01-01" || buckets[1].Bucket != "2026-01-03" {
		t.Fatalf("buckets = %+v", buckets)
	}
}

// ---------------------------------------------------------------------------
// Snapshot
// ---------------------------------------------------------------------------

func TestSnapshot(t *testing.T) {
	s := newTestService(NewMemoryStore(),
		&fakeBacklog{out: map[string]map[string]int{"redis": {"buffer.flush": 3, "collect.fetch": 1}}},
		&fakeSseCounter{n: 42},
	)

	snap, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot error = %v", err)
	}
	if snap.GeneratedAt != "2026-01-02 03:04:05" {
		t.Fatalf("GeneratedAt = %q, want fixed-clock value", snap.GeneratedAt)
	}
	if snap.QueueBacklog["redis"]["buffer.flush"] != 3 || snap.QueueBacklog["redis"]["collect.fetch"] != 1 {
		t.Fatalf("QueueBacklog = %+v", snap.QueueBacklog)
	}
	if snap.SSEConnections != 42 {
		t.Fatalf("SSEConnections = %d, want 42", snap.SSEConnections)
	}
}

func TestSnapshotNilDependencies(t *testing.T) {
	s := newTestService(NewMemoryStore(), nil, nil)

	snap, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot error = %v", err)
	}
	if len(snap.QueueBacklog) != 0 {
		t.Fatalf("QueueBacklog = %+v, want empty map", snap.QueueBacklog)
	}
	if snap.SSEConnections != 0 {
		t.Fatalf("SSEConnections = %d, want 0", snap.SSEConnections)
	}
}

func TestSnapshotBacklogErrorPropagates(t *testing.T) {
	want := errors.New("valkey down")
	s := newTestService(NewMemoryStore(), &fakeBacklog{err: want}, &fakeSseCounter{n: 1})

	_, err := s.Snapshot(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func TestSnapshotSseErrorPropagates(t *testing.T) {
	want := errors.New("sse valkey down")
	s := newTestService(NewMemoryStore(), &fakeBacklog{out: map[string]map[string]int{}}, &fakeSseCounter{err: want})

	_, err := s.Snapshot(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// ---------------------------------------------------------------------------
// avgValue unit checks
// ---------------------------------------------------------------------------

func TestAvgValue(t *testing.T) {
	cases := []struct {
		name  string
		count int64
		sum   *float64
		want  *float64
	}{
		{"nil sum", 3, nil, nil},
		{"zero count", 0, fpv(10.0), nil},
		{"negative count", -1, fpv(10.0), nil},
		{"exact", 3, fpv(10.5), fpv(3.5)},
		{"rounds half up", 3, fpv(10.0), fpv(3.3333)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantFloat(t, avgValue(c.count, c.sum), c.want)
		})
	}
}

// ---------------------------------------------------------------------------
// normalizeBucket — the parseTime=true P1 regression
// ---------------------------------------------------------------------------

func TestNormalizeBucket(t *testing.T) {
	cases := []struct {
		name        string
		granularity string
		in          string
		want        string
	}{
		{"hour literal passthrough", GranularityHour, "2026-01-01 10:00:00", "2026-01-01 10:00:00"},
		{"minute literal passthrough", GranularityMinute, "2026-01-01 10:05:00", "2026-01-01 10:05:00"},
		{"day literal passthrough", GranularityDay, "2026-01-01", "2026-01-01"},
		{"hour rfc3339 z", GranularityHour, "2026-01-01T10:00:00Z", "2026-01-01 10:00:00"},
		{"hour rfc3339 nano z", GranularityHour, "2026-01-01T10:00:00.000000000Z", "2026-01-01 10:00:00"},
		{"hour rfc3339 offset", GranularityHour, "2026-01-01T18:00:00+08:00", "2026-01-01 18:00:00"},
		{"day rfc3339 z", GranularityDay, "2026-01-01T00:00:00Z", "2026-01-01"},
		{"day rfc3339 offset", GranularityDay, "2026-01-01T00:00:00+08:00", "2026-01-01"},
		{"empty passthrough", GranularityHour, "", ""},
		{"unparseable passthrough", GranularityHour, "not a time", "not a time"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := normalizeBucket(c.granularity, c.in); got != c.want {
				t.Fatalf("normalizeBucket(%q, %q) = %q, want %q", c.granularity, c.in, got, c.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// GormStore against a SQLite double (the same adapter convention as
// alert/accesslog/retention gorm_store tests). Proves the real SQL — windowing
// per granularity, tag filter and bucket/tag ordering — without external infra.
// ---------------------------------------------------------------------------

var metricSchemaDDL = []string{
	`CREATE TABLE metric_minute (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_start TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL NULL,
		max_value REAL NULL,
		min_value REAL NULL,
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
		min_value REAL NULL,
		minute_count INTEGER NULL,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE TABLE metric_day (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_date TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL NULL,
		max_value REAL NULL,
		min_value REAL NULL,
		minute_count INTEGER NULL,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
}

func openMetricDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "metric.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range metricSchemaDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func TestGormStoreSelectRowsHourWindow(t *testing.T) {
	db := openMetricDB(t)
	store := NewGormStore(db)

	seed := []string{
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01 10:00:00', 10, NULL, 'x', 'x', 'x')`,
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, computed_at, created_at, updated_at) VALUES ('http_request', 'POST /x', '2026-01-01 10:00:00', 5, NULL, 'x', 'x', 'x')`,
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01 11:00:00', 2, NULL, 'x', 'x', 'x')`,
		// out of window (next day) — must be excluded
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-02 00:00:00', 99, NULL, 'x', 'x', 'x')`,
		// different metric — must be excluded
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, computed_at, created_at, updated_at) VALUES ('http_error', 'GET /', '2026-01-01 10:00:00', 7, NULL, 'x', 'x', 'x')`,
	}
	for _, s := range seed {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	rows, err := store.SelectRows(context.Background(), GranularityHour, "http_request", "2026-01-01", "2026-01-01", nil)
	if err != nil {
		t.Fatalf("SelectRows error = %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("len(rows) = %d, want 3", len(rows))
	}
	if rows[0].Bucket != "2026-01-01 10:00:00" || rows[0].Tag != "GET /" || rows[0].EventCount != 10 {
		t.Fatalf("rows[0] = %+v", rows[0])
	}
	if rows[1].Tag != "POST /x" || rows[1].EventCount != 5 {
		t.Fatalf("rows[1] = %+v", rows[1])
	}
	if rows[2].Bucket != "2026-01-01 11:00:00" || rows[2].EventCount != 2 {
		t.Fatalf("rows[2] = %+v", rows[2])
	}
}

func TestGormStoreSelectRowsDayWindowAndTagFilter(t *testing.T) {
	db := openMetricDB(t)
	store := NewGormStore(db)

	seed := []string{
		`INSERT INTO metric_day (metric, tag, bucket_date, event_count, sum_value, max_value, min_value, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01', 10, NULL, NULL, NULL, 'x', 'x', 'x')`,
		`INSERT INTO metric_day (metric, tag, bucket_date, event_count, sum_value, max_value, min_value, computed_at, created_at, updated_at) VALUES ('http_request', 'POST /x', '2026-01-02', 5, NULL, NULL, NULL, 'x', 'x', 'x')`,
		`INSERT INTO metric_day (metric, tag, bucket_date, event_count, sum_value, max_value, min_value, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-03', 2, NULL, NULL, NULL, 'x', 'x', 'x')`,
	}
	for _, s := range seed {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	// day window [2026-01-01, 2026-01-02] inclusive of both ends.
	rows, err := store.SelectRows(context.Background(), GranularityDay, "http_request", "2026-01-01", "2026-01-02", nil)
	if err != nil {
		t.Fatalf("SelectRows error = %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}

	// tag filter narrows to the single GET / row on 2026-01-01.
	rows, err = store.SelectRows(context.Background(), GranularityDay, "http_request", "2026-01-01", "2026-01-03", sp("GET /"))
	if err != nil {
		t.Fatalf("SelectRows tag filter error = %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2 (GET / on 01-01 and 01-03)", len(rows))
	}
	if rows[0].Bucket != "2026-01-01" || rows[0].EventCount != 10 {
		t.Fatalf("rows[0] = %+v", rows[0])
	}
	if rows[1].Bucket != "2026-01-03" || rows[1].EventCount != 2 {
		t.Fatalf("rows[1] = %+v", rows[1])
	}
}

func TestGormStoreSelectRowsGaugeValues(t *testing.T) {
	db := openMetricDB(t)
	store := NewGormStore(db)

	if err := db.Exec(
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, sum_value, max_value, min_value, created_at) VALUES ('host_cpu_percent', 'node1', '2026-01-01 10:00:00', 2, 60.0, 40.0, 20.0, 'x')`,
	).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	rows, err := store.SelectRows(context.Background(), GranularityMinute, "host_cpu_percent", "2026-01-01", "2026-01-01", nil)
	if err != nil {
		t.Fatalf("SelectRows error = %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len(rows) = %d, want 1", len(rows))
	}
	wantFloat(t, rows[0].SumValue, fpv(60.0))
	wantFloat(t, rows[0].MaxValue, fpv(40.0))
	wantFloat(t, rows[0].MinValue, fpv(20.0))
}

// TestGormStoreSelectRowsNormalizesParseTimeBucket drives the parseTime=true P1
// fix at the store level: the production MySQL dialector scans the real
// DATETIME bucket columns as time.Time, which database/sql re-renders as
// RFC3339/RFC3339Nano when the destination is a string. Seeding that exact text
// (what the driver hands back) must come out as the v11 fixed-width literal, so
// the bucket label never depends on the dialector's parseTime setting.
//
// Only the hour granularity is driven here: an RFC3339 datetime text still
// falls inside the [from 00:00:00, to+1day 00:00:00) lexicographic window, so
// it survives the SQL filter the way a real DATETIME row would. The day bucket
// (bucket_date as RFC3339 midnight) cannot survive the `<= 'Y-m-d'` window
// filter when stored as TEXT, so that branch is locked by TestNormalizeBucket
// and the day literal passthrough test instead.
func TestGormStoreSelectRowsNormalizesParseTimeBucket(t *testing.T) {
	db := openMetricDB(t)
	store := NewGormStore(db)

	seed := []string{
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01T10:00:00Z', 10, NULL, 'x', 'x', 'x')`,
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, sum_value, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01T11:00:00.000000000Z', 2, NULL, 'x', 'x', 'x')`,
	}
	for _, s := range seed {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	rows, err := store.SelectRows(context.Background(), GranularityHour, "http_request", "2026-01-01", "2026-01-01", nil)
	if err != nil {
		t.Fatalf("SelectRows error = %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}
	if rows[0].Bucket != "2026-01-01 10:00:00" || rows[0].EventCount != 10 {
		t.Fatalf("rows[0] = %+v, want normalized bucket literal", rows[0])
	}
	if rows[1].Bucket != "2026-01-01 11:00:00" || rows[1].EventCount != 2 {
		t.Fatalf("rows[1] = %+v, want normalized bucket literal", rows[1])
	}
}
