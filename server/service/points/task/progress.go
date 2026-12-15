package task

import (
	"context"
	"time"
)

// ProgressStore is the persistence boundary for the TaskProgressService 0→1
// leg of the task_log.status machine: server-side progress increment, no
// client progress report (v11 TaskProgressService::increment,
// app/common/service/task/TaskProgressService.php; the API controller Task.php
// exposes no report-progress route — v11 design 「v11 取舍」 item 11).
//
// A GORM adapter implements it against the task / task_log tables; tests use
// the in-memory implementation in progress_test.go. The atomic semantics below
// are the contract — the adapter must implement BumpProgress as a guarded
// atomic write, never read-then-write, so concurrent increments of the same
// (user_id, task_id, log_date) key each register exactly once and never exceed
// target.
type ProgressStore interface {
	// FindTasksByAction loads every enabled task whose action column matches,
	// mirroring v11 increment()'s first query `WHERE action=? AND status=1`.
	// The returned Task.Action values equal the queried action and are written
	// to task_log.action on first touch.
	FindTasksByAction(ctx context.Context, action string) ([]Task, error)

	// BumpProgress atomically advances the (user_id, task_id, log_date)
	// task_log row by step, capped at target, and flips status 0→1 when
	// progress reaches target. On the first touch it inserts the row with
	// progress=min(step,target); a concurrent first touch resolves through the
	// uk_user_task_date unique key and falls into the update leg. A row that is
	// already claimable (status=1) or claimed (status=2) is a no-op (v11
	// 「不重复触发」). It returns the row's progress and status after the
	// increment (or the unchanged values when it is a no-op).
	//
	// The adapter must make the write atomic and race-free — it must NOT read
	// the row and then write an absolute progress value (that loses concurrent
	// increments). The correct shape mirrors v11's insert-then-guarded-update:
	//
	//	1. INSERT the first-touch row with progress=min(step,target) and
	//	   status=IF(min(step,target)>=target,1,0); on a uk_user_task_date
	//	   duplicate-key collision fall through to step 2;
	//	2. UPDATE task_log
	//	     SET status   = IF(progress + step >= target, 1, 0),
	//	         progress = LEAST(progress + step, target)
	//	   WHERE user_id=? AND task_id=? AND log_date=? AND status=0
	//
	// status is assigned before progress so both expressions read the
	// pre-update progress; the WHERE status=0 guard is the concurrency mutex.
	BumpProgress(ctx context.Context, userID, taskID int64, action, logDate string, target int64, step int) (progress int64, status Status, err error)
}

// TaskProgressService owns the 0→1 leg of the task_log.status state machine:
// server-side progress increment at the real business action sites (comment,
// share, favorite, sign-in), with no client progress report (v11
// Task.php:32 class note).
//
// It is a bypass degradation point (v11 11B P1-1 ruling): task progress is
// never part of the main business, so Increment swallows every repository
// error internally — it logs and returns nil rather than propagating — and
// callers must call it bare without their own error handling. One task's
// failure never aborts the remaining tasks or the caller's real side effect.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through ProgressStore; tests run against a synthetic in-memory
// implementation. No database, network or real content is touched.
type TaskProgressService struct {
	store ProgressStore
	now   func() time.Time
	// logf observes swallowed failures (v11 Log::record). It defaults to a
	// no-op; tests inject it to assert the bypass-degradation contract.
	logf func(format string, args ...any)
}

// NewProgressService returns a TaskProgressService backed by store. The clock
// defaults to time.Now and is overridable in tests (same package).
func NewProgressService(store ProgressStore) *TaskProgressService {
	return &TaskProgressService{store: store, now: time.Now, logf: func(string, ...any) {}}
}

// Increment advances the progress of every enabled task whose action matches,
// mirroring v11 TaskProgressService::increment(userId, action, step):
//
//  1. step < 1 is a no-op (returns nil);
//  2. each matching task resolves its period date (daily → today, onboarding →
//     the sentinel 1970-01-01, via ResolveLogDate) and bumps its
//     (user_id, task_id, log_date) row by step, capped at target; reaching
//     target flips status 0→1 (claimable);
//  3. every repository error is swallowed (logged, then nil) — task progress
//     is a bypass degradation point and must never fail the caller's real
//     side effect (v11 11B P1-1); mirroring v11's single try/catch around the
//     select+foreach, a bump error ends the remaining loop after logging.
//
// The error return is part of the spec'd signature; in this implementation it
// is always nil (the method never propagates), so callers invoke Increment
// bare and ignore the result.
func (s *TaskProgressService) Increment(ctx context.Context, uid int64, action string, step int) error {
	if step < 1 {
		return nil
	}

	tasks, err := s.store.FindTasksByAction(ctx, action)
	if err != nil {
		s.logf("task progress list failed user_id=%d action=%s: %v", uid, action, err)
		return nil
	}

	now := s.now()
	for _, t := range tasks {
		logDate := ResolveLogDate(t.Type, now)
		if _, _, err := s.store.BumpProgress(ctx, uid, t.ID, t.Action, logDate, t.Target, step); err != nil {
			s.logf("task progress bump failed user_id=%d action=%s task_id=%d: %v", uid, action, t.ID, err)
			// v11 wraps the whole select+foreach in one try/catch: the failed
			// task aborts the remaining loop, earlier bumps stay committed, and
			// the error is swallowed (11B P1-1).
			return nil
		}
	}
	return nil
}
