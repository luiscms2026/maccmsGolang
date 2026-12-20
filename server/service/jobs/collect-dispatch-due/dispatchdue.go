// Package collectdispatchdue implements the D10 `collect:dispatch-due` command
// body: the schedule command that (1) scans `ext_sync_job` for due external
// data-source sync tasks and optimistically claims + dispatches one `ext.sync`
// queue job per due row, and (2) runs the `collect_run` watchdog that flips
// running runs stalled past 30 minutes to failed, mirroring v11
// app/common/command/CollectDispatchDue.php:49.
//
// Core facts reproduced from v11:
//
//   - Part 1 (dispatchDueSyncJobs): select ext_sync_job rows where
//     `type <> 'federation_recent'` AND `status = 1` AND `next_run_at <= now`,
//     ordered `id ASC`, limited to `--limit` (default 200, range 1-1000).
//     Federation sync jobs (AI 对话站外目录, issue #330/#369) share the table
//     but are executed by the 后台「同步」button's ExternalSyncRunner, never by
//     this command, so they are excluded. For each row the command performs a
//     conditional UPDATE `SET last_run_at=now, next_run_at=now+interval_sec,
//     updated_at=now WHERE id=? AND next_run_at=<the value read>`; only when
//     that UPDATE affects a row does it push `{"job_id": id}` onto the
//     `ext.sync` queue. The `WHERE next_run_at=<old value>` guard is the
//     optimistic claim: a row already advanced by a concurrent scan (or a
//     second run in the same minute) is skipped without a second dispatch —
//     the same single-conditional-UPDATE adjudication as
//     CollectRunService::completePage.
//   - Part 2 (resetStuckCollectRuns): flip `collect_run` rows whose
//     `status = running(1)` AND `updated_at < now-1800s` to `failed(3)`,
//     writing the fixed watchdog message into last_error. These rows are runs
//     whose worker process was killed (no delete/release), leaving them stuck
//     in `running` forever.
//   - The command itself never makes an outbound request: it only dispatches
//     `ext.sync` jobs (the actual fetch happens in the queue worker) and
//     rewrites stuck run rows. `--limit` outside [1,1000] is a visible
//     command failure (exit 1), never a silent clamp.
//
// The package is self-contained: persistence is expressed through the Store
// interface (ext_sync_job due selection + optimistic claim + collect_run
// watchdog) and queue delivery through the Enqueuer function type, so a GORM
// adapter (over the existing ext_sync_job / collect_run models in
// service/collect/extstore and service/collect/collectstore) and a Valkey
// adapter can be wired without editing this package. Tests run against an
// in-memory store with synthetic values only; no database, cache, network or
// real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the
// `ext.sync` queue worker (SyncJob — the actual fetch + ext_sync_log write),
// the scheduler registration of the command (the ScheduleRegistry
// `collect_dispatch_due` entry), and the command dispatch mapping in
// scheduleCommandRunner (which currently fail-closes this key with "command
// not implemented").
package collectdispatchdue

import (
	"context"
	"errors"
	"fmt"
)

// Command option bounds and defaults, mirroring v11 CollectDispatchDue.
const (
	// WatchdogTimeoutSeconds is the collect_run watchdog threshold: a running
	// run whose updated_at is older than this many seconds is judged stalled
	// (v11 CollectDispatchDue::WATCHDOG_TIMEOUT_SECONDS = 1800).
	WatchdogTimeoutSeconds = 1800

	// DefaultLimit is the v11 `--limit` default (MAX_DISPATCH_BATCH = 200):
	// the maximum number of due ext_sync_job rows claimed+dispatched per pass.
	DefaultLimit = 200

	// MinLimit and MaxLimit bound the `--limit` option (v11 execute() rejects
	// anything outside [1, 1000] with exit 1).
	MinLimit = 1
	MaxLimit = 1000
)

// timeLayout is the v11 datetime shape for next_run_at / last_run_at /
// updated_at (date('Y-m-d H:i:s')). These columns are compared and written as
// strings in this zero-padded layout, so lexicographic comparison is a correct
// total order — matching v11's string/datetime comparison.
const timeLayout = "2006-01-02 15:04:05"

// federationJobType is v11 ExternalSourceRepository::FEDERATION_JOB_TYPE.
// Federation sync jobs share the ext_sync_job table with 8E resource-station
// sync tasks but are executed by the 后台「同步」button's ExternalSyncRunner,
// never by collect:dispatch-due, so they are excluded from due selection.
const federationJobType = "federation_recent"

// syncJobStatusEnabled is the ext_sync_job.status value meaning "enabled"
// (v11 status=1; 0=停用). Only enabled jobs are dispatched.
const syncJobStatusEnabled = 1

