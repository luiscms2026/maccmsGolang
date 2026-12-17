package task

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// Repository is the persistence boundary for the task / task_log tables. The
// integrator implements it against those tables; tests use an in-memory
// implementation. The atomic conditional-update semantics below are the
// contract — a real adapter must implement ClaimLog as a single UPDATE with
// the stated WHERE guard (and inspect RowsAffected), never read-then-write.
type Repository interface {
	// FindTask loads an enabled task by id, mirroring v11 claim()'s first
	// lookup `WHERE id = ? AND status = 1`. A missing or disabled task returns
	// found=false (mapped to task_not_found).
	FindTask(ctx context.Context, taskID int64) (*Task, bool, error)

	// FindLog loads the task_log row for this user/task/period
	// (WHERE user_id=? AND task_id=? AND log_date=?), mirroring v11 claim()'s
	// second lookup. A missing row returns found=false.
	FindLog(ctx context.Context, userID, taskID int64, logDate string) (*TaskLog, bool, error)

	// ClaimLog performs the guarded status transition:
	//
	//	UPDATE task_log SET status=2, points=?, claimed_at=?
	//	 WHERE user_id=? AND task_id=? AND log_date=? AND status=1
	//
	// It returns the number of rows affected (0 or 1). The status=1 guard is
	// the concurrency mutex: only one racing claim can win. claimedAt is the
	// instant resolved by the service from its clock.
	ClaimLog(ctx context.Context, userID, taskID int64, logDate string, points int64, claimedAt time.Time) (int, error)
}

// Ledger is the boundary to the points ledger (v11 PointsLedgerService::record,
// the single entry point for any points mutation). The task slice only records
// the task_reward row. The integrator wires the ledger package
// (server/service/points/ledger) here: its Service.Record has the same
// parameter list but returns (*Entry, error), so the bridge extracts
// Entry.BalanceAfter for the int64 return. The bridge must run Record on the
// same DB transaction as Repository.ClaimLog so a ledger failure rolls back the
// status flip (see the package doc).
type Ledger interface {
	// Record writes one points ledger entry and returns the user's resulting
	// balance. delta is signed (a task reward is positive). idempotencyKey is
	// the caller-scoped key (the ledger prefixes bizType:uid itself).
	Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (balanceAfter int64, err error)
}

// ClaimTx is the atomic write unit for one claim. It binds the guarded status
// flip (ClaimLog) and the points-ledger record (Record) into one transaction so
// both commit together or roll back together, mirroring v11 claim()'s
// Db::transaction around the conditional update and the ledger record. The GORM
// adapter implements it as a single *gorm.DB transaction spanning task_log and
// points_log; tests use an in-memory implementation with a rollback snapshot.
//
// ClaimLog and Record carry the same contracts as Repository.ClaimLog and
// Ledger.Record respectively; Commit/Rollback finalize the transaction. After
// Commit or Rollback the transaction must not be used again.
type ClaimTx interface {
	ClaimLog(ctx context.Context, userID, taskID int64, logDate string, points int64, claimedAt time.Time) (affected int, err error)
	Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (balanceAfter int64, err error)
	Commit() error
	Rollback() error
}

// BeginClaimer is an optional Repository capability. When a Repository also
// implements BeginClaimer, Service.Claim runs the guarded status flip and the
// ledger record inside one ClaimTx, so a ledger failure rolls the status flip
// back (the v11 atomicity contract enforced by this package). Repositories that
// do not implement it keep the legacy two-call path — Repository.ClaimLog then
// Ledger.Record — and the integrator must bind those two calls into one
// transaction itself (see legacyClaimWriter).
type BeginClaimer interface {
	// BeginClaim starts a fresh claim transaction. Each claim gets its own
	// transaction; a concurrent claim uses a different one.
	BeginClaim(ctx context.Context) (ClaimTx, error)
}

// legacyClaimWriter adapts the non-transactional Repository.ClaimLog and
// Ledger.Record to the ClaimTx shape with no-op Commit/Rollback. It is the
// backward-compatible fallback path: the writes are not atomic here, so an
// adapter that binds them into a real transaction must continue to do so (the
// w6/t20 integration adapter does exactly that via its claim context).
type legacyClaimWriter struct {
	repo   Repository
	ledger Ledger
}

func (w legacyClaimWriter) ClaimLog(ctx context.Context, userID, taskID int64, logDate string, points int64, claimedAt time.Time) (int, error) {
	return w.repo.ClaimLog(ctx, userID, taskID, logDate, points, claimedAt)
}

func (w legacyClaimWriter) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	return w.ledger.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
}

func (w legacyClaimWriter) Commit() error   { return nil }
func (w legacyClaimWriter) Rollback() error { return nil }

// Service implements the D18 task claim status-transition slice and the
// read-only task list (GET /api/tasks).
type Service struct {
	repo   Repository
	ledger Ledger
	// list powers ListForUser; nil means the service was wired claim-only and
	// ListForUser reports ErrListUnavailable (see list.go).
	list ListStore
	now  func() time.Time
}

