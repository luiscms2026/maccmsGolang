// Package task implements the D18 「任务领取状态转移」 slice: the claim-side
// transition of task_log.status for POST /api/tasks/{id}/claim
// (v11 TaskService::claim, app/common/service/task/TaskService.php:217-251).
//
// task_log.status is a three-state machine driven entirely by the server:
//
//	0 进行中 (in progress) → 1 待领取 (claimable) → 2 已领取 (claimed)
//
// TaskProgressService owns the 0→1 leg (server-side increment, no client
// progress report). This slice owns only the 1→2 leg: the conditional update
//
//	UPDATE task_log SET status=2, points=?, claimed_at=? WHERE user_id=? AND
//	task_id=? AND log_date=? AND status=1
//
// plus the exact v11 error/idempotency branches around it. The conditional
// update is the concurrency guard: under two racing claims of the same
// (user, task, log_date) row only one can win, and the loser re-reads the
// winner's row and returns the already-claimed result — it is never reported
// as task_not_ready (v11 11B review P2-1 ruling).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface and the points mutation through the Ledger
// interface (see service.go) so a later GORM adapter can plug the task /
// task_log tables and the PointsLedgerService without editing this package;
// tests run against synthetic in-memory implementations. No database, network
// or real content is touched.
//
// Transaction boundary (v11 Db::transaction): claim() wraps the conditional
// update and the ledger record in one transaction, so a ledger failure rolls
// back the status flip. When the Repository also implements BeginClaimer this
// package owns that atomicity — the guarded update and the ledger record run
// inside one ClaimTx and a ledger failure rolls the flip back. Repositories
// that do not implement BeginClaimer fall back to the legacy two-call path
// (Repository.ClaimLog then Ledger.Record), where the integrator must bind
// both calls into one *gorm.DB transaction itself.
//
// The read-only task list for GET /api/tasks (enabled tasks + the member's
// current-period progress) lives in Service.ListForUser (list.go).
//
// Out of scope here and left to other slices: the 0→1 progress increment
// (TaskProgressService), the task admin CRUD and i18n, and the PointsLedger
// business-type whitelist. The HTTP adapter maps the machine codes below 1:1
// to responses (task_not_found 404, task_not_ready 422).
package task

import "errors"

// Status is the task_log.status three-state value.
type Status int8

// The three task_log.status states (v11 TaskService STATUS_* constants).
const (
	// StatusInProgress is 0: 进行中 (progress below target, not claimable).
	StatusInProgress Status = 0
	// StatusClaimable is 1: 待领取 (progress reached target, ready to claim).
	StatusClaimable Status = 1
	// StatusClaimed is 2: 已领取 (reward already issued).
	StatusClaimed Status = 2
)

// Valid reports whether the status is one of the three defined states.
func (s Status) Valid() bool { return s >= StatusInProgress && s <= StatusClaimed }

// String returns a stable name for the status, used only in error output.
func (s Status) String() string {
	switch s {
	case StatusInProgress:
		return "in_progress"
	case StatusClaimable:
		return "claimable"
	case StatusClaimed:
		return "claimed"
	default:
		return "invalid"
	}
}

// TaskType is the task.type column: 1=daily (log_date = today) or 2=onboarding
// (log_date = sentinel date, one row for the member's whole life).
type TaskType int8

// The two task.type values (v11 TaskService TYPE_* constants).
const (
	// TypeDaily is 1: 每日任务, a fresh task_log row per (user, task, date).
	TypeDaily TaskType = 1
	// TypeOnboarding is 2: 新手任务, a single task_log row keyed by the
	// sentinel date 1970-01-01.
	TypeOnboarding TaskType = 2
)

// OnboardingLogDate is the sentinel task_log.log_date for onboarding tasks
// (v11 TaskService::ONBOARDING_LOG_DATE), keying one row per user per task for
// the member's whole lifetime.
const OnboardingLogDate = "1970-01-01"

// BizTypeTaskReward is the points business type for a claimed task reward
// (v11 PointsBizTypeRegistry::TASK_REWARD; same value as the ledger package's
// BizTaskReward — the integrator wires them together).
const BizTypeTaskReward = "task_reward"

// Task is the minimal view of a task row the transitions read: the reward
// points, the task type (to resolve log_date), the name (the ledger remark),
// the action (the progress increment's match key and the task_log.action
// column) and the target (the progress increment's completion threshold). The
// claim adapter loads it with WHERE id=? AND status=1 (only enabled tasks are
// claimable); the progress adapter loads enabled rows with WHERE action=? AND
// status=1.
type Task struct {
	ID     int64
	Type   TaskType
	Name   string
	Action string
	Points int64
	Target int64
}

// TaskLog is the minimal view of a task_log row the read paths use: the row's
// claim state, the progress count and the points already issued for it. The
// claim transition reads Status and Points only; the task list (Service.
// ListForUser) reads Progress and Status. A GORM adapter populates whichever
// fields its query selects; the others stay zero.
type TaskLog struct {
	Status   Status
	Progress int64
	Points   int64
}

// ClaimResult is the service-level result of a claim, mirroring the v11
// return shape {task_id, points, already_claimed, balance_after?}.
type ClaimResult struct {
	TaskID         int64
	Points         int64
	AlreadyClaimed bool
	// BalanceAfter is the user's balance after the reward was recorded. It is
	// nil when AlreadyClaimed, mirroring v11 which omits balance_after from the
	// already-claimed and raced branches.
	BalanceAfter *int64
}

// Error is a structured task-claim failure. Code is one of the Code* constants
// and mirrors a v11 ErrorCode machine name so the HTTP adapter maps it 1:1.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of an Error, or "" if err is not one. It is
// the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Machine codes returned by this slice, mirroring v11 ErrorCode strings
// (app/common/enum/ErrorCode.php:348-350).
const (
	// CodeTaskNotFound mirrors v11 `task_not_found` (404): the task does not
	// exist or is disabled (task.status=0).
	CodeTaskNotFound = "task_not_found"
	// CodeTaskNotReady mirrors v11 `task_not_ready` (422): there is no progress
	// row for this period yet, or the row is still status=0 (in progress).
	CodeTaskNotReady = "task_not_ready"
)
