package alert

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
	"go.uber.org/zap"
)

// MetricReader is the read contract the evaluator depends on. *metrics.
// MetricsService satisfies it (SumRecentMinutes).
type MetricReader interface {
	SumRecentMinutes(ctx context.Context, metric, tag string, minutes int) (*metrics.MetricSum, error)
}

// Delivery is the per-notify dispatch result (v11 AlertDispatcher::notify).
type Delivery struct {
	Sent    []string
	Failed  []string
	Skipped []string
}

// Notifier dispatches a trigger or recover notification for one event+rule.
// The real implementation (channel drivers + storm guard) is a separate slice;
// NopNotifier is the no-op default.
type Notifier interface {
	Notify(ctx context.Context, ev AlertEvent, rule AlertRule, isRecover bool, now int64) Delivery
}

// NopNotifier never dispatches and returns an empty Delivery.
type NopNotifier struct{}

// Notify implements Notifier.
func (NopNotifier) Notify(context.Context, AlertEvent, AlertRule, bool, int64) Delivery {
	return Delivery{}
}

// Stat is the per-run counter set (v11 AlertStat). EvaluateAll returns it and
// never an error, so the alert:evaluate command exits 0 regardless of skipped
// or errored rules.
type Stat struct {
	Evaluated  int
	Skipped    int
	Errored    int
	Triggered  int
	Recovered  int
	Notified   int
	Suppressed int
}

// evalResult is one rule's evaluation outcome.
type evalResult struct {
	Hit      bool
	Value    float64
	Baseline float64
	Summary  string
}

// AlertEvaluateService is the v11 AlertEvaluateService metric-rule state
// machine: pending (continuously satisfying for_minutes) → triggered (fire the
// event, re-notify only outside silence_minutes) → recovered (not satisfying
// for recover_minutes). It reads via MetricReader.SumRecentMinutes; a
// metrics.ErrMetricsUnavailable skips the round, and one broken rule never
// affects the others.
type AlertEvaluateService struct {
	store    Store
	reader   MetricReader
	notifier Notifier
	log      *zap.Logger
	now      func() time.Time
}

// EvaluateOption configures an AlertEvaluateService.
type EvaluateOption func(*AlertEvaluateService)

// WithClock overrides the time source (tests; the command uses the default
// wall clock).
func WithClock(now func() time.Time) EvaluateOption {
	return func(s *AlertEvaluateService) { s.now = now }
}

// WithLogger overrides the failure logger (default zap.NewNop).
func WithLogger(log *zap.Logger) EvaluateOption {
	return func(s *AlertEvaluateService) { s.log = log }
}

