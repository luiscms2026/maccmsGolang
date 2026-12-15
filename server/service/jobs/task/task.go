// Package task implements the D16a minimal persistent task foundation: a
// three-state task table (queued → running → done | failed), a condition-update
// claim (`WHERE status=queued`) that makes concurrent first execution mutually
// exclusive, idempotent re-enqueue by business key (same key + same params →
// return the original result; same key + different params → reject), failure
// terminal-state recording with limited retries, and the QueueRegistry that
// partitions queue names across the four worker roles (queue / queue-db /
// queue-data / queue-ai-member) for schedule/backup/datareplace and the
// collect(10)/notify(12)/ai(14) domains to reuse.
//
// The package is self-contained: it owns only the task state machine and the
// queue-name registry, not any business table. The future consumers
// (ScheduleService, BackupTaskService, DataReplaceTaskService, collect/notify/ai
// job adapters) build their own tables on top of the primitives here; this
// package is the single writer of the generic `jobs_task` table. Persistence is
// expressed directly through *gorm.DB (the same dialect is portable to MySQL),
// and tests run against a synthetic temp-file SQLite database — no network, no
// real content.
//
// v11 sources: BackupTaskService::claim/::restartAfterCrash/::resetForRetry/
// ::markDone/::markFailed (app/common/service/database/BackupTaskService.php),
// the three-state machine queued(0)→running(1)→done(2)|failed(3) documented in
// domains/16-jobs.md §C, and the QueueRegistry four-role partition
// (app/common/service/queue/QueueRegistry.php).
package task

import (
	"errors"
	"time"
)

// Status is the task lifecycle state, integer-encoded to match v11's
// queued(0) → running(1) → done(2) | failed(3).
type Status int8

const (
	// StatusQueued is 0: awaiting pickup by a worker.
	StatusQueued Status = 0
	// StatusRunning is 1: claimed and being executed.
	StatusRunning Status = 1
	// StatusDone is 2: finished successfully.
	StatusDone Status = 2
	// StatusFailed is 3: terminal failure (recorded for visibility).
	StatusFailed Status = 3
)

// String returns the stable status name used in views and diagnostics.
func (s Status) String() string {
	switch s {
	case StatusQueued:
		return "queued"
	case StatusRunning:
		return "running"
	case StatusDone:
		return "done"
	case StatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// ClaimOutcome is the result of a claim (worker pickup) or an exclusive claim
// (manual-trigger pickup). It mirrors v11 ClaimOutcome plus a distinct
// "live execution" case for the concurrent-trigger path.
type ClaimOutcome int8

const (
	// ClaimedFresh: this call won the queued→running transition; among any
	// number of concurrent claims exactly one observes this for a given row.
	ClaimedFresh ClaimOutcome = iota
	// ClaimedRunning: the row is already running and its started_at is within
	// the watchdog timeout — another execution is alive. Only ClaimExclusive
	// returns this; it is the foundation-level analogue of v11's 422
	// schedule_already_running.
	ClaimedRunning
	// RecoveredFromCrash: the row is running but a previous execution did not
	// finish (single-consumer queue semantics: running ⇒ the last execution
	// died; or, for ClaimExclusive, started_at is older than the watchdog).
	RecoveredFromCrash
	// AlreadyFinished: the row is done/failed, or does not exist.
	AlreadyFinished
)

// RecoverPolicy decides what a worker does after Claim returns
// RecoveredFromCrash. It is stored per task so the retry policy is explicit
// and the caller does not re-encode it (v11 encodes it in the job class:
// BackupJob reruns, RestoreJob/DataReplaceJob never do).
type RecoverPolicy int8

const (
	// RecoverRerun: a crash may be safely re-run (backup overwrite is
	// idempotent). The worker calls RestartAfterCrash and re-executes.
	RecoverRerun RecoverPolicy = iota
	// RecoverFail: a half-finished run may already have mutated data, so a
	// crash must NOT be automatically re-run (restore / data.replace). The
	// worker calls Fail and the task ends failed for manual handling.
	RecoverFail
)

// DefaultMaxAttempts is the retry budget when EnqueueSpec.MaxAttempts is not
// set. It mirrors the v11 worker `--tries=3` default: at most three executions
// before a transient failure becomes terminal.
const DefaultMaxAttempts = 3

// Task is the generic persistent task row (the Go-side generalization of the
// v11 db_backup_task / data_replace_task state machines). The table name is
// jobs_task.
type Task struct {
	ID uint64 `gorm:"primaryKey"`

	// Key is the business idempotency key. It is unique: re-enqueueing the
	// same key with the same payload returns the existing row; the same key
	// with a different payload is rejected.
	Key string `gorm:"uniqueIndex;size:191;not null"`

	// Queue is the queue name the task is delivered on (must be registered in
	// the QueueRegistry, which maps it to a worker role).
	Queue string `gorm:"index;size:191;not null"`

	// Payload is the JSON-encoded job parameters. Idempotency compares the
	// canonical JSON text (byte equality), matching "同键同参".
	Payload string `gorm:"type:text;not null"`

	// Status is the three-state machine (see Status).
	Status Status `gorm:"not null;default:0"`

	// Attempts is how many times the task has been claimed fresh (queued→running).
	Attempts int `gorm:"not null;default:0"`

	// MaxAttempts caps the limited-retry budget before a transient failure
	// becomes terminal (see Retry).
	MaxAttempts int `gorm:"not null;default:3"`

	// Result is the JSON-encoded success result (returned by idempotent
	// re-enqueue once done).
	Result string `gorm:"type:text"`

	// ErrorCode / ErrorMessage record the terminal failure (失败终态留痕).
	ErrorCode    string `gorm:"size:64"`
	ErrorMessage string `gorm:"type:text"`

	// Recover is the crash-recovery policy (RecoverRerun / RecoverFail).
	Recover RecoverPolicy `gorm:"not null;default:0"`

	StartedAt  *time.Time `gorm:"index"`
	FinishedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// TableName returns the generic task table name.
func (Task) TableName() string { return "jobs_task" }

// EnqueueSpec describes a task to create (idempotently) on a queue.
type EnqueueSpec struct {
	// Key is the business idempotency key (required, unique).
	Key string
	// Queue is the registered queue name (required).
	Queue string
	// Payload is the JSON job payload (required for idempotent comparison).
	Payload string
	// Recover is the crash-recovery policy; zero value is RecoverRerun.
	Recover RecoverPolicy
	// MaxAttempts is the retry budget; <=0 means DefaultMaxAttempts.
	MaxAttempts int
}

// Sentinel errors. Callers map them to the HTTP/enum codes at the adapter
// boundary (e.g. validation_failed / a machine code like
// schedule_already_running for the trigger path).
var (
	// ErrUnknownQueue is returned when enqueueing onto a queue name that is
	// not registered in the QueueRegistry (正向防线：每个 push 调用点的队列名
	// 均已登记，未登记即拒绝).
	ErrUnknownQueue = errors.New("task: unregistered queue name")

	// ErrKeyConflict is returned when a key is re-enqueued with a different
	// payload (同键异参拒绝).
	ErrKeyConflict = errors.New("task: same key enqueued with different params")

	// ErrNotFound is returned when a task id does not exist.
	ErrNotFound = errors.New("task: task not found")

	// ErrNotRunning is returned when a state transition requires the task to
	// be running but it is not.
	ErrNotRunning = errors.New("task: task is not running")
)
