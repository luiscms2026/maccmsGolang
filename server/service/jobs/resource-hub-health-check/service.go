package resourcehubhealthcheck

import (
	"context"
	"fmt"
)

// Service implements the D10 `resource-hub:health-check` command body.
//
// Run mirrors v11 ResourceHubHealthCheck::execute() and is deliberately
// fail-closed: a missing enqueuer or a failed queue push returns a non-nil
// error — never a false success. v11's Queue::push does not check the result
// and always returns exit 0; the Go handler tightens that into an explicit
// failure signal so a dispatch job that will never be delivered cannot be
// reported as "已投递 1 个".
type Service struct {
	enqueue Enqueuer
}

// New returns a Service backed by enqueue. enqueue may be nil to exercise the
// fail-closed branch (Run reports a visible error rather than panicking).
func New(enqueue Enqueuer) *Service {
	return &Service{enqueue: enqueue}
}

// Run executes one command pass and returns the pass summary plus its status
// (nil error = exit 0). The pass:
//
//  1. fails closed when no enqueuer is wired (the dispatch job could never be
//     delivered);
//  2. dispatches exactly one `collect.health_check` dispatch job;
//  3. fails closed when the enqueue itself fails, returning the wrapped cause
//     so the schedule.run worker records the run as failed with a visible
//     reason.
//
// On success Dispatched is always 1, matching v11's fixed "已投递 1 个".
func (s *Service) Run(ctx context.Context) (Result, error) {
	if s.enqueue == nil {
		return Result{}, ErrEnqueueUnavailable
	}
	if err := s.enqueue(ctx); err != nil {
		return Result{}, fmt.Errorf("resource-hub:health-check: enqueue dispatch job: %w", err)
	}
	return Result{Dispatched: 1}, nil
}
