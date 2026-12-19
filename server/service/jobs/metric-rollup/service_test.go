package metricrollup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// fixedClock freezes time at 2026-01-15 13:30 local, so the default rollup
// window is the most recently completed hour 2026-01-15 12:00:00 and the
// derived day is 2026-01-15.
func fixedClock() func() time.Time {
	return func() time.Time { return time.Date(2026, 1, 15, 13, 30, 0, 0, time.Local) }
}

func fixedHourStart() time.Time { return time.Date(2026, 1, 15, 12, 0, 0, 0, time.Local) }

func fixedHourMinute() int64 { return metrics.MinuteEpoch(fixedHourStart()) }

func fp(v float64) *float64 { return &v }
func ip(v int64) *int64     { return &v }

// ---------------------------------------------------------------------------
// fake bucket reader
// ---------------------------------------------------------------------------

type fakeBuckets struct {
	mu    sync.Mutex
	data  map[int64]map[string]string
	fail  func(minute int64) error
	reads []int64
}

func newFakeBuckets() *fakeBuckets {
	return &fakeBuckets{data: make(map[int64]map[string]string)}
}

func (f *fakeBuckets) set(minute int64, fields map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[minute] = fields
}

func (f *fakeBuckets) ReadMinute(_ context.Context, minute int64) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, minute)
	if f.fail != nil {
		if err := f.fail(minute); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrMetricsUnavailable, err)
		}
	}
	raw := f.data[minute]
	if raw == nil {
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	return out, nil
}

func (f *fakeBuckets) readMinutes() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int64, len(f.reads))
	copy(out, f.reads)
	return out
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func hourRowByKey(t *testing.T, rows []HourRow, key string) HourRow {
	t.Helper()
	for _, r := range rows {
		if r.Metric+"|"+r.Tag == key {
			return r
		}
	}
	t.Fatalf("hour row %q not found in %+v", key, rows)
	return HourRow{}
}

func dayRowByKey(t *testing.T, rows []DayRow, key string) DayRow {
	t.Helper()
	for _, r := range rows {
		if r.Metric+"|"+r.Tag == key {
			return r
		}
	}
	t.Fatalf("day row %q not found in %+v", key, rows)
	return DayRow{}
}

func wantFloat(t *testing.T, got, want float64) {
	t.Helper()
	if got != want {
		t.Fatalf("float = %v, want %v", got, want)
	}
}

// ---------------------------------------------------------------------------
// tests
// ---------------------------------------------------------------------------

func TestRunEndToEnd(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	start := fixedHourMinute()
	// two minutes of data: a pure counter (no s/m/n) and a gauge (c/s/m/n)
	b.set(start, map[string]string{
		"http_request|GET /|c":     "3",
		"host_cpu_percent|node1|c": "2",
		"host_cpu_percent|node1|s": "30.5",
		"host_cpu_percent|node1|m": "20",
		"host_cpu_percent|node1|n": "10",
	})
	b.set(start+1, map[string]string{
		"http_request|GET /|c":     "2",
		"host_cpu_percent|node1|c": "1",
		"host_cpu_percent|node1|s": "15.0",
		"host_cpu_percent|node1|m": "25",
		"host_cpu_percent|node1|n": "5",
	})

	out, err := s.Run(context.Background(), "")
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	want := "已计算指标聚合：hour bucket=2026-01-15 12:00:00（2 组），day bucket=2026-01-15（2 组）"
	if out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}

	hours := st.HourRows("2026-01-15 12:00:00")
	if len(hours) != 2 {
		t.Fatalf("hour rows = %d, want 2 (%+v)", len(hours), hours)
	}
	req := hourRowByKey(t, hours, "http_request|GET /")
	if req.EventCount != 5 || req.MinuteCount != 2 || req.SumValue != nil || req.MaxValue != nil || req.MinValue != nil {
		t.Fatalf("http_request hour row = %+v", req)
	}
	gauge := hourRowByKey(t, hours, "host_cpu_percent|node1")
	if gauge.EventCount != 3 || gauge.MinuteCount != 2 {
		t.Fatalf("gauge hour row = %+v", gauge)
	}
	wantFloat(t, *gauge.SumValue, 45.5)
	wantFloat(t, *gauge.MaxValue, 25)
	wantFloat(t, *gauge.MinValue, 5)

	days := st.DayRows("2026-01-15")
	if len(days) != 2 {
		t.Fatalf("day rows = %d, want 2 (%+v)", len(days), days)
	}
	dreq := dayRowByKey(t, days, "http_request|GET /")
	if dreq.EventCount != 5 || dreq.SumValue != nil || dreq.MaxValue != nil || dreq.MinValue != nil {
		t.Fatalf("http_request day row = %+v", dreq)
	}
	if dreq.MinuteCount == nil || *dreq.MinuteCount != 2 {
		t.Fatalf("http_request day minute_count = %v, want 2", dreq.MinuteCount)
	}
	dgauge := dayRowByKey(t, days, "host_cpu_percent|node1")
	if dgauge.EventCount != 3 {
		t.Fatalf("gauge day row = %+v", dgauge)
	}
	wantFloat(t, *dgauge.SumValue, 45.5)
	wantFloat(t, *dgauge.MaxValue, 25)
	wantFloat(t, *dgauge.MinValue, 5)
	if dgauge.MinuteCount == nil || *dgauge.MinuteCount != 2 {
		t.Fatalf("gauge day minute_count = %v, want 2", dgauge.MinuteCount)
	}
}

