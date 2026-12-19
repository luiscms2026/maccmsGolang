package metricflushminute

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// fixedClock freezes time at a second whose minute epoch is exact
// (1750000020 == 60 * 29166667), so window arithmetic has no fractional minute.
func fixedClock() func() time.Time {
	t := time.Unix(1750000020, 0)
	return func() time.Time { return t }
}

func currentMinute() int64 { return metrics.MinuteEpoch(fixedClock()()) }

func fp(v float64) *float64 { return &v }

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
			// The production redisBucketReader wraps any Valkey read failure as
			// ErrMetricsUnavailable; the fake mirrors that contract so the
			// fail-closed assertion exercises the same error identity.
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

func wantFloat(t *testing.T, got, want float64) {
	t.Helper()
	if got != want { // stored via ParseFloat/FormatFloat round-trip, exact here
		t.Fatalf("float = %v, want %v", got, want)
	}
}

func wantBucketStart(t *testing.T, minute int64) string {
	t.Helper()
	return time.Unix(minute*60, 0).In(time.Local).Format("2006-01-02 15:04:05")
}

// ---------------------------------------------------------------------------
// tests
// ---------------------------------------------------------------------------

func TestRunSuccess(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	cur := currentMinute()
	// one non-empty ended minute
	b.set(cur-2, map[string]string{
		"http_request|GET /|c": "3",
		"http_request|GET /|s": "1.5",
	})

	out, err := s.Run(context.Background())
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	want := fmt.Sprintf("已写入指标分钟粒度：minutes=%d rows=%d", 1, 1)
	if out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}
}

func TestRunMonitorDisabled(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()), WithMonitor(disabledSwitch{}))

	out, err := s.Run(context.Background())
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if out != DisabledMessage {
		t.Fatalf("Run output = %q, want %q", out, DisabledMessage)
	}
	if got := b.readMinutes(); len(got) != 0 {
		t.Fatalf("monitor disabled must not read Valkey, got reads %v", got)
	}
	if got := st.Rows(wantBucketStart(t, currentMinute()-1)); len(got) != 0 {
		t.Fatalf("monitor disabled must not write, got %v", got)
	}
}

type disabledSwitch struct{}

func (disabledSwitch) Enabled() bool { return false }

func TestFlushWindowExcludesCurrentMinute(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()), WithLookback(3))

	cur := currentMinute()
	// seed the current (still-filling) minute and two ended minutes
	b.set(cur, map[string]string{"http_request|now|c": "9"})
	b.set(cur-1, map[string]string{"http_request|GET /|c": "1"})
	b.set(cur-2, map[string]string{"http_request|GET /|c": "2"})
	b.set(cur-3, map[string]string{"http_request|GET /|c": "3"})

	res, err := s.FlushRecentMinutes(context.Background())
	if err != nil {
		t.Fatalf("FlushRecentMinutes error = %v", err)
	}
	if res.Minutes != 3 || res.Rows != 3 {
		t.Fatalf("result = %+v, want minutes=3 rows=3", res)
	}
	// the current minute (cur) must not have been read
	for _, m := range b.readMinutes() {
		if m == cur {
			t.Fatalf("current still-filling minute must not be read, reads=%v", b.readMinutes())
		}
	}
	// rows for cur-1, cur-2, cur-3 present; cur absent
	for _, m := range []int64{cur - 1, cur - 2, cur - 3} {
		if got := st.Rows(wantBucketStart(t, m)); len(got) != 1 {
			t.Fatalf("minute %d rows = %d, want 1", m, len(got))
		}
	}
	if got := st.Rows(wantBucketStart(t, cur)); len(got) != 0 {
		t.Fatalf("current minute must not be flushed, got %v", got)
	}
}

func TestFlushEmptyBucketKeepsExistingRows(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()), WithLookback(2))

	cur := currentMinute()
	// pre-existing row for minute cur-1 (previously flushed)
	existing := []MinuteRow{{Metric: "http_request", Tag: "GET /", BucketStart: wantBucketStart(t, cur-1), EventCount: 7}}
	st.Seed(wantBucketStart(t, cur-1), existing)
	// minute cur-1 bucket now reads empty (TTL expired); minute cur-2 has data
	b.set(cur-2, map[string]string{"http_error|POST /x|c": "4"})

	res, err := s.FlushRecentMinutes(context.Background())
	if err != nil {
		t.Fatalf("FlushRecentMinutes error = %v", err)
	}
	if res.Minutes != 1 || res.Rows != 1 {
		t.Fatalf("result = %+v, want minutes=1 rows=1", res)
	}
	// empty bucket must not have deleted the pre-existing row
	if got := st.Rows(wantBucketStart(t, cur-1)); len(got) != 1 || got[0].EventCount != 7 {
		t.Fatalf("empty bucket must keep existing rows, got %v", got)
	}
}

func TestFlushIdempotentRerun(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()), WithLookback(1))

	cur := currentMinute()
	b.set(cur-1, map[string]string{
		"host_cpu_percent|node1|c": "2",
		"host_cpu_percent|node1|s": "30.5",
		"host_cpu_percent|node1|m": "20",
		"host_cpu_percent|node1|n": "10",
	})

	if _, err := s.FlushRecentMinutes(context.Background()); err != nil {
		t.Fatalf("first flush error = %v", err)
	}
	// second run overwrites, never duplicates
	if _, err := s.FlushRecentMinutes(context.Background()); err != nil {
		t.Fatalf("second flush error = %v", err)
	}
	rows := st.Rows(wantBucketStart(t, cur-1))
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1 (no duplicate on re-run)", len(rows))
	}
	r := rows[0]
	if r.Metric != "host_cpu_percent" || r.Tag != "node1" || r.EventCount != 2 {
		t.Fatalf("row = %+v", r)
	}
	wantFloat(t, *r.SumValue, 30.5)
	wantFloat(t, *r.MaxValue, 20)
	wantFloat(t, *r.MinValue, 10)
}

