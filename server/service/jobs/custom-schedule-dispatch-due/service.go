package customscheduledispatch

import (
	"context"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/customschedule"
)

// Service implements the D16 `custom-schedule:dispatch-due` command body.
//
// Run mirrors v11 CustomScheduleDispatchDue::execute() and is deliberately
// fail-closed: an invalid limit, a missing store, a failed due selection, a
// missing enqueuer (when there is work to dispatch), a failed next_run_at
// computation (unknown schedule_type), a failed claim or enqueue all return a
// non-nil error — never a false success. The only input with no work to do (an
// empty due selection) still succeeds with Dispatched=0, exactly like v11's
// "已投递 0 个" exit 0.
type Service struct {
	store   Store
	enqueue Enqueuer
	now     func() time.Time
}

// New returns a Service backed by store and enqueue. Both are injectable so
// tests use synthetic values; either may be nil to exercise the fail-closed
// branches (Run reports a visible error rather than panicking). now defaults
// to time.Now in UTC — canonicalized to match the customschedule slice, whose
// GORM store persists datetime strings in UTC, so the wall-clock arithmetic of
// NextRunAt and the stored values agree regardless of the host timezone.
func New(store Store, enqueue Enqueuer) *Service {
	return &Service{
		store:   store,
		enqueue: enqueue,
		now:     func() time.Time { return time.Now().UTC() },
	}
}

// nowTime returns the wall clock driving next_run_at computation, falling back
// to time.Now().UTC() for a zero-value Service so Run never nil-panics.
func (s *Service) nowTime() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// Run executes one command pass and returns the pass summary plus its status
// (nil error = exit 0). The pass:
//
//  1. validates limit against [MinLimit, MaxLimit];
//  2. selects up to limit due custom_schedule_task rows (status=1,
//     next_run_at <= now, ordered id asc);
//  3. for each row, computes the fresh next_run_at (the pure
//     CustomScheduleNextRunCalculator::next semantics, reused from the
//     customschedule slice), optimistically claims it (conditional UPDATE
//     guarded by the previously-read next_run_at) and — only when the claim
//     succeeds — enqueues one custom_schedule.run job; a row already advanced
//     by a concurrent scan is skipped, and the first missing enqueuer / claim /
//     enqueue / unknown-schedule-type failure returns how many were dispatched
//     before the failure so the output stays truthful.
func (s *Service) Run(ctx context.Context, limit int) (Result, error) {
	if limit < MinLimit || limit > MaxLimit {
		return Result{}, fmt.Errorf("%w: %d (want [%d,%d])", ErrInvalidLimit, limit, MinLimit, MaxLimit)
	}

	if s.store == nil {
		return Result{}, ErrStoreUnavailable
	}
	now := s.nowTime()

	rows, err := s.store.DueTasks(ctx, now, limit)
	if err != nil {
		return Result{}, fmt.Errorf("custom-schedule:dispatch-due: select due tasks: %w", err)
	}

	dispatched := 0
	for _, row := range rows {
		if s.enqueue == nil {
			return Result{Dispatched: dispatched}, ErrEnqueueUnavailable
		}
		nextRunAt, err := customschedule.NextRunAt(
			row.ScheduleType,
			derefInt64(row.IntervalSec),
			derefString(row.Weeks),
			derefString(row.Hours),
			now,
		)
		if err != nil {
			return Result{Dispatched: dispatched}, fmt.Errorf("custom-schedule:dispatch-due: compute next_run_at for task %d: %w", row.ID, err)
		}
		claimed, err := s.store.Claim(ctx, row.ID, row.NextRunAt, now, nextRunAt)
		if err != nil {
			return Result{Dispatched: dispatched}, fmt.Errorf("custom-schedule:dispatch-due: claim task %d: %w", row.ID, err)
		}
		if !claimed {
			// Already advanced by a concurrent scan (or runNow, or a second
			// pass in the same minute); skip without a duplicate dispatch.
			continue
		}
		if err := s.enqueue(ctx, row.ID); err != nil {
			return Result{Dispatched: dispatched}, fmt.Errorf("custom-schedule:dispatch-due: enqueue task %d: %w", row.ID, err)
		}
		dispatched++
	}

	return Result{Dispatched: dispatched}, nil
}

// derefInt64 returns 0 for a nil pointer.
func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// derefString returns "" for a nil pointer.
func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
