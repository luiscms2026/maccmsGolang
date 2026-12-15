// Package engine implements the D16a minimal persistent task and object
// interfaces (M0.3 / issues.md D16). It is the first slice of the 16「任务底座」
// domain and unblocks D06 object storage, D07 market and D10 collect, which all
// need a same-key task dedupe and an object store before their own slices land.
//
// Two self-contained, side-effect-free surfaces live here:
//
//   - Task engine: a same-key task trigger that admits only one active run (the
//     concurrent loser gets task_already_active / 422), a queued/running/done/
//     failed run state machine whose transitions are guarded conditional
//     updates (a late or replayed callback never rewinds a terminal state), and
//     an overdue-running watchdog that surfaces stuck runs as visible failures.
//     Semantics mirror v11 ScheduleService::trigger (app/common/service/
//     schedule/ScheduleService.php:158, the SELECT ... FOR UPDATE on the
//     schedule_lock row that yields 422 schedule_already_running) and the
//     claim()/WATCHDOG_TIMEOUT_SECONDS=1800 rules for the backup/restore/
//     data-replace three-state machine (queued(0)->running(1)->done(2)|failed(3),
//     see domains/16-jobs.md C).
//
//   - Object store: an immutable object Put/Get/Delete interface with
//     sha256/size verification and idempotent same-key rewrite, mirroring the
//     v11「先写不可变对象并校验，再切 DB 引用，失败保留旧版本」rule. Put is
//     atomic: a storage error propagates with no half-written key and a
//     verify-after-write failure rolls the bad object back so no dangling key
//     is ever exposed.
//
// Persistence is expressed through the Repository / ObjectRepository interfaces
// so a later GORM adapter can plug the schedule_lock/schedule_run (or task) rows
// and the RustFS bucket without editing this package; the real adapter must
// implement the conditional updates as single SQL statements guarded by the
// stated WHERE clauses and inspect the affected-row count — never read-then-
// write. Tests run against synthetic in-memory repositories only; no database,
// network, bucket, queue or real data is touched.
package engine

import (
	"context"
	"errors"
	"time"
)

// Status is the task run status state. It follows the v11 integer convention
// used by the schedule/backup/replace state machines: 0=queued, 1=running,
// 2=done, 3=failed (a tinyint, not a DB enum).
type Status int8

// The four run states.
const (
	// Queued (0) is the transient state before a worker claims the run.
	Queued Status = 0
	// Running (1) is the only active in-flight state.
	Running Status = 1
	// Done (2) is the successful terminal state.
	Done Status = 2
	// Failed (3) is the failure terminal state.
	Failed Status = 3
)

// Valid reports whether the status is one of the four defined states.
func (s Status) Valid() bool { return s >= Queued && s <= Failed }

// Active reports whether the status is queued or running — i.e. the run has
// not yet reached a terminal state and still occupies the key's single active
// slot.
func (s Status) Active() bool { return s == Queued || s == Running }

// Terminal reports whether the status is a terminal state that a callback must
// never rewind (done/failed).
func (s Status) Terminal() bool { return s == Done || s == Failed }

// String returns the stable machine name for the status.
func (s Status) String() string {
	switch s {
	case Queued:
		return "queued"
	case Running:
		return "running"
	case Done:
		return "done"
	case Failed:
		return "failed"
	default:
		return "unknown"
	}
}

// Run is the minimal view of a task run row this slice needs. It mirrors the
// schedule_run columns (id, schedule_key, status, admin_id, started_at,
// finished_at) that the 16 domain carries for every manually-triggered run.
type Run struct {
	ID         int64     // run id (bigint)
	Key        string    // task key (schedule_key / task key)
	Status     Status    // run status
	Actor      uint      // triggering admin id (0 when none)
	StartedAt  time.Time // set when the run enters running
	FinishedAt time.Time // set when the run reaches a terminal state
}

// Machine codes carried by this package's task errors. They are the strings an
// HTTP adapter maps 1:1 to responses; task_already_active is the D16a
// acceptance code for the concurrent-trigger loser (422).
const (
	CodeTaskAlreadyActive = "task_already_active"
	CodeRunNotFound       = "not_found"
)

// Sentinel errors for the task engine. They are returned directly (unwrapped)
// so callers can use errors.Is.
var (
	// ErrRunNotFound is returned by Repository.Get / Service.Get when no run
	// matches the id. The other repository methods express "no match" through
	// their applied=false / ErrTaskAlreadyActive return values rather than this
	// error, mirroring v11's affected-row semantics.
	ErrRunNotFound = errors.New("engine: run not found")

	// ErrTaskAlreadyActive is returned by Trigger/Enqueue when an active
	// (queued or running) run already exists for the key. It maps to 422
	// task_already_active.
	ErrTaskAlreadyActive = errors.New("engine: task_already_active")
)

