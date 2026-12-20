// Package metricflushminute implements the D15 command body for
// `metric:flush-minute` (v11 app/common/command/MetricFlushMinute.php +
// MetricRollupService::flushRecentMinutes/persistMinutes). It reads the most
// recent already-ended Valkey minute buckets (written by the metrics package)
// and persists them into the pre-aggregated metric_minute table, so
// GET /admin/metrics/timeseries (metricquery) can serve minute-granularity
// data without computing it in the request path.
//
// Command contract (v11 MetricFlushMinute::execute):
//
//   - monitor.enabled == false → output "monitor disabled", exit 0, no read and
//     no write (the switch is the integrator's config wiring, injected here as
//     MonitorSwitch; nil means enabled).
//   - Valkey unavailable → error, exit 1 (fail-closed: a read failure is never
//     reported as a successful empty flush).
//   - metric_minute write failure → error, exit 1 (fail-closed).
//   - success → "已写入指标分钟粒度：minutes=%d rows=%d", exit 0.
//
// Idempotency and correctness notes (v11 persistMinutes):
//
//   - Only the last DefaultLookback already-ended minute buckets are flushed
//     (current − lookback .. current − 1, the still-filling current minute is
//     excluded). A flushed minute is rewritten in place (delete-then-upsert),
//     so the command may be re-run for the same minute without duplicating.
//   - A minute bucket that reads empty is skipped — it never deletes rows
//     already persisted for that minute. The Valkey bucket only lives 2 hours,
//     so an expired bucket reads empty; deleting would erase previously
//     flushed data (v11 keeps rows for truly-idle minutes absent anyway).
//
// The schedule registry entry (key metric_flush_minute, command
// "metric:flush-minute", every_cycle) and the scheduleCommandRunner dispatch are
// the integrator's serial wiring; this package only supplies the command body.
package metricflushminute

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
)

// DefaultLookback is the number of already-ended minute buckets flushed per pass
// (v11 MetricFlushMinute → flushRecentMinutes default 5).
const DefaultLookback = 5

// DisabledMessage is the command output when monitor.enabled is off (v11
// MonitorSwitch::DISABLED_MESSAGE).
const DisabledMessage = "monitor disabled"

// Result reports one flush pass (v11 flushRecentMinutes return shape
// {minutes, rows}).
type Result struct {
	// Minutes is the number of non-empty minute buckets persisted this pass.
	Minutes int
	// Rows is the number of (metric, tag) rows written across those buckets.
	Rows int
}

// MonitorSwitch reports whether monitoring is enabled (v11
// app/common/service/monitor/MonitorSwitch: config.monitor.enabled, default
// true). The integrator wires the config-backed implementation; nil means
// enabled.
type MonitorSwitch interface {
	Enabled() bool
}

// Service is the metric:flush-minute command body.
type Service struct {
	buckets  BucketReader
	store    Store
	monitor  MonitorSwitch
	now      func() time.Time
	lookback int
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (tests freeze it to make minute-window
// assertions deterministic).
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithMonitor sets the monitor switch; nil leaves it enabled.
func WithMonitor(m MonitorSwitch) Option {
	return func(s *Service) { s.monitor = m }
}

// WithLookback overrides the number of ended minutes to flush.
func WithLookback(n int) Option {
	return func(s *Service) { s.lookback = n }
}

// New builds a Service over buckets (the Valkey minute-bucket reader) and store
// (the metric_minute writer). Both must be non-nil; a nil dependency is
// fail-closed at Run/FlushRecentMinutes time, never a panic.
func New(buckets BucketReader, store Store, opts ...Option) *Service {
	s := &Service{
		buckets:  buckets,
		store:    store,
		now:      time.Now,
		lookback: DefaultLookback,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Run performs one command pass and returns the command output (v11
// MetricFlushMinute::execute). It returns DisabledMessage with a nil error when
// monitoring is off (exit 0, no read/write); any Valkey or store failure is
// returned as an error (exit 1, fail-closed); success returns the minutes/rows
// summary line.
func (s *Service) Run(ctx context.Context) (string, error) {
	if !s.monitorEnabled() {
		return DisabledMessage, nil
	}
	res, err := s.FlushRecentMinutes(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已写入指标分钟粒度：minutes=%d rows=%d", res.Minutes, res.Rows), nil
}

// FlushRecentMinutes flushes the most recent already-ended minute buckets
// (v11 flushRecentMinutes with the configured lookback). lookback is clamped to
// a minimum of 1 so the window is always [current−lookback, current−1] and
// never includes the still-filling current minute.
func (s *Service) FlushRecentMinutes(ctx context.Context) (Result, error) {
	if s.buckets == nil || s.store == nil {
		return Result{}, fmt.Errorf("%w: nil bucket reader or store (not wired)", ErrStoreUnavailable)
	}
	current := metrics.MinuteEpoch(s.now())
	lookback := s.lookback
	if lookback < 1 {
		lookback = 1
	}
	return s.persistMinutes(ctx, current-int64(lookback), current-1)
}

// persistMinutes writes the minute buckets in [fromMinute, toMinute] (inclusive,
// minute epochs) into metric_minute (v11 persistMinutes). A bucket that reads
// empty is skipped without deleting existing rows; a Valkey read failure aborts
// the whole pass (fail-closed) rather than silently producing a partial flush
// that looks like a success.
func (s *Service) persistMinutes(ctx context.Context, fromMinute, toMinute int64) (Result, error) {
	var res Result
	for minute := fromMinute; minute <= toMinute; minute++ {
		raw, err := s.buckets.ReadMinute(ctx, minute)
		if err != nil {
			return Result{}, err
		}
		bucket := parseMinuteBucket(raw)
		if len(bucket) == 0 {
			continue
		}
		bucketStart := bucketStartOf(minute)
		rows := buildRows(bucket, bucketStart)
		if err := s.store.ReplaceBucket(ctx, bucketStart, rows); err != nil {
			return Result{}, err
		}
		res.Minutes++
		res.Rows += len(rows)
	}
	return res, nil
}

func (s *Service) monitorEnabled() bool {
	return s.monitor == nil || s.monitor.Enabled()
}

// bucketStartOf renders a minute epoch as the v11 metric_minute.bucket_start
// text ("Y-m-d H:i:s" with seconds 00) in server-local time, matching PHP
// date('Y-m-d H:i:00', $minute * 60).
func bucketStartOf(minuteEpoch int64) string {
	return time.Unix(minuteEpoch*60, 0).In(time.Local).Format("2006-01-02 15:04:05")
}

// buildRows converts parsed minute-bucket groups into metric_minute rows,
// ordered by (metric, tag) for deterministic output. It splits the group key on
// the first `|` (v11 explode($groupKey, '|', 2)); tag never contains `|` because
// a field with more than two pipes is rejected by parseMinuteBucket.
func buildRows(bucket map[string]bucketValue, bucketStart string) []MinuteRow {
	rows := make([]MinuteRow, 0, len(bucket))
	for gk, bv := range bucket {
		metric, tag, _ := strings.Cut(gk, "|")
		rows = append(rows, MinuteRow{
			Metric:      metric,
			Tag:         tag,
			BucketStart: bucketStart,
			EventCount:  int64(bv.Count),
			SumValue:    bv.Sum,
			MaxValue:    bv.Max,
			MinValue:    bv.Min,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Metric != rows[j].Metric {
			return rows[i].Metric < rows[j].Metric
		}
		return rows[i].Tag < rows[j].Tag
	})
	return rows
}
