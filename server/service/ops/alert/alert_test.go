package alert

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
	"github.com/redis/go-redis/v9"
)

// fixedClock is a frozen clock whose minute epoch is exact (1750000020 ==
// 60 * 29166667), so the metrics bucket and the evaluator share one minute.
func fixedClock() func() time.Time {
	t := time.Unix(1750000020, 0)
	return func() time.Time { return t }
}

// varClock is a manually advanced clock for the pending/recover/silence tests.
type varClock struct {
	mu sync.Mutex
	t  time.Time
}

func newVarClock() *varClock { return &varClock{t: time.Unix(1750000020, 0)} }
func (c *varClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *varClock) advance(sec int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Duration(sec) * time.Second)
}

// mapConfig is a ConfigSource double.
type mapConfig struct {
	monitor    map[string]string
	recipients []string
}

func (c mapConfig) MonitorHas(key string) bool {
	v, ok := c.monitor[key]
	return ok && strings.TrimSpace(v) != ""
}
func (c mapConfig) MailRecipients() []string { return c.recipients }

// body decodes a JSON request body with UseNumber, so integers stay
// distinguishable from floats and strings (mirroring PHP json_decode).
func body(t *testing.T, s string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode body %q: %v", s, err)
	}
	return m
}

// stubReader is a MetricReader double for the state-machine tests.
type stubReader struct {
	sum *metrics.MetricSum
	err error
}

func (r stubReader) SumRecentMinutes(context.Context, string, string, int) (*metrics.MetricSum, error) {
	return r.sum, r.err
}

// recordingNotifier records each dispatch and pretends every channel sent.
type recordingNotifier struct {
	mu    sync.Mutex
	calls []notifyCall
}

type notifyCall struct {
	event     AlertEvent
	isRecover bool
}

func (r *recordingNotifier) Notify(_ context.Context, ev AlertEvent, rule AlertRule, isRecover bool, _ int64) Delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, notifyCall{event: ev, isRecover: isRecover})
	return Delivery{Sent: ParseChannels(rule.Channels)}
}

func (r *recordingNotifier) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// --- in-memory redis double (exercises the real metrics.MetricsService) ---

type testRedis struct {
	mu   sync.Mutex
	hash map[string]map[string]string
}

func newTestRedis() *testRedis { return &testRedis{hash: map[string]map[string]string{}} }

func (r *testRedis) HIncrBy(_ context.Context, key, field string, incr int64) *redis.IntCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.hash[key]
	if h == nil {
		h = map[string]string{}
		r.hash[key] = h
	}
	cur, _ := strconv.ParseInt(h[field], 10, 64)
	nv := cur + incr
	h[field] = strconv.FormatInt(nv, 10)
	return redis.NewIntResult(nv, nil)
}

func (r *testRedis) HIncrByFloat(_ context.Context, key, field string, incr float64) *redis.FloatCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.hash[key]
	if h == nil {
		h = map[string]string{}
		r.hash[key] = h
	}
	cur, _ := strconv.ParseFloat(h[field], 64)
	nv := cur + incr
	h[field] = strconv.FormatFloat(nv, 'g', -1, 64)
	return redis.NewFloatResult(nv, nil)
}

func (r *testRedis) HGetAll(_ context.Context, key string) *redis.MapStringStringCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]string{}
	for k, v := range r.hash[key] {
		out[k] = v
	}
	return redis.NewMapStringStringResult(out, nil)
}

func (r *testRedis) Expire(_ context.Context, key string, expiration time.Duration) *redis.BoolCmd {
	return redis.NewBoolResult(true, nil)
}

func (r *testRedis) Eval(_ context.Context, script string, keys []string, args ...interface{}) *redis.Cmd {
	return redis.NewCmdResult(nil, errors.New("eval not used"))
}

// --- TestD15 / G07 acceptance ---

func TestD15(t *testing.T) {
	t.Run("G07", testG07AlertStateMachine)
}

