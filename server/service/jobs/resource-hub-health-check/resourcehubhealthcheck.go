// Package resourcehubhealthcheck implements the D10 `resource-hub:health-check`
// command body: the schedule command that dispatches exactly one
// `collect.health_check` queue dispatch job (empty params), mirroring v11
// app/common/command/ResourceHubHealthCheck.php:35.
//
// Core facts reproduced from v11:
//
//   - The command itself never makes an outbound request (plan hard
//     constraint 5). It only does a single queue push — the worker, when it
//     consumes that dispatch job, reads the cloud catalog with the normal
//     cache semantics (cache valid → cache, expired/empty → outbound fetch,
//     failure → backup), merges the ext_provider custom sites, filters the
//     sites whose health check is due, and dispatches one CheckJob per due
//     site. All of that catalogue/due/check work happens in the worker, not in
//     this command, so the synchronous `schedule:tick` loop is never dragged
//     by sequential external probes — the same "dispatch only, never execute"
//     shape as collect:dispatch-due / push:dispatch-due / collect:health-check.
//
//     The two-stage dispatch exists because the first v11 revision let the
//     command itself read `fetchSitesFromCacheOnly()` (cache/backup only), so a
//     fresh install with an empty cache would never detect any cloud site and
//     the "hourly auto-check" would be a silent no-op. The fix moves the
//     catalogue fetch into the worker's async execution; the command keeps only
//     the single `Queue::push(DispatchJob, [], 'collect.health_check')`.
//
//   - The command shares the `collect.health_check` queue with the
//     `collect:health-check` command (HealthCheckJob, probe collect_id) and the
//     CheckJob (probe a resource-site URL) — v11 QueueRegistry reuses the one
//     queue for all three because they are the same class of "resource-site
//     health probe" work (QueueRegistry.php:123).
//
// The package is self-contained: queue delivery is expressed through the
// Enqueuer function type, so a production adapter (Valkey RPUSH of the
// empty-param dispatch job onto `collect.health_check`, or the persistent
// jobs_task foundation) can be wired without editing this package. Tests run
// against a synthetic recording enqueuer only; no database, cache, network or
// real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the
// `collect.health_check` queue worker (the DispatchJob — catalog read + due
// filter + CheckJob dispatch — and the CheckJob — the actual probe +
// ResourceSiteCheckService::recordCheckResult), the scheduler registration of
// the command (the ScheduleRegistry `resource_hub_health_check` entry,
// hourly_at minute 35), and the command dispatch mapping in
// scheduleCommandRunner (which currently fail-closes this key with "command
// not implemented").
package resourcehubhealthcheck

import (
	"context"
	"errors"
)

// dispatchSummary is the exact v11 command output line
// (ResourceHubHealthCheck.php execute(): "已投递 1 个资源站健康检测调度任务（命令
// 自身不出站，具体检测站点数由 worker 取到目录后决定）"), which the schedule.run
// worker records verbatim into run.output. The dispatch count is a constant 1:
// the command always pushes exactly one dispatch job regardless of how many
// sites the worker later discovers.
const dispatchSummary = "已投递 1 个资源站健康检测调度任务（命令自身不出站，具体检测站点数由 worker 取到目录后决定）"

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is. Each corresponds to a
// missing dependency and maps to a non-zero command exit (the schedule.run
// worker records the run as failed), never a silent success.
var (
	// ErrEnqueueUnavailable is returned when the Enqueuer is not wired (nil).
	// A missing enqueuer means the dispatch job would never be delivered and no
	// site would ever be checked, so the command must not report success.
	ErrEnqueueUnavailable = errors.New("resource-hub:health-check: enqueuer not wired")
)

// Enqueuer pushes one `collect.health_check` dispatch job with empty params
// (v11 Queue::push(DispatchJob::class, [], 'collect.health_check')). The
// production adapter decides the concrete payload/delivery: a Valkey RPUSH of
// the dispatch marker onto the `collect.health_check` list, or an enqueue onto
// the persistent jobs_task foundation. A nil enqueuer makes Run fail closed
// instead of silently succeeding.
type Enqueuer func(ctx context.Context) error

// Result summarizes one successful command pass. Dispatched is the number of
// dispatch jobs pushed; it is always 1 on success (the command dispatches
// exactly one dispatch job, never more, never less — the number of concrete
// site probes is decided later by the worker).
type Result struct {
	Dispatched int
}

// Summary renders the pass as the v11 command output line. It does not use the
// Dispatched field because v11's literal is a fixed "已投递 1 个" — a divergent
// count would mean the command logic itself changed, which must not happen
// silently.
func (r Result) Summary() string {
	return dispatchSummary
}
