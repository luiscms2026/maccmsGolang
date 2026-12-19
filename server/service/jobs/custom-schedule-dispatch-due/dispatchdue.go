// Package customscheduledispatch implements the D16 `custom-schedule:dispatch-due`
// command body: the scheduler command that scans `custom_schedule_task` for due
// 站长自定义定时任务 rows and optimistically claims + dispatches one
// `custom_schedule.run` queue job per due row, mirroring v11
// app/common/command/CustomScheduleDispatchDue.php:48.
//
// Core facts reproduced from v11:
//
//   - Select `custom_schedule_task` rows where `status = 1` AND
//     `next_run_at <= now`, ordered `id ASC`, limited to `--limit` (default 200,
//     range 1-1000, aligned with CollectDispatchDue::MAX_DISPATCH_BATCH). For
//     each row the command computes the fresh `next_run_at` via the pure
//     `CustomScheduleNextRunCalculator::next` (interval → now + interval_sec
//     then rolled forward by the optional `weeks` weekday filter; weekly_hourly
//     → the next full hour whose weekday ∈ weeks and hour ∈ hours), then
//     performs a conditional UPDATE
//     `SET next_run_at=<fresh>, last_run_at=now, updated_at=now,
//     claim_seq=claim_seq+1 WHERE id=? AND next_run_at=<the value read>`; only
//     when that UPDATE affects a row does it push `{"task_id": id}` onto the
//     `custom_schedule.run` queue. The `WHERE next_run_at=<old value>` guard is
//     the optimistic claim: a row already advanced by a concurrent scan (or a
//     second run in the same minute, or a simultaneous 「立即执行」 request) is
//     skipped without a second dispatch — the same single-conditional-UPDATE
//     adjudication as CollectDispatchDue::dispatchDueSyncJobs.
//
//   - The dispatcher's claim guard is `next_run_at` only (NOT `claim_seq`),
//     unlike CustomScheduleTaskService::runNow which also guards `claim_seq`
//     (issue #18). The dispatcher still bumps `claim_seq` unconditionally so
//     that any claim is observable as a version change by a concurrent runNow.
//
//   - The command itself never executes the action synchronously: it only
//     dispatches `custom_schedule.run` jobs (the queue consumer reads the
//     already-claimed task row and runs the registered action). `--limit`
//     outside [1,1000] is a visible command failure (exit 1), never a silent
//     clamp. The `name` filter of v11 dispatchDue() is the LegacyTimmingService
//     compat concern and is deliberately out of scope here.
//
// The package is self-contained: persistence is expressed through the Store
// interface (due selection + optimistic claim) and queue delivery through the
// Enqueuer function type, so a GORM adapter (over the existing
// `custom_schedule_task` table already modeled in service/jobs/customschedule)
// and the existing Valkey enqueuer (customschedule.ValkeyEnqueuer, RPUSH
// `{queues:custom_schedule.run}`) can be wired without editing this package.
// Tests run against an in-memory store with synthetic values only; no database,
// cache, network or real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the
// `custom_schedule.run` queue worker (v11 RunJob — reading the claimed row and
// executing the action via CustomScheduleActionRegistry), the scheduler
// registration of the command (the ScheduleRegistry entry keyed
// custom_schedule_dispatch_due), and the command dispatch mapping in
// scheduleCommandRunner (which currently fail-closes unregistered commands with
// "command not implemented").
package customscheduledispatch

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Command option bounds and defaults, mirroring v11 CustomScheduleDispatchDue.
const (
	// DefaultLimit is the v11 `--limit` default (MAX_DISPATCH_BATCH = 200):
	// the maximum number of due custom_schedule_task rows claimed+dispatched
	// per pass.
	DefaultLimit = 200

	// MinLimit and MaxLimit bound the `--limit` option (v11 execute() rejects
	// anything outside [1, 1000] with exit 1).
	MinLimit = 1
	MaxLimit = 1000
)