// testG07AlertStateMachine is cases.tsv:107 / 15-ops.md:109: create an
// http_error rule threshold=1, for_minutes=0, channel=notify → inject one 500
// → alert:evaluate → alert_event status=triggered → ack → acknowledged.
//
// threshold=1 with a single error requires the gte comparator (1 >= 1); the
// v11 AlertEvaluateCommandTest trigger fixtures use gte the same way.
func testG07AlertStateMachine(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	cfg := mapConfig{monitor: map[string]string{"notify_user_ids": "1"}}
	ruleSvc := NewRuleService(store, cfg)

	rule, err := ruleSvc.Create(ctx, body(t, `{
		"name": "http-error-alert",
		"metric": "http_error",
		"comparator": "gte",
		"threshold": 1,
		"for_minutes": 0,
		"channels": ["notify"]
	}`))
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
	if rule.Metric != metrics.MetricHTTPError || rule.ForMinutes != 0 || rule.Threshold != 1 {
		t.Fatalf("rule = %+v, want metric=http_error for_minutes=0 threshold=1", rule)
	}

	// Inject one 500 through the real MetricsService (count bucket for the
	// untagged http_error metric).
	rdb := newTestRedis()
	ms := metrics.NewMetricsService(rdb, metrics.WithClock(fixedClock()))
	ms.IncrementCounter(metrics.MetricHTTPError, "", 1)

	eval := NewEvaluateService(store, ms, nil, WithClock(fixedClock()))
	stat := eval.EvaluateAll(ctx, SourceMetric)
	if stat.Evaluated != 1 || stat.Triggered != 1 {
		t.Fatalf("stat = %+v, want evaluated=1 triggered=1", stat)
	}

	events := store.Events()
	if len(events) != 1 {
		t.Fatalf("alert_event rows = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.AlertRuleID != rule.ID {
		t.Fatalf("event.alert_rule_id = %d, want %d", ev.AlertRuleID, rule.ID)
	}
	if ev.Status != StatusTriggered {
		t.Fatalf("event.status = %q, want triggered", ev.Status)
	}
	if ev.Value != 1 {
		t.Fatalf("event.value = %v, want 1", ev.Value)
	}

	// Ack.
	acked, err := NewEventService(store).Acknowledge(ctx, ev.ID)
	if err != nil {
		t.Fatalf("ack: %v", err)
	}
	if acked.Status != StatusAcknowledged {
		t.Fatalf("acked status = %q, want acknowledged", acked.Status)
	}
	// The event stays active (end_ts == 0) so it can still recover.
	if acked.EndTs != 0 {
		t.Fatalf("acked end_ts = %d, want 0 (still active)", acked.EndTs)
	}
}

// --- validation negatives (422 contract) ---

func TestAlertRuleValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  ConfigSource
		body string
	}{
		{"unknown key", mapConfig{}, `{"name":"a","metric":"http_error","bogus":1}`},
		{"null value", mapConfig{}, `{"name":"a","metric":"http_error","threshold":null}`},
		{"missing required name", mapConfig{}, `{"metric":"http_error"}`},
		{"missing required metric", mapConfig{}, `{"name":"a"}`},
		{"empty name", mapConfig{}, `{"name":"  ","metric":"http_error"}`},
		{"excluded http_slow", mapConfig{}, `{"name":"a","metric":"http_slow"}`},
		{"excluded plugin_hook_duration", mapConfig{}, `{"name":"a","metric":"plugin_hook_duration","aggregate":"sum"}`},
		{"excluded gauge", mapConfig{}, `{"name":"a","metric":"host_cpu_percent"}`},
		{"unknown metric", mapConfig{}, `{"name":"a","metric":"not a metric!"}`},
		{"window over max", mapConfig{}, `{"name":"a","metric":"http_error","window_minutes":1441}`},
		{"threshold over max", mapConfig{}, `{"name":"a","metric":"http_error","threshold":100000000000000}`},
		{"invalid comparator", mapConfig{}, `{"name":"a","metric":"http_error","comparator":"eq"}`},
		{"duration metric not sum", mapConfig{}, `{"name":"a","metric":"queue_job_duration","aggregate":"count"}`},
		{"channel credential missing", mapConfig{}, `{"name":"a","metric":"http_error","channels":["webhook"]}`},
		{"non-mail channel target", mapConfig{}, `{"name":"a","metric":"http_error","channels":["notify"],"channel_target":"x@y.z"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			svc := NewRuleService(NewMemoryStore(), c.cfg)
			_, err := svc.Create(ctx, body(t, c.body))
			if err == nil {
				t.Fatalf("Create(%s) succeeded, want 422", c.body)
			}
			if Code(err) != CodeValidationFailed {
				t.Fatalf("Code(%v) = %q, want validation_failed", err, Code(err))
			}
			if !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("errors.Is(%v, ErrValidationFailed) = false", err)
			}
		})
	}
}

func TestAlertRuleValidationChannelCredentialConfigured(t *testing.T) {
	ctx := context.Background()
	svc := NewRuleService(NewMemoryStore(), mapConfig{monitor: map[string]string{"webhook_url": "https://example.invalid/hook"}})
	if _, err := svc.Create(ctx, body(t, `{"name":"a","metric":"http_error","channels":["webhook"]}`)); err != nil {
		t.Fatalf("Create with configured webhook_url failed: %v", err)
	}
}

// --- state machine: pending / recover / silence ---

func TestAlertEvaluatePendingThenTrigger(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	ruleSvc := NewRuleService(store, mapConfig{})
	_, err := ruleSvc.Create(ctx, body(t, `{
		"name":"p","metric":"http_error","comparator":"gte","threshold":1,"for_minutes":2
	}`))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	clk := newVarClock()
	eval := NewEvaluateService(store, stubReader{sum: &metrics.MetricSum{Count: 1}}, nil, WithClock(clk.Now))

	// t0: first hit starts the timer, not yet for_minutes (2m).
	stat := eval.EvaluateAll(ctx, SourceMetric)
	if stat.Evaluated != 1 || stat.Triggered != 0 {
		t.Fatalf("first stat = %+v, want evaluated=1 triggered=0", stat)
	}
	if len(store.Events()) != 0 {
		t.Fatalf("no event yet, got %d", len(store.Events()))
	}

	clk.advance(120)
	stat = eval.EvaluateAll(ctx, SourceMetric)
	if stat.Triggered != 1 {
		t.Fatalf("after 2m stat = %+v, want triggered=1", stat)
	}
	events := store.Events()
	if len(events) != 1 || events[0].Status != StatusTriggered {
		t.Fatalf("events = %+v, want one triggered", events)
	}
}

func TestAlertEvaluateRecover(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	ruleSvc := NewRuleService(store, mapConfig{})
	_, err := ruleSvc.Create(ctx, body(t, `{
		"name":"r","metric":"http_error","comparator":"gte","threshold":1,
		"for_minutes":0,"recover_minutes":3
	}`))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	clk := newVarClock()
	hit := stubReader{sum: &metrics.MetricSum{Count: 1}}
	clear := stubReader{sum: &metrics.MetricSum{Count: 0}}
	eval := NewEvaluateService(store, hit, nil, WithClock(clk.Now))

	if stat := eval.EvaluateAll(ctx, SourceMetric); stat.Triggered != 1 {
		t.Fatalf("trigger stat = %+v", stat)
	}

	// Switch to a clear observation: recover timer starts, not yet 3m.
	eval = NewEvaluateService(store, clear, nil, WithClock(clk.Now))
	stat := eval.EvaluateAll(ctx, SourceMetric)
	if stat.Recovered != 0 {
		t.Fatalf("first clear stat = %+v, want recovered=0", stat)
	}

	clk.advance(180)
	stat = eval.EvaluateAll(ctx, SourceMetric)
	if stat.Recovered != 1 {
		t.Fatalf("after 3m stat = %+v, want recovered=1", stat)
	}
	events := store.Events()
	if len(events) != 1 || events[0].Status != StatusRecovered || events[0].EndTs == 0 {
		t.Fatalf("events = %+v, want one recovered with end_ts>0", events)
	}
}

func TestAlertEvaluateSilenceSuppressesRenotify(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	ruleSvc := NewRuleService(store, mapConfig{monitor: map[string]string{"notify_user_ids": "1"}})
	_, err := ruleSvc.Create(ctx, body(t, `{
		"name":"s","metric":"http_error","comparator":"gte","threshold":1,
		"for_minutes":0,"silence_minutes":30,"channels":["notify"]
	}`))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	clk := newVarClock()
	nt := &recordingNotifier{}
	eval := NewEvaluateService(store, stubReader{sum: &metrics.MetricSum{Count: 1}}, nt, WithClock(clk.Now))

	stat := eval.EvaluateAll(ctx, SourceMetric)
	if stat.Triggered != 1 || stat.Notified != 1 {
		t.Fatalf("trigger stat = %+v, want triggered=1 notified=1", stat)
	}
	if nt.count() != 1 {
		t.Fatalf("notify calls = %d, want 1", nt.count())
	}

	// Still hitting, within 30m silence → suppressed, no second notify (a fresh
	// Stat, so this run counts only its own suppressed re-notify).
	clk.advance(60)
	stat = eval.EvaluateAll(ctx, SourceMetric)
	if stat.Suppressed != 1 || stat.Notified != 0 || stat.Triggered != 0 {
		t.Fatalf("silence stat = %+v, want suppressed=1 notified=0 triggered=0", stat)
	}
	if nt.count() != 1 {
		t.Fatalf("notify calls = %d, want still 1", nt.count())
	}
	if len(store.Events()) != 1 {
		t.Fatalf("event rows = %d, want 1 (updated in place)", len(store.Events()))
	}
}

// --- metrics unavailable / single-rule isolation / exit 0 ---

func TestAlertEvaluateMetricsUnavailableSkips(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	ruleSvc := NewRuleService(store, mapConfig{})
	rule, err := ruleSvc.Create(ctx, body(t, `{"name":"m","metric":"http_error","threshold":0}`))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	eval := NewEvaluateService(store, stubReader{err: metrics.ErrMetricsUnavailable}, nil, WithClock(fixedClock()))
	stat := eval.EvaluateAll(ctx, SourceMetric)
	if stat.Skipped != 1 || stat.Evaluated != 0 || stat.Errored != 0 {
		t.Fatalf("stat = %+v, want skipped=1 evaluated=0 errored=0", stat)
	}
	if len(store.Events()) != 0 {
		t.Fatalf("no event on skip, got %d", len(store.Events()))
	}
	// No state change: last_value stays nil.
	got, _ := store.FindRule(ctx, rule.ID)
	if got.LastValue != nil {
		t.Fatalf("last_value = %v, want nil (skip must not read zero)", *got.LastValue)
	}
}

func TestAlertEvaluateSingleRuleErrorIsolated(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	ruleSvc := NewRuleService(store, mapConfig{})
	good, err := ruleSvc.Create(ctx, body(t, `{"name":"good","metric":"http_error","comparator":"gte","threshold":0,"for_minutes":0}`))
	if err != nil {
		t.Fatalf("create good: %v", err)
	}
	if _, err := ruleSvc.Create(ctx, body(t, `{"name":"bad","metric":"http_request","comparator":"gte","threshold":0,"for_minutes":0}`)); err != nil {
		t.Fatalf("create bad: %v", err)
	}

	// The bad rule's metric read fails with a non-metrics error (errored); the
	// good rule still fires.
	reader := failingReader{bad: metrics.MetricHTTPRequest, good: metrics.MetricHTTPError}
	eval := NewEvaluateService(store, reader, nil, WithClock(fixedClock()))
	stat := eval.EvaluateAll(ctx, SourceMetric)
	if stat.Errored != 1 || stat.Triggered != 1 {
		t.Fatalf("stat = %+v, want errored=1 triggered=1", stat)
	}
	events := store.Events()
	if len(events) != 1 || events[0].AlertRuleID != good.ID {
		t.Fatalf("events = %+v, want only the good rule's event", events)
	}
}

type failingReader struct{ bad, good string }

func (r failingReader) SumRecentMinutes(_ context.Context, metric, tag string, minutes int) (*metrics.MetricSum, error) {
	if metric == r.bad {
		return nil, errors.New("boom")
	}
	return &metrics.MetricSum{Count: 1}, nil
}

// EvaluateAll must never return an error (the command exits 0): even with both
// a skipped and an errored rule, it returns a Stat.
func TestAlertEvaluateNeverErrors(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	ruleSvc := NewRuleService(store, mapConfig{})
	if _, err := ruleSvc.Create(ctx, body(t, `{"name":"a","metric":"http_error","threshold":0}`)); err != nil {
		t.Fatalf("create a: %v", err)
	}
	if _, err := ruleSvc.Create(ctx, body(t, `{"name":"b","metric":"http_request","threshold":0}`)); err != nil {
		t.Fatalf("create b: %v", err)
	}

	eval := NewEvaluateService(store, failingReader{bad: metrics.MetricHTTPRequest, good: metrics.MetricHTTPError}, nil, WithClock(fixedClock()))
	stat := eval.EvaluateAll(ctx, SourceMetric) // returns Stat, no error
	if stat.Errored != 1 {
		t.Fatalf("stat = %+v, want errored=1", stat)
	}
}
