// Package collecthealthcheck implements the D10 `collect:health-check` command
// body: the schedule command that scans the `collect` table for resource
// stations whose health check is due and dispatches one `collect.health_check`
// queue job per due station, mirroring v11
// app/common/command/CollectHealthCheck.php:47.
//
// Core facts reproduced from v11:
//
//   - The command reads `config.collect.health_check_interval_hours` (int,
//     default 1, range 1-168 — see ConfigService.php:773) and computes the
//     threshold `now - interval_hours*3600s`. A collect row is "due" when
//     `checked_at IS NULL` (never checked) or `checked_at < threshold`
//     (stale), selected `ORDER BY checked_at ASC` so never-checked sources
//     come before stale-checked ones.
//   - The command itself never makes an outbound request (plan hard
//     constraint 4): it only dispatches `collect.health_check` jobs; the
//     actual probe happens later in the queue worker. This keeps the
//     synchronous schedule tick from being dragged by N sequential external
//     probes — the same "dispatch only, never execute" shape as
//     collect:dispatch-due / push:dispatch-due.
//   - Frequency (how often this command runs) and interval (how stale a
//     checked_at must be before re-checking) are two independent things: the
//     ScheduleRegistry fires this command hourly_at minute 25, while
//     health_check_interval_hours decides which rows it selects on each run.
//
// The package is self-contained: persistence is expressed through the Store
// interface and the queue delivery through the Enqueuer function type, so a
// GORM adapter (over the existing `collect` table model in
// service/collect/collectstore) and a Valkey adapter can be wired without
// editing this package. Tests run against an in-memory store with synthetic
// values only; no database, cache, network or real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the
// `collect.health_check` queue worker (HealthCheckJob — the actual probe +
// recordCheckResult), the scheduler registration of the command (the
// ScheduleRegistry `collect_health_check` entry, hourly_at minute 25) and the
// command dispatch mapping in scheduleCommandRunner, the resolution of
// health_check_interval_hours from the `collect` config scope (this slice
// takes the resolved hours through the IntervalHours function), and the
// central migration registration of the collect tables.
package collecthealthcheck

import (
	"context"
	"errors"
	"fmt"
)

// Interval bounds for config.collect.health_check_interval_hours, mirroring
// v11 ConfigService (default 1, min 1, max 168). An interval outside this
// range is a visible failure rather than a silent sweep or a silent no-op:
// 0 would re-dispatch every already-checked row and a negative value would
// push the threshold into the future and select nothing.
const (
	MinIntervalHours = 1
	MaxIntervalHours = 168
)

// timeLayout is the v11 datetime shape for checked_at / the threshold
// (date('Y-m-d H:i:s')). The collect.checked_at column is a datetime string
// in this layout, so the threshold is formatted identically and compared
// lexicographically (which is a correct total order for this zero-padded
// layout), matching v11's string/datetime comparison.
const timeLayout = "2006-01-02 15:04:05"

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is. Each corresponds to a
// missing dependency or an invalid input and maps to a non-zero command exit
// (the schedule.run worker records the run as failed), never a silent success.
var (
	// ErrConfigUnavailable is returned when the interval config provider is
	// not wired (nil). Without the interval the command cannot compute the
	// threshold, so it must fail closed rather than guess a default.
	ErrConfigUnavailable = errors.New("collect:health-check: interval config provider not wired")

	// ErrStoreUnavailable is returned when the Store is not wired (nil). A
	// missing store means the due selection cannot run.
	ErrStoreUnavailable = errors.New("collect:health-check: store not wired")

	// ErrEnqueueUnavailable is returned when the Enqueuer is not wired (nil)
	// and at least one due station needs dispatching. A missing enqueuer means
	// the dispatched jobs would never run, so the command must not report
	// success.
	ErrEnqueueUnavailable = errors.New("collect:health-check: enqueuer not wired")

	// ErrInvalidInterval is returned when the resolved interval hours is
	// outside [MinIntervalHours, MaxIntervalHours].
	ErrInvalidInterval = errors.New("collect:health-check: invalid interval hours")
)

// Store is the persistence boundary for the command: it reads the due
// resource-station ids from the `collect` table. A GORM adapter implements it
// in production (the `collect` table is already modeled in
// service/collect/collectstore); MemoryStore backs tests and local dev.
type Store interface {
	// DueIDs returns the ids of collect rows whose checked_at is NULL or
	// strictly older than threshold (a timeLayout datetime string), ordered by
	// checked_at ascending with NULLs first — never-checked sources are
	// selected before stale-checked ones (v11 ORDER BY checked_at ASC, where
	// MySQL places NULL first).
	DueIDs(ctx context.Context, threshold string) ([]int64, error)
}

// Enqueuer pushes one `collect.health_check` queue job for a due resource
// station. The production adapter RPUSHes `{"collect_id": id}` onto the
// `collect.health_check` list (v11 Queue::push(HealthCheckJob,
// ['collect_id' => id], 'collect.health_check')). A nil enqueuer makes Run
// fail closed instead of silently succeeding.
type Enqueuer func(ctx context.Context, collectID int64) error

// IntervalHours resolves the effective config.collect.health_check_interval_hours
// value (int, default 1). The production adapter reads the `collect` config
// scope and applies the documented default when the key is absent. A nil
// provider makes Run fail closed.
type IntervalHours func(ctx context.Context) (int, error)

// Result summarizes one successful command pass. Dispatched is the number of
// collect.health_check jobs pushed; it equals the number of due rows selected.
type Result struct {
	Dispatched    int
	IntervalHours int
}

// Summary renders the pass as the v11 command output line
// (CollectHealthCheck.php: "已投递 %d 个到期未检测的资源站健康检测任务（间隔 %d
// 小时）"), which the schedule.run worker records verbatim into run.output.
func (r Result) Summary() string {
	return fmt.Sprintf("已投递 %d 个到期未检测的资源站健康检测任务（间隔 %d 小时）", r.Dispatched, r.IntervalHours)
}
