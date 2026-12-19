// Package metricprune implements the D15「运维监控与分析」metric:prune command
// body: the real processor that physically removes over-retention rows from the
// hour-granularity `metric_hour` table and (per issue #605) the minute-
// granularity `metric_minute` table, mirroring v11
// app/common/command/MetricPrune.php and
// app/common/service/metric/MetricPruneService.php.
//
// Core facts reproduced from v11:
//
//   - Only metric_hour and metric_minute are pruned. metric_day is long-lived
//     and is never touched by this command (v11 MetricPruneService class doc).
//   - The retention cutoff is `now - days*86400s`, compared as
//     `bucket_start < threshold` (strictly less than). A row at exactly the
//     cutoff survives.
//   - --days lower bound is 1, NOT 0 (取舍 3/8: 指标聚合保留期下限不可为 0).
//     days=0, negative, or >3650 is an invalid input that must fail closed:
//     a non-nil error (→ non-zero exit code), never a silent no-op. A negative
//     or zero days would otherwise move the cutoff to the present or the future
//     and DELETE almost the whole table.
//   - The hour table retention window is monitor.metric_retain_days (default
//     90); the minute table window is monitor.retain_min_days (default 3,
//     clamped 1..14). An explicit --days flag overrides the hour window and
//     takes priority over the configured value (v11「显式参数优先于配置默认值」).
//   - The whole command is gated by the monitor master switch
//     (monitor.enabled, default true): when disabled it prints "monitor
//     disabled" and exits 0 without reading or deleting any metric row.
//
// The package is self-contained. Persistence is expressed through the Store
// interface (see store.go) so a later GORM adapter plugs the real
// metric_hour/metric_minute tables without editing this package; the command
// layer (command.go) is a real processor that maps a non-nil error to a
// non-zero exit code (fail-closed, never fake success). Tests run against an
// in-memory store and a SQLite double with synthetic values only; no database,
// cache, network or real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the
// scheduler registration (`metric:prune` has no ScheduleRegistry entry yet;
// the command dispatch and the default no-argument invocation from the
// scheduler live in the 16 jobs domain), and the CLI option parsing glue that
// extracts the `--days=N` value from an argv/command string (the command layer
// here accepts the already-extracted option value as `daysFlag`).
package metricprune

import (
	"context"
	"errors"
	"time"
)

// Retention bounds for the hour table (v11 MetricPruneService).
const (
	// DefaultDays is monitor.metric_retain_days's factory default (v11
	// MetricPruneService::DEFAULT_DAYS, also the value the scheduler's
	// no-argument invocation resolves to).
	DefaultDays = 90
	// MinDays is the inclusive lower bound for an explicit --days. 0 is NOT a
	// "do not prune" sentinel — it is an invalid input (取舍 3/8).
	MinDays = 1
	// MaxDays is the inclusive upper bound for an explicit --days.
	MaxDays = 3650
)

// Retention bounds for the minute table (v11 MetricPruneService issue #605).
const (
	// DefaultMinuteDays is monitor.retain_min_days's factory default (v11
	// `?? 3`).
	DefaultMinuteDays = 3
	// MinuteMinDays is the inclusive lower bound for the minute window.
	MinuteMinDays = 1
	// MinuteMaxDays is the inclusive upper bound for the minute window (v10
	// retain_min_days admin clamp).
	MinuteMaxDays = 14
)

// ErrInvalidDays is returned when an hour-table --days is outside
// [MinDays, MaxDays] (0, negative or over-large). The command layer maps a
// non-nil error to a non-zero exit code, so an out-of-range days is a visible
// failure rather than a silent no-op or a destructive full-table sweep.
var ErrInvalidDays = errors.New("metricprune: invalid days")

// ErrInvalidMinuteDays is returned when the minute-table window is outside
// [MinuteMinDays, MinuteMaxDays].
var ErrInvalidMinuteDays = errors.New("metricprune: invalid minute days")

// ErrStoreNotWired is returned when a Pruner's Store is nil. A missing store
// must fail closed (an error), never pretend the prune succeeded.
var ErrStoreNotWired = errors.New("metricprune: store not wired")

// Pruner implements the metric:prune command body (v11 MetricPruneService).
// PruneHour removes over-retention metric_hour rows; PruneMinutes removes
// over-retention metric_minute rows. Both compare `bucket_start < now -
// days*86400s` (strictly less than).
type Pruner struct {
	store Store
	now   func() time.Time // wall clock driving the cutoff (tests override)
}

// New returns a Pruner backed by store. now defaults to time.Now.
func New(store Store) *Pruner {
	return &Pruner{store: store, now: time.Now}
}

// PruneHour deletes metric_hour rows whose bucket_start is strictly older than
// `now - days*86400s`, returning the rows affected. days outside
// [MinDays, MaxDays] returns ErrInvalidDays and deletes nothing (fail-closed:
// a zero or negative days would move the cutoff into the present/future and
// clear almost the whole table).
func (p *Pruner) PruneHour(ctx context.Context, days int) (int64, error) {
	if days < MinDays || days > MaxDays {
		return 0, ErrInvalidDays
	}
	if p.store == nil {
		return 0, ErrStoreNotWired
	}
	threshold := p.now().Add(-time.Duration(days) * 86400 * time.Second)
	return p.store.DeleteHourOlderThan(ctx, threshold)
}

// PruneMinutes deletes metric_minute rows whose bucket_start is strictly older
// than `now - days*86400s`, returning the rows affected. days outside
// [MinuteMinDays, MinuteMaxDays] returns ErrInvalidMinuteDays and deletes
// nothing.
func (p *Pruner) PruneMinutes(ctx context.Context, days int) (int64, error) {
	if days < MinuteMinDays || days > MinuteMaxDays {
		return 0, ErrInvalidMinuteDays
	}
	if p.store == nil {
		return 0, ErrStoreNotWired
	}
	threshold := p.now().Add(-time.Duration(days) * 86400 * time.Second)
	return p.store.DeleteMinuteOlderThan(ctx, threshold)
}
