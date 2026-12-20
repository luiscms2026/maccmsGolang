package collectdispatchdue

import (
	"context"
	"fmt"
	"time"
)

// Service implements the D10 `collect:dispatch-due` command body.
//
// Run mirrors v11 CollectDispatchDue::execute() and is deliberately
// fail-closed: an invalid limit, a missing store, a failed due selection, a
// missing enqueuer (when there is work to dispatch), a failed claim or enqueue,
// or a failed watchdog reset all return a non-nil error — never a false
// success. The only inputs with no work to do (an empty due selection and no
// stuck runs) still succeed with Dispatched=0 / ResetRuns=0, exactly like
// v11's "已投递 0 个" + "看门狗已重置 0 条" exit 0.
type Service struct {
	store   Store
	enqueue Enqueuer
	now     func() time.Time
}

// New returns a Service backed by store and enqueue. Both are injectable so
// tests use synthetic values; either may be nil to exercise the fail-closed
// branches (Run reports a visible error rather than panicking). now defaults
// to time.Now; tests may override it to pin the threshold and next_run_at.
func New(store Store, enqueue Enqueuer) *Service {
	return &Service{
		store:   store,
		enqueue: enqueue,
		now:     time.Now,
	}
}

// nowTime returns the wall clock driving the threshold and next_run_at
// computation, falling back to time.Now for a zero-value Service so Run never
// nil-panics.
func (s *Service) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Run executes one command pass and returns the pass summary plus its status
// (nil error = exit 0). The pass:
//
//  1. validates limit against [MinLimit, MaxLimit];
//  2. selects up to limit due ext_sync_job rows (type != federation_recent,
//     status=1, next_run_at <= now, ordered id asc);
//  3. for each row, optimistically claims it (conditional UPDATE guarded by
//     the previously-read next_run_at) and — only when the claim succeeds —
//     enqueues one ext.sync job; a row already advanced by a concurrent scan
//     is skipped, and the first missing enqueuer / claim / enqueue failure
//     returns how many were dispatched before the failure so the output stays
//     truthful;
//  4. runs the collect_run watchdog: flips running runs stalled past
//     WatchdogTimeoutSeconds to failed with the fixed message.
func (s *Service) Run(ctx context.Context, limit int) (Result, error) {
	if limit < MinLimit || limit > MaxLimit {
		return Result{}, fmt.Errorf("%w: %d (want [%d,%d])", ErrInvalidLimit, limit, MinLimit, MaxLimit)
	}

	if s.store == nil {
		return Result{}, ErrStoreUnavailable
	}
	now := s.nowTime()
	nowStr := now.Format(timeLayout)

	rows, err := s.store.DueSyncJobs(ctx, nowStr, limit)
	if err != nil {
		return Result{}, fmt.Errorf("collect:dispatch-due: select due sync jobs: %w", err)
	}

	dispatched := 0
	for _, row := range rows {
		if s.enqueue == nil {
			return Result{Dispatched: dispatched}, ErrEnqueueUnavailable
		}
		nextRunAt := now.Add(time.Duration(row.IntervalSec) * time.Second).Format(timeLayout)
		claimed, err := s.store.Claim(ctx, row.ID, row.NextRunAt, nowStr, nextRunAt)
		if err != nil {
			return Result{Dispatched: dispatched}, fmt.Errorf("collect:dispatch-due: claim sync job %d: %w", row.ID, err)
		}
		if !claimed {
			// Already advanced by a concurrent scan (or a second run in the
			// same minute); skip without a duplicate dispatch.
			continue
		}
		if err := s.enqueue(ctx, row.ID); err != nil {
			return Result{Dispatched: dispatched}, fmt.Errorf("collect:dispatch-due: enqueue sync job %d: %w", row.ID, err)
		}
		dispatched++
	}

	threshold := now.Add(-WatchdogTimeoutSeconds * time.Second).Format(timeLayout)
	reset, err := s.store.ResetStuckCollectRuns(ctx, threshold, nowStr)
	if err != nil {
		return Result{Dispatched: dispatched}, fmt.Errorf("collect:dispatch-due: reset stuck collect runs: %w", err)
	}

	return Result{Dispatched: dispatched, ResetRuns: reset}, nil
}