// Repository is the persistence boundary for the task engine. The integrator
// implements it against the task/run tables; tests use an in-memory
// implementation. The atomic conditional semantics below are the contract — a
// real adapter must implement them as single statements with the stated guards
// (and inspect the affected-row count), never as read-then-write.
type Repository interface {
	// Insert creates a new run for key with the given initial status, but only
	// if no active (queued/running) run exists for that key. It must be atomic:
	// the adapter locks the per-key row (SELECT ... FOR UPDATE on the key's lock
	// row) or relies on a partial unique index over the active runs, then
	// inserts conditionally. When an active run exists it returns
	// ErrTaskAlreadyActive and inserts nothing. StartedAt is set to now when
	// status == Running and left zero for Queued.
	Insert(ctx context.Context, key string, actor uint, status Status, now time.Time) (Run, error)

	// Transition performs the guarded status transition from -> to on runID,
	// returning applied=true only when exactly one row matched (current status
	// == from). Queued->Running sets StartedAt=now; a transition into Done or
	// Failed sets FinishedAt=now. A late callback whose from no longer matches
	// (the run already moved on or reached a terminal state) yields applied=
	// false and must not touch the row.
	Transition(ctx context.Context, runID int64, from, to Status, now time.Time) (applied bool, err error)

	// RecoverOverdue marks every running run of key whose StartedAt <= deadline
	// as failed (FinishedAt=now) and returns the recovered runs, ordered by id
	// ascending. Runs that are already terminal are never touched.
	RecoverOverdue(ctx context.Context, key string, deadline, now time.Time) ([]Run, error)

	// Get returns the run runID, or ErrRunNotFound when no row matches.
	Get(ctx context.Context, runID int64) (Run, error)

	// ListByKey returns every run of key ordered by id ascending (used to
	// assert visibility of recovered failures).
	ListByKey(ctx context.Context, key string) ([]Run, error)
}

// Service implements the D16a minimal task engine.
type Service struct {
	repo Repository
	now  func() time.Time
}

// New returns a Service backed by repo with a wall-clock time source. Tests may
// override the unexported now field to inject a deterministic clock.
func New(repo Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

// Trigger creates a running run for key (the manual-trigger entry point, v11
// ScheduleService::trigger). Exactly one concurrent Trigger per key wins and
// gets a Running run; every other concurrent Trigger for the same key returns
// ErrTaskAlreadyActive (422 task_already_active).
func (s *Service) Trigger(ctx context.Context, key string, actor uint) (Run, error) {
	return s.repo.Insert(ctx, key, actor, Running, s.now())
}

// Enqueue creates a queued run for key (the register-then-claim entry point
// used by backup/restore/data-replace). Like Trigger it dedupes against the
// key's single active slot and returns ErrTaskAlreadyActive when one already
// exists. The run is claimed by Start.
func (s *Service) Enqueue(ctx context.Context, key string, actor uint) (Run, error) {
	return s.repo.Insert(ctx, key, actor, Queued, s.now())
}

// Start claims a queued run, transitioning it queued -> running. It returns
// applied=true only when the run was queued; a run already claimed, terminal,
// or missing yields false and is left untouched.
func (s *Service) Start(ctx context.Context, runID int64) (bool, error) {
	return s.repo.Transition(ctx, runID, Queued, Running, s.now())
}

// MarkDone completes a running run (running -> done). applied=false means the
// run was missing or already terminal — a late success callback never rewinds
// done/failed.
func (s *Service) MarkDone(ctx context.Context, runID int64) (bool, error) {
	return s.repo.Transition(ctx, runID, Running, Done, s.now())
}

// MarkFailed fails a running run (running -> failed). applied=false means the
// run was missing or already terminal — a late failure callback never rewinds
// done/failed.
func (s *Service) MarkFailed(ctx context.Context, runID int64) (bool, error) {
	return s.repo.Transition(ctx, runID, Running, Failed, s.now())
}

// RecoverOverdue marks every running run of key whose StartedAt is older than
// timeout as failed and returns the recovered runs (v11 WATCHDOG_TIMEOUT_SECONDS
// watchdog: a run that outlived its deadline is surfaced as a visible failure
// instead of staying stuck in running). Runs already terminal are untouched.
func (s *Service) RecoverOverdue(ctx context.Context, key string, timeout time.Duration) ([]Run, error) {
	now := s.now()
	return s.repo.RecoverOverdue(ctx, key, now.Add(-timeout), now)
}

// Get returns the run runID, or ErrRunNotFound.
func (s *Service) Get(ctx context.Context, runID int64) (Run, error) {
	return s.repo.Get(ctx, runID)
}

// ListByKey returns every run of key ordered by id ascending.
func (s *Service) ListByKey(ctx context.Context, key string) ([]Run, error) {
	return s.repo.ListByKey(ctx, key)
}

// Code returns the machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrTaskAlreadyActive):
		return CodeTaskAlreadyActive
	case errors.Is(err, ErrRunNotFound):
		return CodeRunNotFound
	case errors.Is(err, ErrObjectNotFound):
		return CodeObjectNotFound
	case errors.Is(err, ErrChecksumMismatch):
		return CodeChecksumMismatch
	default:
		return ""
	}
}
