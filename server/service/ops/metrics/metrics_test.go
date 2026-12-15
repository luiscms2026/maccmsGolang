package metrics

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// fixedClock returns a clock frozen at a time whose minute epoch is exact
// (1750000020 == 60 * 29166667).
func fixedClock() func() time.Time {
	t := time.Unix(1750000020, 0)
	return func() time.Time { return t }
}

// newTestService wires a MetricsService over the fake with a frozen clock and
// an error-level observer for asserting "write failures are only logged".
func newTestService(f *fakeRedis) (*MetricsService, *observer.ObservedLogs) {
	core, logs := observer.New(zap.ErrorLevel)
	s := NewMetricsService(f, WithClock(fixedClock()), WithLogger(zap.New(core)))
	return s, logs
}

// ---------------------------------------------------------------------------
// in-memory redis double
// ---------------------------------------------------------------------------

type evalCall struct {
	script string
	keys   []string
	args   []interface{}
}

type fakeRedis struct {
	mu   sync.Mutex
	hash map[string]map[string]string
	ttl  map[string]time.Duration
	fail func(method string) error

	evalCalls       []evalCall
	hincrCalls      int
	hincrFloatCalls int
	expireCalls     int
	hgetallCalls    int
}

func newFakeRedis() *fakeRedis {
	return &fakeRedis{
		hash: make(map[string]map[string]string),
		ttl:  make(map[string]time.Duration),
	}
}

func (f *fakeRedis) err(method string) error {
	if f.fail == nil {
		return nil
	}
	return f.fail(method)
}

func (f *fakeRedis) hashFor(key string) map[string]string {
	h := f.hash[key]
	if h == nil {
		h = make(map[string]string)
		f.hash[key] = h
	}
	return h
}

func (f *fakeRedis) HIncrBy(_ context.Context, key, field string, incr int64) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hincrCalls++
	if err := f.err("hincrby"); err != nil {
		return redis.NewIntResult(0, err)
	}
	h := f.hashFor(key)
	cur, _ := strconv.ParseInt(h[field], 10, 64)
	nv := cur + incr
	h[field] = strconv.FormatInt(nv, 10)
	return redis.NewIntResult(nv, nil)
}

func (f *fakeRedis) HIncrByFloat(_ context.Context, key, field string, incr float64) *redis.FloatCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hincrFloatCalls++
	if err := f.err("hincrbyfloat"); err != nil {
		return redis.NewFloatResult(0, err)
	}
	h := f.hashFor(key)
	cur, _ := strconv.ParseFloat(h[field], 64)
	nv := cur + incr
	h[field] = strconv.FormatFloat(nv, 'g', -1, 64)
	return redis.NewFloatResult(nv, nil)
}

func (f *fakeRedis) HGetAll(_ context.Context, key string) *redis.MapStringStringCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hgetallCalls++
	if err := f.err("hgetall"); err != nil {
		return redis.NewMapStringStringResult(nil, err)
	}
	h := f.hash[key]
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = v
	}
	return redis.NewMapStringStringResult(out, nil)
}

func (f *fakeRedis) Expire(_ context.Context, key string, expiration time.Duration) *redis.BoolCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expireCalls++
	if err := f.err("expire"); err != nil {
		return redis.NewBoolResult(false, err)
	}
	f.ttl[key] = expiration
	return redis.NewBoolResult(true, nil)
}

// Eval applies the gauge Lua semantics (c+1, s+=v, m=max, n=min, ttl refresh)
// atomically under the mutex, using the caller's KEYS/ARGV mapping. This lets
// tests assert the real resulting hash state and that ObserveGauge issues one
// single atomic Eval rather than a split read-then-write.
func (f *fakeRedis) Eval(_ context.Context, script string, keys []string, args ...interface{}) *redis.Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evalCalls = append(f.evalCalls, evalCall{script: script, keys: keys, args: args})
	if err := f.err("eval"); err != nil {
		return redis.NewCmdResult(nil, err)
	}
	if len(keys) != 1 || len(args) != 6 {
		return redis.NewCmdResult(nil, errors.New("bad gauge eval arity"))
	}
	key := keys[0]
	fieldC := args[0].(string)
	fieldS := args[1].(string)
	fieldM := args[2].(string)
	valueStr := args[3].(string)
	ttlStr := args[4].(string)
	fieldN := args[5].(string)

	value, _ := strconv.ParseFloat(valueStr, 64)
	h := f.hashFor(key)

	c, _ := strconv.ParseInt(h[fieldC], 10, 64)
	h[fieldC] = strconv.FormatInt(c+1, 10)

	s, _ := strconv.ParseFloat(h[fieldS], 64)
	h[fieldS] = strconv.FormatFloat(s+value, 'g', -1, 64)

	if cur, ok := h[fieldM]; !ok {
		h[fieldM] = valueStr
	} else if cm, _ := strconv.ParseFloat(cur, 64); cm < value {
		h[fieldM] = valueStr
	}

	if cur, ok := h[fieldN]; !ok {
		h[fieldN] = valueStr
	} else if cn, _ := strconv.ParseFloat(cur, 64); cn > value {
		h[fieldN] = valueStr
	}

	if ttlSec, err := strconv.Atoi(ttlStr); err == nil {
		f.ttl[key] = time.Duration(ttlSec) * time.Second
	}
	return redis.NewCmdResult(int64(1), nil)
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func getField(t *testing.T, f *fakeRedis, key, field string) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hash[key][field]
}

