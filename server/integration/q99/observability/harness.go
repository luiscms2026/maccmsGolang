package observability

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/engine"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/alert"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedNow is the synthetic wall time every clock in this package starts from.
var fixedNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

// errSyntheticUpstreamTimeout is the controlled "synthetic upstream timeout"
// error injected into the MetricReader / rate limiter / backlog probe. It is
// deliberately NOT metrics.ErrMetricsUnavailable, so the branch stays distinct
// from the "Valkey down" failure integration/ops/d15 already covers.
var errSyntheticUpstreamTimeout = errors.New("observability: synthetic upstream timeout")

// errObjectUnreadable is the controlled "object unreadable" error injected into
// the annex/backup object stores.
var errObjectUnreadable = errors.New("observability: synthetic object unreadable")

// fakeClock is a mutex-protected controllable clock, shared by the alert
// evaluator (via alert.WithClock) so the pending→triggered→recovered state
// machine can be driven deterministically without wall-clock sleeps.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{now: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// metricReader is the in-memory MetricReader standing in for the real metric
// source (Valkey minute buckets read via metrics.MetricsService.SumRecentMinutes).
// It is the synthetic "upstream" the alert evaluator reads from, and the single
// place the three faults are observed into (the test-side stand-in for the
// production metrics.MetricsService.IncrementCounter wiring that the task keeps
// out of scope).
type metricReader struct {
	mu     sync.Mutex
	counts map[string]int // "metric|tag" → count
	err    error          // when non-nil, SumRecentMinutes fails with err
}

func newMetricReader() *metricReader { return &metricReader{counts: map[string]int{}} }

// SumRecentMinutes implements alert.MetricReader. It returns the observed count
// for the exact metric+tag pair (tag "" == untagged, the same collapsing the
// real service performs), or the injected error when one is set.
func (r *metricReader) SumRecentMinutes(_ context.Context, metric, tag string, _ int) (*metrics.MetricSum, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	return &metrics.MetricSum{Count: r.counts[metric+"|"+tag]}, nil
}

func (r *metricReader) increment(metric, tag string, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.counts[metric+"|"+tag] += n
}

func (r *metricReader) reset(metric, tag string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.counts, metric+"|"+tag)
}

func (r *metricReader) setErr(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

func (r *metricReader) clearErr() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = nil
}

// notifCall is one recorded Notify dispatch.
type notifCall struct {
	ruleID    uint64
	isRecover bool
}

// recordingNotifier is the in-memory Notifier standing in for the real alert
// channel dispatcher. It records every dispatch and can be told to fail (return
// Delivery.Failed) to prove a notification failure never swallows the
// evaluation's main path.
type recordingNotifier struct {
	mu    sync.Mutex
	calls []notifCall
	fail  bool
}

func (n *recordingNotifier) Notify(_ context.Context, _ alert.AlertEvent, rule alert.AlertRule, isRecover bool, _ int64) alert.Delivery {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, notifCall{ruleID: rule.ID, isRecover: isRecover})
	if n.fail {
		return alert.Delivery{Failed: []string{"notify"}}
	}
	return alert.Delivery{Sent: []string{"notify"}}
}

func (n *recordingNotifier) setFail(v bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.fail = v
}

func (n *recordingNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.calls)
}

func (n *recordingNotifier) triggerCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := 0
	for _, call := range n.calls {
		if !call.isRecover {
			c++
		}
	}
	return c
}

func (n *recordingNotifier) recoverCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := 0
	for _, call := range n.calls {
		if call.isRecover {
			c++
		}
	}
	return c
}

// memoryEngineRepo implements engine.Repository in memory, reproducing the
// engine package's own synthetic repository semantics: an atomic per-key single
// active slot (Insert → ErrTaskAlreadyActive), guarded conditional Transitions,
// and the overdue sweep that surfaces stuck running runs as visible failures.
// It is the synthetic persistence boundary for the worker-interruption fault.
type memoryEngineRepo struct {
	mu   sync.Mutex
	seq  int64
	runs map[int64]engine.Run
}