// New returns a Service backed by repo and ledger (claim transition only; the
// task list is unavailable until NewWithList wires a ListStore). The clock
// defaults to time.Now and is overridable in tests (same package).
func New(repo Repository, ledger Ledger) *Service {
	return &Service{repo: repo, ledger: ledger, now: time.Now}
}

// NewWithList returns a Service backed by repo, ledger and list. The list
// store powers ListForUser (GET /api/tasks); repo and ledger power Claim. The
// clock defaults to time.Now and is overridable in tests (same package).
func NewWithList(repo Repository, ledger Ledger, list ListStore) *Service {
	return &Service{repo: repo, ledger: ledger, list: list, now: time.Now}
}

// ResolveLogDate mirrors v11 TaskService::resolveLogDate: onboarding tasks
// (type=2) always key to the sentinel date 1970-01-01 (one row for the member's
// whole life); every other type keys to the current date (now, in the server's
// local time) so a daily task gets a fresh row each day.
func ResolveLogDate(typ TaskType, now time.Time) string {
	if typ == TypeOnboarding {
		return OnboardingLogDate
	}
	return now.Format("2006-01-02")
}

// Claim performs the 1→2 claim transition for POST /api/tasks/{id}/claim,
// mirroring v11 TaskService::claim() exactly:
//
//  1. load the enabled task, else task_not_found;
//  2. resolve the period date and load the progress row; a missing row or a
//     status=0 (in progress) row is task_not_ready;
//  3. a status=2 row returns the already-claimed idempotent result (the row's
//     issued points, no balance, no ledger write);
//  4. otherwise the row is claimable: the guarded conditional update flips
//     status 1→2; if 0 rows matched (a concurrent claim won first) it re-reads
//     the row and returns the already-claimed result with the winner's points;
//  5. on a winning update it records the task reward through the ledger and
//     returns the fresh result with balance_after.
func (s *Service) Claim(ctx context.Context, userID, taskID int64) (*ClaimResult, error) {
	now := s.now()

	task, found, err := s.repo.FindTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, &Error{Code: CodeTaskNotFound}
	}

	logDate := ResolveLogDate(task.Type, now)

	row, found, err := s.repo.FindLog(ctx, userID, taskID, logDate)
	if err != nil {
		return nil, err
	}
	if !found || row.Status == StatusInProgress {
		return nil, &Error{Code: CodeTaskNotReady}
	}
	if row.Status == StatusClaimed {
		return &ClaimResult{TaskID: taskID, Points: row.Points, AlreadyClaimed: true}, nil
	}

	var tx ClaimTx
	if bc, ok := s.repo.(BeginClaimer); ok {
		tx, err = bc.BeginClaim(ctx)
		if err != nil {
			return nil, err
		}
	} else {
		tx = legacyClaimWriter{repo: s.repo, ledger: s.ledger}
	}
	return s.claimWithTx(ctx, tx, userID, taskID, logDate, task, now)
}

// claimWithTx runs the guarded status flip and the ledger record against one
// ClaimTx. A ledger failure rolls the transaction back so no task_log row stays
// at status=2 without its issued points; a lost race (affected=0) rolls back
// the empty transaction and re-reads the winner's committed row.
func (s *Service) claimWithTx(ctx context.Context, tx ClaimTx, userID, taskID int64, logDate string, task *Task, now time.Time) (*ClaimResult, error) {
	affected, err := tx.ClaimLog(ctx, userID, taskID, logDate, task.Points, now)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if affected == 0 {
		// Raced: another request won the conditional update first. Release the
		// empty transaction and return the existing result idempotently (v11 11B
		// review P2-1: this is not task_not_ready). Re-read the winner's row for
		// its issued points, falling back to the task points if the row is gone.
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, rbErr
		}
		raced, found, err := s.repo.FindLog(ctx, userID, taskID, logDate)
		if err != nil {
			return nil, err
		}
		points := task.Points
		if found && raced != nil {
			points = raced.Points
		}
		return &ClaimResult{TaskID: taskID, Points: points, AlreadyClaimed: true}, nil
	}

	balanceAfter, err := tx.Record(
		ctx,
		userID,
		BizTypeTaskReward,
		claimIdempotencyKey(taskID, logDate),
		task.Points,
		strconv.FormatInt(taskID, 10),
		task.Name,
	)
	if err != nil {
		// Roll the status flip back: v11 claim() wraps both writes in one
		// transaction, so a ledger failure leaves no status=2 row without its
		// issued points.
		if rbErr := tx.Rollback(); rbErr != nil {
			return nil, fmt.Errorf("%w (rollback claim transaction: %v)", err, rbErr)
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	ba := balanceAfter
	return &ClaimResult{TaskID: taskID, Points: task.Points, BalanceAfter: &ba}, nil
}

// claimIdempotencyKey mirrors v11 claim()'s idempotency key
// `'task:' . $taskId . ':' . $logDate`. The ledger prefixes the biz type and
// uid, so the full stored key is task_reward:{uid}:task:{taskID}:{logDate},
// unique per user/task/period even across concurrent claims.
func claimIdempotencyKey(taskID int64, logDate string) string {
	return "task:" + strconv.FormatInt(taskID, 10) + ":" + logDate
}