func TestRunMonitorDisabled(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()), WithMonitor(disabledSwitch{}))

	out, err := s.Run(context.Background(), "")
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if out != DisabledMessage {
		t.Fatalf("Run output = %q, want %q", out, DisabledMessage)
	}
	if got := b.readMinutes(); len(got) != 0 {
		t.Fatalf("monitor disabled must not read Valkey, got %v", got)
	}
	if got := st.HourRows("2026-01-15 12:00:00"); len(got) != 0 {
		t.Fatalf("monitor disabled must not write hour rows, got %v", got)
	}
}

type disabledSwitch struct{}

func (disabledSwitch) Enabled() bool { return false }

func TestRunInvalidAtFailsClosed(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	out, err := s.Run(context.Background(), "not-a-time")
	if !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("error = %v, want ErrInvalidAt", err)
	}
	if out != "" {
		t.Fatalf("Run output on failure = %q, want empty", out)
	}
	// no read or write must have happened before the at-parse failure
	if got := b.readMinutes(); len(got) != 0 {
		t.Fatalf("invalid at must not read Valkey, got %v", got)
	}
	if got := st.HourRows("2026-01-15 12:00:00"); len(got) != 0 {
		t.Fatalf("invalid at must not write hour rows, got %v", got)
	}
}

func TestRunValkeyUnavailableFailsClosed(t *testing.T) {
	b := newFakeBuckets()
	b.fail = func(minute int64) error { return errors.New("valkey down") }
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	out, err := s.Run(context.Background(), "")
	if err == nil {
		t.Fatalf("Run must fail-closed on valkey failure, output=%q", out)
	}
	if !errors.Is(err, ErrMetricsUnavailable) {
		t.Fatalf("error = %v, want ErrMetricsUnavailable", err)
	}
	if out != "" {
		t.Fatalf("Run output on failure = %q, want empty", out)
	}
	// a read failure must not produce a partial hour/day write (no fake empty
	// aggregation — 15-ops.md G05)
	if got := st.HourRows("2026-01-15 12:00:00"); len(got) != 0 {
		t.Fatalf("failed read must not write hour rows, got %v", got)
	}
	if got := st.DayRows("2026-01-15"); len(got) != 0 {
		t.Fatalf("failed read must not write day rows, got %v", got)
	}
}

func TestRunStoreFailureFailsClosed(t *testing.T) {
	b := newFakeBuckets()
	start := fixedHourMinute()
	b.set(start, map[string]string{"http_request|GET /|c": "1"})
	s := New(b, failingStore{}, WithClock(fixedClock()))

	out, err := s.Run(context.Background(), "")
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("error = %v, want ErrStoreUnavailable", err)
	}
	if out != "" {
		t.Fatalf("Run output on failure = %q, want empty", out)
	}
}