// NewEvaluateService builds an AlertEvaluateService. A nil notifier is
// replaced with NopNotifier.
func NewEvaluateService(store Store, reader MetricReader, notifier Notifier, opts ...EvaluateOption) *AlertEvaluateService {
	if notifier == nil {
		notifier = NopNotifier{}
	}
	s := &AlertEvaluateService{
		store:    store,
		reader:   reader,
		notifier: notifier,
		log:      zap.NewNop(),
		now:      time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// EvaluateAll evaluates every enabled rule of source (default "metric"). It
// returns a Stat and never an error — a skipped (sample insufficient / Valkey
// unavailable) or errored rule only affects its own counters, so the caller
// (alert:evaluate) always exits 0.
func (s *AlertEvaluateService) EvaluateAll(ctx context.Context, source string) Stat {
	if source != SourceAnalytics {
		source = SourceMetric
	}
	now := s.now().Unix()

	stat := Stat{}
	rules, err := s.store.ListEnabledRules(ctx, source)
	if err != nil {
		s.logError("alert:evaluate list rules failed", err)
		return stat
	}
	for _, rule := range rules {
		if err := s.processOne(ctx, rule, now, &stat); err != nil {
			stat.Errored++
			s.logError(fmt.Sprintf("alert:evaluate rule id=%d (%s) failed, skipped", rule.ID, rule.Name), err)
		}
	}
	return stat
}

// processOne evaluates one rule and applies the hit/clear branch. A nil
// (sample-insufficient / unavailable) evaluation increments skipped, not
// errored.
func (s *AlertEvaluateService) processOne(ctx context.Context, rule AlertRule, now int64, stat *Stat) error {
	res, skip, err := s.evaluate(ctx, rule, now)
	if err != nil {
		return err
	}
	if skip {
		stat.Skipped++
		return nil
	}
	stat.Evaluated++
	if err := s.store.UpdateRuleMetrics(ctx, rule.ID, res.Value, formatDateTime(now)); err != nil {
		return err
	}
	if res.Hit {
		return s.handleHit(ctx, rule, res, now, stat)
	}
	return s.handleClear(ctx, rule, now, stat)
}

// evaluate returns the rule's observation. skip=true means "no data this
// round" (never "read zero"); err is a real failure (counted errored).
func (s *AlertEvaluateService) evaluate(ctx context.Context, rule AlertRule, now int64) (*evalResult, bool, error) {
	if rule.Source != SourceMetric {
		// The analytics detector (AlertAnalyticsAnomaly) is a separate slice.
		return nil, true, nil
	}
	window := rule.WindowMinutes
	if window < 1 {
		window = 1
	}
	sum, err := s.reader.SumRecentMinutes(ctx, rule.Metric, rule.Tag, window)
	if err != nil {
		if errors.Is(err, metrics.ErrMetricsUnavailable) {
			s.logError(fmt.Sprintf("alert:evaluate skip rule id=%d (%s): metrics read failed (Valkey unavailable), no state change this round", rule.ID, rule.Name), err)
			return nil, true, nil
		}
		return nil, false, err
	}
	var value float64
	if rule.Aggregate == "sum" {
		value = sum.Sum
	} else {
		value = float64(sum.Count)
	}
	hit := comparatorSatisfied(rule.Comparator, value, rule.Threshold)
	return &evalResult{
		Hit:      hit,
		Value:    value,
		Baseline: 0,
		Summary:  fmt.Sprintf("%s(%s, %dm) = %s", rule.Aggregate, metricKey(rule.Metric, rule.Tag), window, formatMetricValue(value)),
	}, false, nil
}

// handleHit mirrors v11 handleHit: advance the "continuously satisfying"
// timer (restarting on a sequence break), then fire once for_minutes elapsed.
func (s *AlertEvaluateService) handleHit(ctx context.Context, rule AlertRule, res *evalResult, now int64, stat *Stat) error {
	if rule.Source != SourceMetric {
		return nil
	}
	since := rule.PendingSince
	if since == 0 || now-rule.PendingLastHit > SequenceBreakSec {
		since = now
	}
	if err := s.store.UpdateRulePending(ctx, rule.ID, since, now); err != nil {
		return err
	}
	if now-since < int64(rule.ForMinutes)*60 {
		return nil
	}
	if err := s.store.UpdateRuleRecoverSince(ctx, rule.ID, 0); err != nil {
		return err
	}
	return s.fire(ctx, rule, res, since, now, stat)
}

// handleClear mirrors v11 handleClear: reset the pending timer, then recover
// the active event once recover_minutes of non-satisfaction have elapsed.
func (s *AlertEvaluateService) handleClear(ctx context.Context, rule AlertRule, now int64, stat *Stat) error {
	if err := s.store.UpdateRulePending(ctx, rule.ID, 0, 0); err != nil {
		return err
	}
	active, err := s.store.FindActiveEvent(ctx, rule.ID)
	if err != nil {
		return err
	}
	if active == nil {
		return nil
	}
	since := rule.RecoverSince
	if since == 0 {
		since = now
		if err := s.store.UpdateRuleRecoverSince(ctx, rule.ID, now); err != nil {
			return err
		}
	}
	if now-since < int64(rule.RecoverMinutes)*60 {
		return nil
	}
	if err := s.store.UpdateEventStatus(ctx, active.ID, StatusRecovered, now); err != nil {
		return err
	}
	if err := s.store.UpdateRuleRecoverSince(ctx, rule.ID, 0); err != nil {
		return err
	}
	stat.Recovered++

	active.EndTs = now
	delivery := s.notifier.Notify(ctx, *active, rule, true, now)
	if len(delivery.Sent) > 0 {
		stat.Notified++
	}
	return s.store.RecordDelivery(ctx, active.ID, now, resultText(delivery), false)
}

// fire mirrors v11 fire: open (or refresh) the active event, then dispatch the
// notification unless the silence window still covers the last notify.
func (s *AlertEvaluateService) fire(ctx context.Context, rule AlertRule, res *evalResult, since, now int64, stat *Stat) error {
	summary := truncateRunes(res.Summary, 500)
	event, created, err := s.store.FireEvent(ctx, rule, since, now, res.Value, res.Baseline, rule.Threshold, summary)
	if err != nil {
		return err
	}
	if created {
		stat.Triggered++
	} else {
		silenceSec := int64(rule.SilenceMinutes) * 60
		if silenceSec > 0 && event.NotifyTs > 0 && now-event.NotifyTs < silenceSec {
			stat.Suppressed++
			return nil
		}
	}

	delivery := s.notifier.Notify(ctx, *event, rule, false, now)
	sent := len(delivery.Sent) > 0
	if sent {
		stat.Notified++
	} else {
		stat.Suppressed++
	}
	return s.store.RecordDelivery(ctx, event.ID, now, resultText(delivery), sent)
}

func (s *AlertEvaluateService) logError(msg string, err error) {
	if s.log == nil {
		return
	}
	s.log.Error(msg, zap.Error(err))
}

// resultText mirrors AlertDispatcher::resultText: "sent:a/b | failed:c: reason
// | skipped:reason", truncated to 500 runes.
func resultText(d Delivery) string {
	var parts []string
	if len(d.Sent) > 0 {
		parts = append(parts, "sent:"+strings.Join(d.Sent, "/"))
	}
	if len(d.Failed) > 0 {
		parts = append(parts, "failed:"+strings.Join(d.Failed, "/"))
	}
	if len(d.Skipped) > 0 {
		parts = append(parts, "skipped:"+strings.Join(d.Skipped, "/"))
	}
	return truncateRunes(strings.Join(parts, " | "), 500)
}