func getTTL(t *testing.T, f *fakeRedis, key string) time.Duration {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ttl[key]
}

func wantFloat(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("float = %v, want %v", got, want)
	}
}

// ---------------------------------------------------------------------------
// tests
// ---------------------------------------------------------------------------

func TestKnownMetricsWhitelist(t *testing.T) {
	if len(KNOWN_METRICS) != 17 {
		t.Fatalf("len(KNOWN_METRICS) = %d, want 17", len(KNOWN_METRICS))
	}
	seen := make(map[string]struct{}, len(KNOWN_METRICS))
	for _, m := range KNOWN_METRICS {
		if _, dup := seen[m]; dup {
			t.Fatalf("KNOWN_METRICS duplicate %q", m)
		}
		seen[m] = struct{}{}
	}

	all := []string{
		MetricHTTPRequest, MetricHTTPError, MetricCollectRunSuccess,
		MetricCollectRunFailure, MetricAICall, MetricAICallFailure,
		MetricQueueJobDuration, MetricHTTPRateLimited, MetricHTTPSlow,
		MetricPluginHookDuration, MetricCustomScheduleTaskFailed,
		MetricHostCPUPercent, MetricHostMemPercent, MetricHostDiskPercent,
		MetricMySQLThreadsRunning, MetricMySQLQPS, MetricValkeyUsedMemoryPercent,
	}
	for _, m := range all {
		if _, ok := seen[m]; !ok {
			t.Fatalf("KNOWN_METRICS missing %q", m)
		}
	}

	known := make(map[string]struct{}, len(KNOWN_METRICS))
	for _, m := range KNOWN_METRICS {
		known[m] = struct{}{}
	}
	for _, m := range GAUGE_METRICS {
		if _, ok := known[m]; !ok {
			t.Fatalf("gauge metric %q not in KNOWN_METRICS", m)
		}
	}
	for _, m := range DURATION_METRICS {
		if _, ok := known[m]; !ok {
			t.Fatalf("duration metric %q not in KNOWN_METRICS", m)
		}
	}
	gauge := make(map[string]struct{}, len(GAUGE_METRICS))
	for _, m := range GAUGE_METRICS {
		gauge[m] = struct{}{}
	}
	for _, m := range DURATION_METRICS {
		if _, ok := gauge[m]; ok {
			t.Fatalf("metric %q is both gauge and duration", m)
		}
	}
}

func TestMinuteEpoch(t *testing.T) {
	cases := []struct {
		unix int64
		want int64
	}{
		{0, 0},
		{59, 0},
		{60, 1},
		{1750000020, 29166667},
	}
	for _, c := range cases {
		if got := MinuteEpoch(time.Unix(c.unix, 0)); got != c.want {
			t.Fatalf("MinuteEpoch(%d) = %d, want %d", c.unix, got, c.want)
		}
	}
}

func TestIncrementCounter(t *testing.T) {
	f := newFakeRedis()
	s, _ := newTestService(f)

	s.IncrementCounter(MetricHTTPRequest, "GET /", 1)
	s.IncrementCounter(MetricHTTPRequest, "GET /", 5)
	s.IncrementCounter(MetricHTTPRequest, "", 2)

	key := minuteKey(MinuteEpoch(fixedClock()()))
	if got := getField(t, f, key, field(MetricHTTPRequest, "GET /", kindCount)); got != "6" {
		t.Fatalf("count field = %q, want %q", got, "6")
	}
	if got := getField(t, f, key, field(MetricHTTPRequest, "", kindCount)); got != "2" {
		t.Fatalf("untagged count field = %q, want %q", got, "2")
	}
	if got := getTTL(t, f, key); got != minuteTTL {
		t.Fatalf("ttl = %v, want %v", got, minuteTTL)
	}
}