func newMemoryEngineRepo() *memoryEngineRepo { return &memoryEngineRepo{runs: map[int64]engine.Run{}} }

func (r *memoryEngineRepo) Insert(_ context.Context, key string, actor uint, status engine.Status, now time.Time) (engine.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.runs {
		if run.Key == key && run.Status.Active() {
			return engine.Run{}, engine.ErrTaskAlreadyActive
		}
	}
	r.seq++
	run := engine.Run{ID: r.seq, Key: key, Status: status, Actor: actor}
	if status == engine.Running {
		run.StartedAt = now
	}
	r.runs[r.seq] = run
	return run, nil
}

func (r *memoryEngineRepo) Transition(_ context.Context, runID int64, from, to engine.Status, now time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[runID]
	if !ok || run.Status != from {
		return false, nil
	}
	run.Status = to
	if from == engine.Queued && to == engine.Running {
		run.StartedAt = now
	}
	if to == engine.Done || to == engine.Failed {
		run.FinishedAt = now
	}
	r.runs[runID] = run
	return true, nil
}

func (r *memoryEngineRepo) RecoverOverdue(_ context.Context, key string, deadline, now time.Time) ([]engine.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []engine.Run
	for id, run := range r.runs {
		if run.Key == key && run.Status == engine.Running && !run.StartedAt.After(deadline) {
			run.Status = engine.Failed
			run.FinishedAt = now
			r.runs[id] = run
			out = append(out, run)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *memoryEngineRepo) Get(_ context.Context, runID int64) (engine.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[runID]
	if !ok {
		return engine.Run{}, engine.ErrRunNotFound
	}
	return run, nil
}

func (r *memoryEngineRepo) ListByKey(_ context.Context, key string) ([]engine.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []engine.Run
	for _, run := range r.runs {
		if run.Key == key {
			out = append(out, run)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// alertHarness wires the alert evaluator over the synthetic MetricReader +
// recordingNotifier + alert.MemoryStore, seeding exactly one enabled metric
// rule. It is the shared "whole-site observability" harness each fault test
// drives through trigger → recover → converge.
type alertHarness struct {
	clock    *fakeClock
	store    *alert.MemoryStore
	reader   *metricReader
	notifier *recordingNotifier
	eval     *alert.AlertEvaluateService
	rule     alert.AlertRule
}

func newAlertHarness(t *testing.T, metric string, threshold float64) *alertHarness {
	t.Helper()
	clock := newFakeClock(fixedNow)
	store := alert.NewMemoryStore()
	reader := newMetricReader()
	notifier := &recordingNotifier{}

	rule := alert.AlertRule{
		Name:           "synthetic-observability-" + metric,
		Enabled:        1,
		Source:         alert.SourceMetric,
		Metric:         metric,
		Tag:            "",
		Aggregate:      "count",
		WindowMinutes:  5,
		Comparator:     alert.ComparatorGte,
		Threshold:      threshold,
		ForMinutes:     0, // fire on the first satisfying observation
		Severity:       2,
		SilenceMinutes: 30, // suppress re-notify within the silence window
		RecoverMinutes: 1,  // recover one minute after the last hit
		Channels:       "",
		ChannelTarget:  "",
		DetectMode:     "threshold",
		DetectParam:    "",
	}
	id, err := store.CreateRule(context.Background(), &rule)
	if err != nil {
		t.Fatalf("seed alert rule: %v", err)
	}
	stored, err := store.FindRule(context.Background(), id)
	if err != nil {
		t.Fatalf("find seeded alert rule: %v", err)
	}

	eval := alert.NewEvaluateService(store, reader, notifier, alert.WithClock(clock.Now))
	return &alertHarness{
		clock:    clock,
		store:    store,
		reader:   reader,
		notifier: notifier,
		eval:     eval,
		rule:     *stored,
	}
}

// assertTriggerOnceAndConverge drives the shared positive invariant: with the
// metric already above threshold (fault observed), the first evaluation fires
// exactly once, a second evaluation inside the silence window is suppressed
// (no duplicate notify), then the fault clears and — after recover_minutes — a
// later evaluation runs handleClear and recovers, and a final evaluation
// converges with no new event / notification / side effect.
func (h *alertHarness) assertTriggerOnceAndConverge(t *testing.T) {
	t.Helper()
	ctx := context.Background()

	// Fault observed → first evaluation fires exactly once.
	stat := h.eval.EvaluateAll(ctx, alert.SourceMetric)
	if stat.Triggered != 1 {
		t.Fatalf("first evaluation Triggered = %d, want 1 (Stat=%+v)", stat.Triggered, stat)
	}
	if stat.Notified != 1 {
		t.Fatalf("first evaluation Notified = %d, want 1 (Stat=%+v)", stat.Notified, stat)
	}

	// Second evaluation, still in fault, inside silence_minutes → suppressed,
	// no duplicate notification, no new event.
	stat2 := h.eval.EvaluateAll(ctx, alert.SourceMetric)
	if stat2.Triggered != 0 || stat2.Notified != 0 || stat2.Suppressed != 1 {
		t.Fatalf("second evaluation Stat = %+v, want Triggered=0 Notified=0 Suppressed=1", stat2)
	}

	// Fault clears → first clear evaluation opens the recover window (no
	// recovery yet); advance past recover_minutes → handleClear recovers.
	h.reader.reset(h.rule.Metric, h.rule.Tag)
	h.eval.EvaluateAll(ctx, alert.SourceMetric)
	h.clock.advance(time.Duration(h.rule.RecoverMinutes)*time.Minute + time.Second)
	statR := h.eval.EvaluateAll(ctx, alert.SourceMetric)
	if statR.Recovered != 1 {
		t.Fatalf("recover evaluation Recovered = %d, want 1 (Stat=%+v)", statR.Recovered, statR)
	}

	// Converged: a further evaluation changes nothing.
	statC := h.eval.EvaluateAll(ctx, alert.SourceMetric)
	if statC.Triggered != 0 || statC.Recovered != 0 || statC.Notified != 0 {
		t.Fatalf("converged evaluation Stat = %+v, want Triggered=0 Recovered=0 Notified=0", statC)
	}

	// Exactly one alert_event row, recovered, notify_cnt==1 (only the trigger
	// advanced it; the recover delivery does not).
	events := h.store.Events()
	if len(events) != 1 {
		t.Fatalf("alert_event rows = %d, want exactly 1", len(events))
	}
	ev := events[0]
	if ev.Status != alert.StatusRecovered {
		t.Fatalf("event status = %q, want recovered", ev.Status)
	}
	if ev.NotifyCnt != 1 {
		t.Fatalf("event notify_cnt = %d, want 1 (no duplicate alert count)", ev.NotifyCnt)
	}

	// Notifier saw exactly one trigger + one recover, nothing else.
	if h.notifier.triggerCount() != 1 {
		t.Fatalf("trigger notifications = %d, want 1", h.notifier.triggerCount())
	}
	if h.notifier.recoverCount() != 1 {
		t.Fatalf("recover notifications = %d, want 1", h.notifier.recoverCount())
	}
	if h.notifier.count() != 2 {
		t.Fatalf("total notifications = %d, want 2", h.notifier.count())
	}
}

// openSQLite opens an isolated synthetic SQLite instance (temp file), mirroring
// the recovery slice's SQLite setup: `_txlock=immediate` takes the write lock at
// BEGIN and busy_timeout makes concurrent transactions wait rather than fail.
func openSQLite(t *testing.T, name string) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), name+".db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}