type failingStore struct{}

func (failingStore) ReplaceHour(context.Context, string, []HourRow) error {
	return fmt.Errorf("%w: boom", ErrStoreUnavailable)
}
func (failingStore) ReplaceBucket(context.Context, string, []MinuteRow) error {
	return fmt.Errorf("%w: boom", ErrStoreUnavailable)
}
func (failingStore) ReplaceDayFromHours(context.Context, string, string, string) (int64, error) {
	return 0, fmt.Errorf("%w: boom", ErrStoreUnavailable)
}

func TestRollupHourIdempotentRerun(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	start := fixedHourMinute()
	b.set(start, map[string]string{"http_request|GET /|c": "3"})

	if _, err := s.RollupHour(context.Background(), ""); err != nil {
		t.Fatalf("first rollup error = %v", err)
	}
	if _, err := s.RollupHour(context.Background(), ""); err != nil {
		t.Fatalf("second rollup error = %v", err)
	}
	rows := st.HourRows("2026-01-15 12:00:00")
	if len(rows) != 1 {
		t.Fatalf("hour rows = %d, want 1 (no duplicate on re-run)", len(rows))
	}
	if rows[0].EventCount != 3 {
		t.Fatalf("hour row = %+v", rows[0])
	}
	// the minute backfill is also overwrite-in-place
	mrows := st.MinuteRows(bucketStartOf(start))
	if len(mrows) != 1 {
		t.Fatalf("minute rows = %d, want 1", len(mrows))
	}
}

func TestRollupHourEmptyBucketKeepsExistingMinuteRows(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	start := fixedHourMinute()
	// pre-existing minute row (flushed by a previous pass); now the Valkey
	// bucket has expired and reads empty.
	st.SeedMinute(bucketStartOf(start), []MinuteRow{
		{Metric: "http_request", Tag: "GET /", BucketStart: bucketStartOf(start), EventCount: 7},
	})
	// another minute in the hour still has data
	b.set(start+1, map[string]string{"http_error|POST /x|c": "4"})

	res, err := s.RollupHour(context.Background(), "")
	if err != nil {
		t.Fatalf("RollupHour error = %v", err)
	}
	// only the non-empty minute (start+1) is backfilled; the empty minute's
	// previously persisted rows must be preserved, not deleted.
	if got := st.MinuteRows(bucketStartOf(start)); len(got) != 1 || got[0].EventCount != 7 {
		t.Fatalf("empty minute must keep existing rows, got %v", got)
	}
	if res.Minutes != 1 || res.MinuteRows != 1 {
		t.Fatalf("result minutes/rows = %d/%d, want 1/1", res.Minutes, res.MinuteRows)
	}
}

func TestRollupHourNilFieldSemantics(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	start := fixedHourMinute()
	// a pure counter (no s/m/n) and a duration histogram (s, no m/n)
	b.set(start, map[string]string{
		"http_request|GET /|c":   "5",
		"queue_job_duration|q|c": "1",
		"queue_job_duration|q|s": "8.25",
	})

	if _, err := s.RollupHour(context.Background(), ""); err != nil {
		t.Fatalf("RollupHour error = %v", err)
	}
	rows := st.HourRows("2026-01-15 12:00:00")
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	counter := hourRowByKey(t, rows, "http_request|GET /")
	if counter.SumValue != nil || counter.MaxValue != nil || counter.MinValue != nil {
		t.Fatalf("pure counter must have nil sum/max/min, got %+v", counter)
	}
	if counter.MinuteCount != 1 {
		t.Fatalf("counter minute_count = %d, want 1", counter.MinuteCount)
	}
	hist := hourRowByKey(t, rows, "queue_job_duration|q")
	if hist.SumValue == nil || *hist.SumValue != 8.25 || hist.MaxValue != nil || hist.MinValue != nil {
		t.Fatalf("duration histogram fields wrong, got %+v", hist)
	}
}