func TestObserveDuration(t *testing.T) {
	f := newFakeRedis()
	s, _ := newTestService(f)

	s.ObserveDuration(MetricQueueJobDuration, "collect.fetch", 10.5)
	s.ObserveDuration(MetricQueueJobDuration, "collect.fetch", 4.0)

	key := minuteKey(MinuteEpoch(fixedClock()()))
	if got := getField(t, f, key, field(MetricQueueJobDuration, "collect.fetch", kindCount)); got != "2" {
		t.Fatalf("count field = %q, want %q", got, "2")
	}
	sum, _ := strconv.ParseFloat(getField(t, f, key, field(MetricQueueJobDuration, "collect.fetch", kindSum)), 64)
	wantFloat(t, sum, 14.5)
	if got := getTTL(t, f, key); got != minuteTTL {
		t.Fatalf("ttl = %v, want %v", got, minuteTTL)
	}
}

func TestObserveGauge(t *testing.T) {
	f := newFakeRedis()
	s, _ := newTestService(f)

	s.ObserveGauge(MetricHostCPUPercent, "node1", 10.5)
	s.ObserveGauge(MetricHostCPUPercent, "node1", 20.0)
	s.ObserveGauge(MetricHostCPUPercent, "node1", 5.0)

	if f.hincrCalls != 0 || f.hgetallCalls != 0 {
		t.Fatalf("gauge path must not split into HINCRBY/HGETALL (hincr=%d hgetall=%d)", f.hincrCalls, f.hgetallCalls)
	}
	f.mu.Lock()
	if len(f.evalCalls) != 3 {
		f.mu.Unlock()
		t.Fatalf("eval calls = %d, want 3 (one atomic script per observation)", len(f.evalCalls))
	}
	f.mu.Unlock()

	key := minuteKey(MinuteEpoch(fixedClock()()))
	if got := getField(t, f, key, field(MetricHostCPUPercent, "node1", kindCount)); got != "3" {
		t.Fatalf("count field = %q, want %q", got, "3")
	}
	sum, _ := strconv.ParseFloat(getField(t, f, key, field(MetricHostCPUPercent, "node1", kindSum)), 64)
	wantFloat(t, sum, 35.5)
	maxv, _ := strconv.ParseFloat(getField(t, f, key, field(MetricHostCPUPercent, "node1", kindMax)), 64)
	wantFloat(t, maxv, 20.0)
	minv, _ := strconv.ParseFloat(getField(t, f, key, field(MetricHostCPUPercent, "node1", kindMin)), 64)
	wantFloat(t, minv, 5.0)
	if got := getTTL(t, f, key); got != minuteTTL {
		t.Fatalf("ttl = %v, want %v", got, minuteTTL)
	}
}

func TestObserveGaugeDropsNonFinite(t *testing.T) {
	f := newFakeRedis()
	s, _ := newTestService(f)

	s.ObserveGauge(MetricHostCPUPercent, "node1", math.NaN())
	s.ObserveGauge(MetricHostCPUPercent, "node1", math.Inf(1))
	s.ObserveGauge(MetricHostCPUPercent, "node1", math.Inf(-1))

	f.mu.Lock()
	if len(f.evalCalls) != 0 {
		f.mu.Unlock()
		t.Fatalf("non-finite gauge values must not reach Valkey, got %d eval calls", len(f.evalCalls))
	}
	f.mu.Unlock()
}

func TestObserveGaugeConcurrentMaxMin(t *testing.T) {
	f := newFakeRedis()
	s, _ := newTestService(f)

	const n = 100
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 1; i <= n; i++ {
		go func(v int) {
			defer wg.Done()
			s.ObserveGauge(MetricHostCPUPercent, "node1", float64(v))
		}(i)
	}
	wg.Wait()

	key := minuteKey(MinuteEpoch(fixedClock()()))
	if got := getField(t, f, key, field(MetricHostCPUPercent, "node1", kindCount)); got != "100" {
		t.Fatalf("count field = %q, want %q", got, "100")
	}
	sum, _ := strconv.ParseFloat(getField(t, f, key, field(MetricHostCPUPercent, "node1", kindSum)), 64)
	wantFloat(t, sum, 5050.0)
	maxv, _ := strconv.ParseFloat(getField(t, f, key, field(MetricHostCPUPercent, "node1", kindMax)), 64)
	wantFloat(t, maxv, 100.0)
	minv, _ := strconv.ParseFloat(getField(t, f, key, field(MetricHostCPUPercent, "node1", kindMin)), 64)
	wantFloat(t, minv, 1.0)
}