func TestFlushGaugeNilFields(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()), WithLookback(1))

	cur := currentMinute()
	// a pure counter (no s/m/n) and a duration histogram (no m/n)
	b.set(cur-1, map[string]string{
		"http_request|GET /|c":   "5",
		"queue_job_duration|q|c": "1",
		"queue_job_duration|q|s": "8.25",
	})

	if _, err := s.FlushRecentMinutes(context.Background()); err != nil {
		t.Fatalf("flush error = %v", err)
	}
	rows := st.Rows(wantBucketStart(t, cur-1))
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	byKey := map[string]MinuteRow{}
	for _, r := range rows {
		byKey[r.Metric+"|"+r.Tag] = r
	}
	counter := byKey["http_request|GET /"]
	if counter.SumValue != nil || counter.MaxValue != nil || counter.MinValue != nil {
		t.Fatalf("pure counter must have nil sum/max/min, got %+v", counter)
	}
	hist := byKey["queue_job_duration|q"]
	if hist.SumValue == nil || *hist.SumValue != 8.25 || hist.MaxValue != nil || hist.MinValue != nil {
		t.Fatalf("duration histogram fields wrong, got %+v", hist)
	}
}

func TestFlushValkeyUnavailableFailsClosed(t *testing.T) {
	b := newFakeBuckets()
	b.fail = func(minute int64) error { return errors.New("valkey down") }
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()))

	_, err := s.FlushRecentMinutes(context.Background())
	if !errors.Is(err, ErrMetricsUnavailable) {
		t.Fatalf("error = %v, want ErrMetricsUnavailable", err)
	}
	// no partial write
	for _, m := range b.readMinutes() {
		if got := st.Rows(wantBucketStart(t, m)); len(got) != 0 {
			t.Fatalf("failed read must not write, minute %d rows=%v", m, got)
		}
	}

	// Run must surface the failure (not a fake success)
	out, err := s.Run(context.Background())
	if err == nil {
		t.Fatalf("Run must fail-closed on valkey failure, output=%q", out)
	}
	if out != "" {
		t.Fatalf("Run output on failure = %q, want empty", out)
	}
}

func TestFlushStoreFailureFailsClosed(t *testing.T) {
	b := newFakeBuckets()
	cur := currentMinute()
	b.set(cur-1, map[string]string{"http_request|GET /|c": "1"})
	s := New(b, failingStore{}, WithClock(fixedClock()), WithLookback(1))

	_, err := s.FlushRecentMinutes(context.Background())
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("error = %v, want ErrStoreUnavailable", err)
	}
}

type failingStore struct{}

func (failingStore) ReplaceBucket(context.Context, string, []MinuteRow) error {
	return fmt.Errorf("%w: boom", ErrStoreUnavailable)
}

func TestFlushMissingDependencyFailsClosed(t *testing.T) {
	s := New(nil, NewMemoryStore(), WithClock(fixedClock()))
	_, err := s.FlushRecentMinutes(context.Background())
	if !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("nil buckets error = %v, want ErrStoreUnavailable", err)
	}
}

func TestLookbackClampedToOne(t *testing.T) {
	b := newFakeBuckets()
	st := NewMemoryStore()
	s := New(b, st, WithClock(fixedClock()), WithLookback(0))

	cur := currentMinute()
	b.set(cur-1, map[string]string{"http_request|GET /|c": "1"})
	b.set(cur-2, map[string]string{"http_request|GET /|c": "2"})

	res, err := s.FlushRecentMinutes(context.Background())
	if err != nil {
		t.Fatalf("flush error = %v", err)
	}
	if res.Minutes != 1 {
		t.Fatalf("lookback 0 must clamp to 1, got minutes=%d", res.Minutes)
	}
}

func TestParseMinuteBucket(t *testing.T) {
	raw := map[string]string{
		"http_request|GET /|c":     "3",
		"http_request|GET /|s":     "1.5",
		"host_cpu_percent|node1|c": "2",
		"host_cpu_percent|node1|m": "20.0",
		"host_cpu_percent|node1|n": "10.0",
		"malformed-field":          "x", // no two pipes → skipped
		"a|b|c|d":                  "1", // four parts → skipped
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

func TestParseMinuteBucketMalformedFloatBecomesZero(t *testing.T) {
	raw := map[string]string{
		"queue_job_duration|q|c": "1",
		"queue_job_duration|q|s": "not-a-number", // v11 (float) cast → 0.0
	}
	got := parseMinuteBucket(raw)
	v := got["queue_job_duration|q"]
	if v.Sum == nil || *v.Sum != 0 {
		t.Fatalf("malformed sum must become 0.0, got %+v", v)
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

func TestBuildRowsOrderDeterministic(t *testing.T) {
	bucket := map[string]bucketValue{
		"z_metric|b": {Count: 1},
		"a_metric|c": {Count: 2},
		"a_metric|a": {Count: 3},
	}
	rows := buildRows(bucket, "2026-01-01 00:00:00")
	got := make([]string, len(rows))
	for i, r := range rows {
		got[i] = r.Metric + "|" + r.Tag
	}
	sort.Strings(got)
	if got[0] != "a_metric|a" || got[1] != "a_metric|c" || got[2] != "z_metric|b" {
		t.Fatalf("order = %v, want [a_metric|a a_metric|c z_metric|b]", got)
	}
}