func TestRollupHourAtOption(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	// backfill a specific past hour via --at
	atHour := time.Date(2026, 1, 14, 9, 0, 0, 0, time.Local)
	startMin := metrics.MinuteEpoch(atHour)
	b.set(startMin, map[string]string{"http_request|GET /|c": "9"})

	res, err := s.RollupHour(context.Background(), "2026-01-14 09:15")
	if err != nil {
		t.Fatalf("RollupHour error = %v", err)
	}
	if res.BucketStart != "2026-01-14 09:00:00" {
		t.Fatalf("bucket_start = %q, want 2026-01-14 09:00:00", res.BucketStart)
	}
	if got := st.HourRows("2026-01-14 09:00:00"); len(got) != 1 {
		t.Fatalf("hour rows = %d, want 1", len(got))
	}
}

func TestRollupDayFromHours(t *testing.T) {
	st := NewMemoryStore()
	s := New(nil, st, WithClock(fixedClock()))

	// Seed metric_hour rows for 2026-01-15 (two hours, same tag across both,
	// plus a second tag and a gauge) and one out-of-window hour.
	st.SeedHour("2026-01-15 10:00:00", []HourRow{
		{Metric: "http_request", Tag: "GET /", EventCount: 3, MinuteCount: 2},
		{Metric: "http_request", Tag: "POST /x", EventCount: 1, MinuteCount: 1},
		{Metric: "host_cpu_percent", Tag: "node1", EventCount: 2, SumValue: fp(30), MaxValue: fp(20), MinValue: fp(10), MinuteCount: 2},
	})
	st.SeedHour("2026-01-15 11:00:00", []HourRow{
		{Metric: "http_request", Tag: "GET /", EventCount: 2, MinuteCount: 1},
		{Metric: "host_cpu_percent", Tag: "node1", EventCount: 1, SumValue: fp(15), MaxValue: fp(25), MinValue: fp(5), MinuteCount: 1},
	})
	st.SeedHour("2026-01-14 23:00:00", []HourRow{
		{Metric: "http_request", Tag: "GET /", EventCount: 99, MinuteCount: 1},
	})

	res, err := s.RollupDay(context.Background(), "2026-01-15 00:00")
	if err != nil {
		t.Fatalf("RollupDay error = %v", err)
	}
	if res.BucketDate != "2026-01-15" {
		t.Fatalf("bucket_date = %q, want 2026-01-15", res.BucketDate)
	}
	if res.Groups != 3 {
		t.Fatalf("groups = %d, want 3", res.Groups)
	}

	days := st.DayRows("2026-01-15")
	if len(days) != 3 {
		t.Fatalf("day rows = %d, want 3 (%+v)", len(days), days)
	}
	req := dayRowByKey(t, days, "http_request|GET /")
	if req.EventCount != 5 || req.SumValue != nil {
		t.Fatalf("http_request day row = %+v", req)
	}
	if req.MinuteCount == nil || *req.MinuteCount != 3 {
		t.Fatalf("http_request day minute_count = %v, want 3", req.MinuteCount)
	}
	gauge := dayRowByKey(t, days, "host_cpu_percent|node1")
	if gauge.EventCount != 3 {
		t.Fatalf("gauge day row = %+v", gauge)
	}
	wantFloat(t, *gauge.SumValue, 45)
	wantFloat(t, *gauge.MaxValue, 25)
	wantFloat(t, *gauge.MinValue, 5)
	if gauge.MinuteCount == nil || *gauge.MinuteCount != 3 {
		t.Fatalf("gauge day minute_count = %v, want 3", gauge.MinuteCount)
	}
}

func TestRollupDayEmptyAtIsYesterday(t *testing.T) {
	st := NewMemoryStore()
	s := New(nil, st, WithClock(fixedClock()))

	res, err := s.RollupDay(context.Background(), "")
	if err != nil {
		t.Fatalf("RollupDay error = %v", err)
	}
	if res.BucketDate != "2026-01-14" {
		t.Fatalf("bucket_date = %q, want 2026-01-14 (yesterday)", res.BucketDate)
	}
}