// collectRun status state-machine values the watchdog transitions between
// (v11 CollectRunService::STATUS_RUNNING=1 / STATUS_DONE=2 / STATUS_FAILED=3).
const (
	collectRunStatusRunning = 1
	collectRunStatusDone    = 2
	collectRunStatusFailed  = 3
)

// watchdogMessage is the exact v11 last_error text written on a watchdog reset
// (CollectDispatchDue::resetStuckCollectRuns), so resumable runs surface the
// same user-facing reason.
const watchdogMessage = "看门狗判定超时：运行记录超过 30 分钟无进展，自动置为失败，请使用「续采」恢复"

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is. Each corresponds to a
// missing dependency or an invalid input and maps to a non-zero command exit
// (the schedule.run worker records the run as failed), never a silent success.
var (
	// ErrInvalidLimit is returned when the `--limit` value is outside
	// [MinLimit, MaxLimit]. v11 rejects it with exit 1; the command must not
	// clamp a bad limit into a silent sweep.
	ErrInvalidLimit = errors.New("collect:dispatch-due: limit must be between 1 and 1000")

	// ErrStoreUnavailable is returned when the Store is not wired (nil). A
	// missing store means the due selection and the watchdog cannot run.
	ErrStoreUnavailable = errors.New("collect:dispatch-due: store not wired")

	// ErrEnqueueUnavailable is returned when the Enqueuer is not wired (nil)
	// and at least one due sync job needs dispatching. A missing enqueuer means
	// the dispatched jobs would never run, so the command must not report
	// success (nor advance a row's next_run_at for a job that will never be
	// delivered).
	ErrEnqueueUnavailable = errors.New("collect:dispatch-due: enqueuer not wired")
)

// Store is the persistence boundary for the command. A GORM adapter implements
// it in production over the `ext_sync_job` and `collect_run` tables (both
// already modeled in service/collect/extstore and service/collect/collectstore);
// MemoryStore backs tests and local dev.
type Store interface {
	// DueSyncJobs returns up to limit due ext_sync_job rows whose type is not
	// federation_recent, status is enabled (1) and next_run_at is not NULL and
	// <= now (a timeLayout datetime string), ordered id ascending (v11
	// order('id','asc')). NULL next_run_at rows are never due (SQL `<=` on
	// NULL is not true).
	DueSyncJobs(ctx context.Context, now string, limit int) ([]SyncJobRow, error)

	// Claim advances last_run_at/next_run_at/updated_at on the row iff its
	// next_run_at still equals prevNextRunAt (the value DueSyncJobs read). It
	// reports whether the conditional UPDATE affected a row; false means a
	// concurrent scan already advanced this row and the caller must skip it.
	// This must be a single conditional UPDATE in production (never
	// read-then-write), matching v11's optimistic claim.
	Claim(ctx context.Context, id int64, prevNextRunAt, now, nextRunAt string) (bool, error)

	// ResetStuckCollectRuns flips collect_run rows whose status is running(1)
	// and updated_at is strictly older than threshold (a timeLayout datetime
	// string) to failed(3) with the watchdog message, and returns the number
	// of rows affected.
	ResetStuckCollectRuns(ctx context.Context, threshold, now string) (int, error)
}

// SyncJobRow is one due ext_sync_job row as read by DueSyncJobs. Only the
// fields the command needs are exposed: the id, the next_run_at value read
// (the optimistic-claim guard) and interval_sec (to compute the next run).
type SyncJobRow struct {
	ID          int64
	NextRunAt   string
	IntervalSec int
}

// Enqueuer pushes one `ext.sync` queue job for a claimed sync job. The
// production adapter RPUSHes {"job_id": id} onto the `ext.sync` list (v11
// Queue::push(SyncJob::class, ['job_id' => id], 'ext.sync')). A nil enqueuer
// makes Run fail closed instead of silently succeeding.
type Enqueuer func(ctx context.Context, jobID int64) error

// Result summarizes one successful command pass. Dispatched is the number of
// ext.sync jobs actually claimed+enqueued; ResetRuns is the number of stuck
// collect_run rows the watchdog flipped to failed.
type Result struct {
	Dispatched int
	ResetRuns  int
}

// Summary renders the pass as the two v11 command output lines
// (CollectDispatchDue.php execute(): "已投递 %d 个到期的外部数据源同步任务" and
// "看门狗已重置 %d 条卡死超过 30 分钟的采集运行记录"), which the schedule.run
// worker records verbatim into run.output.
func (r Result) Summary() string {
	return fmt.Sprintf("已投递 %d 个到期的外部数据源同步任务\n看门狗已重置 %d 条卡死超过 30 分钟的采集运行记录",
		r.Dispatched, r.ResetRuns)
}
