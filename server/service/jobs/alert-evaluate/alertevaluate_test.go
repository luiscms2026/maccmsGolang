package alertevaluate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/alert"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// stubReader is a MetricReader double. calls records how many times the
// evaluator actually read metrics (used to prove the monitor switch short-
// circuits before any read).
type stubReader struct {
	calls int
	sum   *metrics.MetricSum
	err   error
}

func (r *stubReader) SumRecentMinutes(context.Context, string, string, int) (*metrics.MetricSum, error) {
	r.calls++
	return r.sum, r.err
}

// sendAllNotifier pretends every dispatch succeeded on one channel, so the
// trigger test's stat carries notified=1 (rather than suppressed) and the
// summary is unambiguous.
type sendAllNotifier struct{}

func (sendAllNotifier) Notify(context.Context, alert.AlertEvent, alert.AlertRule, bool, int64) alert.Delivery {
	return alert.Delivery{Sent: []string{"notify"}}
}

// monitorBool is a Monitor double returning a fixed value.
type monitorBool bool

func (m monitorBool) Enabled() bool { return bool(m) }

// newTestRule inserts one enabled metric rule through the real alert.Store, so
// the command path (ListEnabledRules → evaluate → state machine) is exercised
// end to end, not stubbed.
func newTestRule(t *testing.T, ctx context.Context, store alert.Store, threshold float64) {
	t.Helper()
	_, err := store.CreateRule(ctx, &alert.AlertRule{
		Name:       "http-error-alert",
		Metric:     metrics.MetricHTTPError,
		Enabled:    1,
		Source:     alert.SourceMetric,
		Comparator: alert.ComparatorGte,
		Threshold:  threshold,
		ForMinutes: 0,
	})
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
}

// TestRunEvaluatesMetricRules locks the positive path: a configured command
// (monitor on + a real evaluate service) evaluates the enabled metric rules and
// renders the v11 summary with the triggered/notified counters.
func TestRunEvaluatesMetricRules(t *testing.T) {
	ctx := context.Background()
	store := alert.NewMemoryStore()
	newTestRule(t, ctx, store, 1)

	reader := &stubReader{sum: &metrics.MetricSum{Count: 1}}
	eval := alert.NewEvaluateService(store, reader, sendAllNotifier{})
	cmd := New(monitorBool(true), eval)

	out, err := cmd.Run(ctx)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (always exit 0)", err)
	}
	if !strings.Contains(out, "evaluated=1") || !strings.Contains(out, "triggered=1") {
		t.Fatalf("Run output = %q, want evaluated=1 and triggered=1", out)
	}
	if strings.Contains(out, "skipped=1") || strings.Contains(out, "errored=1") {
		t.Fatalf("Run output = %q, must not report skipped/errored for a clean hit", out)
	}

	// The real state machine ran: one triggered event is persisted.
	if evs := store.Events(); len(evs) != 1 || evs[0].Status != alert.StatusTriggered {
		t.Fatalf("events = %+v, want exactly one triggered event", evs)
	}
}

// TestRunMonitorDisabled locks the v11 master-switch contract: monitor.enabled
// off prints `monitor disabled`, evaluates nothing (no metrics read, no rule
// touched, no event), and still exits 0.
func TestRunMonitorDisabled(t *testing.T) {
	ctx := context.Background()
	store := alert.NewMemoryStore()
	newTestRule(t, ctx, store, 1)

	reader := &stubReader{sum: &metrics.MetricSum{Count: 1}}
	eval := alert.NewEvaluateService(store, reader, sendAllNotifier{})
	cmd := New(monitorBool(false), eval)

	out, err := cmd.Run(ctx)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (monitor disabled still exits 0)", err)
	}
	if out != DisabledMessage {
		t.Fatalf("Run output = %q, want %q", out, DisabledMessage)
	}
	if reader.calls != 0 {
		t.Fatalf("metrics reads = %d, want 0 (disabled must not read metrics)", reader.calls)
	}
	if evs := store.Events(); len(evs) != 0 {
		t.Fatalf("events = %+v, want none (disabled must not evaluate)", evs)
	}
}

// TestRunNilDependenciesFailClosed locks the fail-closed wiring contract: a
// missing monitor switch or a missing evaluate service is a non-nil error (a
// visible failure), never a fabricated success summary.
func TestRunNilDependenciesFailClosed(t *testing.T) {
	ctx := context.Background()
	store := alert.NewMemoryStore()
	eval := alert.NewEvaluateService(store, &stubReader{sum: &metrics.MetricSum{}}, sendAllNotifier{})

	if out, err := New(nil, eval).Run(ctx); !errors.Is(err, ErrNotConfigured) || out != "" {
		t.Fatalf("nil monitor: out=%q err=%v, want (\"\", ErrNotConfigured)", out, err)
	}
	if out, err := New(monitorBool(true), nil).Run(ctx); !errors.Is(err, ErrNotConfigured) || out != "" {
		t.Fatalf("nil evaluate: out=%q err=%v, want (\"\", ErrNotConfigured)", out, err)
	}
}

// TestRunMetricsUnavailableSkipped locks the "不伪报成功" negative case: when
// the metric source is down (ErrMetricsUnavailable), the round is skipped — the
// summary honestly reports skipped=1/evaluated=0 and the command still exits 0
// (it does not treat "no data" as a clean evaluation, nor as a hard failure).
func TestRunMetricsUnavailableSkipped(t *testing.T) {
	ctx := context.Background()
	store := alert.NewMemoryStore()
	newTestRule(t, ctx, store, 1)

	reader := &stubReader{err: metrics.ErrMetricsUnavailable}
	eval := alert.NewEvaluateService(store, reader, sendAllNotifier{})
	cmd := New(monitorBool(true), eval)

	out, err := cmd.Run(ctx)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (skipped rules still exit 0)", err)
	}
	if !strings.Contains(out, "skipped=1") || !strings.Contains(out, "evaluated=0") {
		t.Fatalf("Run output = %q, want skipped=1 and evaluated=0 (honest skip, not false success)", out)
	}
	if evs := store.Events(); len(evs) != 0 {
		t.Fatalf("events = %+v, want none (skip must not fire)", evs)
	}
}

// TestSummaryFormat locks the v11 command output rendering verbatim (minus the
// <info> style tags).
func TestSummaryFormat(t *testing.T) {
	got := Summary(alert.Stat{
		Evaluated: 2, Skipped: 1, Errored: 1, Triggered: 1, Recovered: 1, Notified: 1, Suppressed: 0,
	})
	want := "告警评估完成：evaluated=2 skipped=1 errored=1 triggered=1 recovered=1 notified=1 suppressed=0"
	if got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}