func TestIncrementCounterWriteFailureOnlyLogs(t *testing.T) {
	f := newFakeRedis()
	f.fail = func(method string) error { return errors.New("valkey down") }
	s, logs := newTestService(f)

	s.IncrementCounter(MetricHTTPRequest, "GET /", 1) // must not panic
	s.ObserveDuration(MetricQueueJobDuration, "q", 1.0)
	s.ObserveGauge(MetricHostCPUPercent, "node1", 1.0)

	if logs.Len() != 3 {
		t.Fatalf("logged entries = %d, want 3 (one per dropped write)", logs.Len())
	}
	key := minuteKey(MinuteEpoch(fixedClock()()))
	if got := getField(t, f, key, field(MetricHTTPRequest, "GET /", kindCount)); got != "" {
		t.Fatalf("failed write must not persist, got %q", got)
	}
}

func TestIncrementCounterExpireFailureOnlyLogs(t *testing.T) {
	f := newFakeRedis()
	f.fail = func(method string) error {
		if method == "expire" {
			return errors.New("expire failed")
		}
		return nil
	}
	s, logs := newTestService(f)

	s.IncrementCounter(MetricHTTPRequest, "GET /", 1)

	// The HINCRBY already landed (same as v11: the count is written, the TTL
	// refresh failure is logged and dropped); no panic.
	if logs.Len() != 1 {
		t.Fatalf("logged entries = %d, want 1", logs.Len())
	}
	key := minuteKey(MinuteEpoch(fixedClock()()))
	if got := getField(t, f, key, field(MetricHTTPRequest, "GET /", kindCount)); got != "1" {
		t.Fatalf("count field = %q, want %q", got, "1")
	}
}

func TestSumRecentMinutes(t *testing.T) {
	f := newFakeRedis()
	s, _ := newTestService(f)
	nowMinute := MinuteEpoch(fixedClock()())

	// Seed three minute buckets: current, -1, -2. Include a second tag in one
	// bucket to prove tag isolation, and a duration-free minute (no s field).
	set := func(minute int64, tag string, count string, sum string) {
		h := f.hashFor(minuteKey(minute))
		h[field(MetricHTTPRequest, tag, kindCount)] = count
		if sum != "" {
			h[field(MetricHTTPRequest, tag, kindSum)] = sum
		}
	}
	set(nowMinute, "GET /", "2", "3.5")
	set(nowMinute, "POST /x", "9", "9.0") // different tag, must be excluded
	set(nowMinute-1, "GET /", "1", "")    // no sum field => sum 0
	set(nowMinute-2, "GET /", "4", "1.5")

	got, err := s.SumRecentMinutes(context.Background(), MetricHTTPRequest, "GET /", 3)
	if err != nil {
		t.Fatalf("SumRecentMinutes error = %v", err)
	}
	if got.Count != 7 {
		t.Fatalf("count = %d, want 7", got.Count)
	}
	wantFloat(t, got.Sum, 5.0)
}

func TestSumRecentMinutesClampsZeroMinutes(t *testing.T) {
	f := newFakeRedis()
	s, _ := newTestService(f)
	nowMinute := MinuteEpoch(fixedClock()())
	h := f.hashFor(minuteKey(nowMinute))
	h[field(MetricHTTPRequest, "GET /", kindCount)] = "5"
	h[field(MetricHTTPRequest, "GET /", kindSum)] = "2.5"

	got, err := s.SumRecentMinutes(context.Background(), MetricHTTPRequest, "GET /", 0)
	if err != nil {
		t.Fatalf("SumRecentMinutes error = %v", err)
	}
	if got.Count != 5 || got.Sum != 2.5 {
		t.Fatalf("SumRecentMinutes = %+v, want count=5 sum=2.5", got)
	}
}

func TestSumRecentMinutesReturnsMetricsUnavailable(t *testing.T) {
	f := newFakeRedis()
	f.fail = func(method string) error {
		if method == "hgetall" {
			return errors.New("valkey down")
		}
		return nil
	}
	s, _ := newTestService(f)

	got, err := s.SumRecentMinutes(context.Background(), MetricHTTPRequest, "GET /", 3)
	if got != nil {
		t.Fatalf("SumRecentMinutes must not return a zero sum on read failure, got %+v", got)
	}
	if !errors.Is(err, ErrMetricsUnavailable) {
		t.Fatalf("error = %v, want ErrMetricsUnavailable", err)
	}
}