// taskStatusEnabled is the custom_schedule_task.status value meaning "启用"
// (v11 status=1; 0=停用). Only enabled tasks are dispatched.
const taskStatusEnabled = 1

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is. Each corresponds to a
// missing dependency or an invalid input and maps to a non-zero command exit
// (the schedule.run worker records the run as failed), never a silent success.
var (
	// ErrInvalidLimit is returned when the `--limit` value is outside
	// [MinLimit, MaxLimit]. v11 rejects it with exit 1; the command must not
	// clamp a bad limit into a silent sweep.
	ErrInvalidLimit = errors.New("custom-schedule:dispatch-due: limit must be between 1 and 1000")

	// ErrStoreUnavailable is returned when the Store is not wired (nil). A
	// missing store means the due selection cannot run.
	ErrStoreUnavailable = errors.New("custom-schedule:dispatch-due: store not wired")

	// ErrEnqueueUnavailable is returned when the Enqueuer is not wired (nil)
	// and at least one due task needs dispatching. A missing enqueuer means the
	// dispatched jobs would never run, so the command must not report success
	// (nor advance a row's next_run_at for a job that will never be delivered).
	ErrEnqueueUnavailable = errors.New("custom-schedule:dispatch-due: enqueuer not wired")
)

// Store is the persistence boundary for the command. A GORM adapter implements
// it in production over the `custom_schedule_task` table (already modeled in
// service/jobs/customschedule); MemoryStore backs tests and local dev.
type Store interface {
	// DueTasks returns up to limit due custom_schedule_task rows whose status
	// is enabled (1) and next_run_at is not after now, ordered id ascending
	// (v11 order('id','asc')). A disabled or not-yet-due row is never returned.
	DueTasks(ctx context.Context, now time.Time, limit int) ([]DueTask, error)

	// Claim advances last_run_at/next_run_at/updated_at/claim_seq on the row
	// iff its next_run_at still equals prevNextRunAt (the value DueTasks read).
	// It reports whether the conditional UPDATE affected a row; false means a
	// concurrent scan (or runNow) already advanced this row and the caller must
	// skip it. This must be a single conditional UPDATE in production (never
	// read-then-write), matching v11's optimistic claim; claim_seq is bumped
	// unconditionally as a version signal, exactly like v11
	// claimAndDispatch (claim_seq+1, but the guard is next_run_at only).
	Claim(ctx context.Context, id int64, prevNextRunAt, now, nextRunAt time.Time) (bool, error)
}

// DueTask is one due custom_schedule_task row as read by DueTasks. Only the
// fields the command needs are exposed: the id, the name (diagnostics), the
// schedule fields that drive next_run_at, the next_run_at value read (the
// optimistic-claim guard) and the last_run_at (reported in the result view).
type DueTask struct {
	ID           int64
	Name         string
	ScheduleType string
	IntervalSec  *int64
	Weeks        *string
	Hours        *string
	NextRunAt    time.Time
	LastRunAt    *time.Time
}

// Enqueuer pushes one `custom_schedule.run` queue job for a claimed task. The
// production adapter RPUSHes {"task_id": id} onto the `custom_schedule.run`
// list (v11 Queue::push(RunJob::class, ['task_id'=>id], 'custom_schedule.run'));
// the existing customschedule.ValkeyEnqueuer already implements exactly this
// contract (identical `func(context.Context, int64) error` underlying type).
// A nil enqueuer makes Run fail closed instead of silently succeeding.
type Enqueuer func(ctx context.Context, taskID int64) error

// Result summarizes one successful command pass. Dispatched is the number of
// custom_schedule.run jobs actually claimed+enqueued.
type Result struct {
	Dispatched int
}

// Summary renders the pass as the v11 command output line
// (CustomScheduleDispatchDue.php execute(): "已投递 %d 个到期的自定义定时任务"),
// which the schedule.run worker records verbatim into run.output.
func (r Result) Summary() string {
	return fmt.Sprintf("已投递 %d 个到期的自定义定时任务", r.Dispatched)
}