func TestRollupDayInvalidAt(t *testing.T) {
	st := NewMemoryStore()
	s := New(nil, st, WithClock(fixedClock()))

	_, err := s.RollupDay(context.Background(), "garbage")
	if !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("error = %v, want ErrInvalidAt", err)
	}
}

func TestRunMissingDependencyFailsClosed(t *testing.T) {
	s := New(nil, NewMemoryStore(), WithClock(fixedClock()))
	out, err := s.Run(context.Background(), "")
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("nil buckets error = %v, want ErrStoreUnavailable", err)
	}
	if out != "" {
		t.Fatalf("output = %q, want empty", out)
	}
}

func TestResolveHourBucketDefault(t *testing.T) {
	start, epoch, err := resolveHourBucket(fixedClock()(), "")
	if err != nil {
		t.Fatalf("resolveHourBucket error = %v", err)
	}
	if start != "2026-01-15 12:00:00" {
		t.Fatalf("bucket_start = %q, want 2026-01-15 12:00:00", start)
	}
	if epoch != metrics.MinuteEpoch(time.Date(2026, 1, 15, 12, 0, 0, 0, time.Local)) {
		t.Fatalf("epoch = %d, want %d", epoch, metrics.MinuteEpoch(fixedHourStart()))
	}
}

func TestResolveHourBucketAtFloor(t *testing.T) {
	start, _, err := resolveHourBucket(fixedClock()(), "2026-01-14 09:59")
	if err != nil {
		t.Fatalf("resolveHourBucket error = %v", err)
	}
	if start != "2026-01-14 09:00:00" {
		t.Fatalf("bucket_start = %q, want 2026-01-14 09:00:00", start)
	}
}

func TestParseAtRejectsBad(t *testing.T) {
	for _, bad := range []string{"2026-13-45 99:99", "2026/01/14 09:00", "2026-01-14", "not-a-time"} {
		if _, err := parseAt(bad); !errors.Is(err, ErrInvalidAt) {
			t.Fatalf("parseAt(%q) = %v, want ErrInvalidAt", bad, err)
		}
	}
}

func TestNextDay(t *testing.T) {
	if got := nextDay("2026-01-15"); got != "2026-01-16" {
		t.Fatalf("nextDay = %q, want 2026-01-16", got)
	}
	// month rollover
	if got := nextDay("2026-01-31"); got != "2026-02-01" {
		t.Fatalf("nextDay(month rollover) = %q, want 2026-02-01", got)
	}
}

func TestParseMinuteBucket(t *testing.T) {
	raw := map[string]string{
		"http_request|GET /|c":     "3",
		"http_request|GET /|s":     "1.5",
		"host_cpu_percent|node1|c": "2",
		"host_cpu_percent|node1|m": "20.0",
		"host_cpu_percent|node1|n": "10.0",
		"malformed-field":          "x",
		"a|b|c|d":                  "1",
	}
	got := parseMinuteBucket(raw)
	if len(got) != 2 {
		t.Fatalf("groups = %d, want 2 (%v)", len(got), got)
	}
	req := got["http_request|GET /"]
	if req.Count != 3 || req.Sum == nil || *req.Sum != 1.5 || req.Max != nil || req.Min != nil {
		t.Fatalf("http_request group = %+v", req)
	}
	gauge := got["host_cpu_percent|node1"]
	if gauge.Count != 2 || gauge.Sum != nil || gauge.Max == nil || *gauge.Max != 20 || gauge.Min == nil || *gauge.Min != 10 {
		t.Fatalf("gauge group = %+v", gauge)
	}
}

func TestMinuteKey(t *testing.T) {
	if got := minuteKey(29166667); got != "metric:m:29166667" {
		t.Fatalf("minuteKey = %q, want %q", got, "metric:m:29166667")
	}
}

func TestBucketStartOf(t *testing.T) {
	got := bucketStartOf(29166667)
	if !strings.HasSuffix(got, ":00") {
		t.Fatalf("bucketStartOf = %q, want seconds 00", got)
	}
	want := time.Unix(29166667*60, 0).In(time.Local).Format("2006-01-02 15:04:05")
	if got != want {
		t.Fatalf("bucketStartOf = %q, want %q", got, want)
	}
}
