package collecthealthcheck

import (
	"context"
	"fmt"
	"time"
)

// Service implements the D10 `collect:health-check` command body.
//
// Run mirrors v11 CollectHealthCheck::execute() and is deliberately
// fail-closed: a missing config provider, an invalid interval, a missing
// store, a failed due selection, a missing enqueuer (when there is work to
// dispatch) or a failed enqueue all return a non-nil error — never a false
// success. The only inputs with no work to do (an empty due selection) still
// succeed with Dispatched=0, exactly like v11's "已投递 0 个" exit 0.
type Service struct {
	store    Store
	enqueue  Enqueuer
	interval IntervalHours
	now      func() time.Time
}

// New returns a Service backed by store, enqueue and interval. All three are
// injectable so tests use synthetic values; any of them may be nil to exercise
// the fail-closed branches (Run reports a visible error rather than panicking).
// now defaults to time.Now; tests may override it to pin the threshold.
func New(store Store, enqueue Enqueuer, interval IntervalHours) *Service {
	return &Service{
		store:    store,
		enqueue:  enqueue,
		interval: interval,
		now:      time.Now,
	}
}

// nowTime returns the wall clock driving the threshold, falling back to
// time.Now for a zero-value Service so Run never nil-panics.
func (s *Service) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Run executes one command pass and returns the pass summary plus its status
// (nil error = exit 0). The pass:
//
//  1. resolves the interval hours and validates [1, 168];
//  2. computes the threshold `now - hours` as a timeLayout string;
//  3. selects the due collect ids (NULL checked_at first, then oldest);
//  4. dispatches one collect.health_check job per due id, failing closed on
//     the first missing enqueuer or enqueue error (returning how many were
//     dispatched before the failure so the output stays truthful).
func (s *Service) Run(ctx context.Context) (Result, error) {
	if s.interval == nil {
		return Result{}, ErrConfigUnavailable
	}
	hours, err := s.interval(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("collect:health-check: read interval: %w", err)
	}
	if hours < MinIntervalHours || hours > MaxIntervalHours {
		return Result{}, fmt.Errorf("%w: %d (want [%d,%d])", ErrInvalidInterval, hours, MinIntervalHours, MaxIntervalHours)
	}

	if s.store == nil {
		return Result{}, ErrStoreUnavailable
	}
	threshold := s.nowTime().Add(-time.Duration(hours) * time.Hour).Format(timeLayout)
	ids, err := s.store.DueIDs(ctx, threshold)
	if err != nil {
		return Result{}, fmt.Errorf("collect:health-check: select due ids: %w", err)
	}

	dispatched := 0
	for _, id := range ids {
		if s.enqueue == nil {
			return Result{Dispatched: dispatched, IntervalHours: hours}, ErrEnqueueUnavailable
		}
		if err := s.enqueue(ctx, id); err != nil {
			return Result{Dispatched: dispatched, IntervalHours: hours},
				fmt.Errorf("collect:health-check: enqueue collect_id %d: %w", id, err)
		}
		dispatched++
	}
	return Result{Dispatched: dispatched, IntervalHours: hours}, nil
}
