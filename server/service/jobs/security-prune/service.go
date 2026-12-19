package securityprune

import (
	"context"
	"fmt"
	"time"
)

// Service is the real security:prune handler (v11 SecurityPruneService::prune).
// It holds no database handle; the only I/O goes through the injected Store, so
// the slice stays dependency-free and the prune logic is deterministic given
// the injected clock.
type Service struct {
	store Store
	now   func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithNow injects the clock used to compute the retention thresholds (default:
// time.Now). Tests inject a fixed clock so thresholds are deterministic.
func WithNow(fn func() time.Time) Option {
	return func(s *Service) { s.now = fn }
}

// New returns a Service backed by store. now defaults to time.Now.
func New(store Store, opts ...Option) *Service {
	s := &Service{store: store, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Prune executes the security:prune cleanup and returns the per-table delete
// counts. days is the ip_block retention window and must be within
// [MinDays, MaxDays]; an out-of-bounds value returns ErrInvalidDays and touches
// nothing (fail-closed, no fake success). anomalyDays is the separate retention
// window for access_anomaly and monitor_abnormal_access: nil means "same as
// days"; non-nil is clamped to [MinAnomalyDays, MaxAnomalyDays] before use
// (issue #606/#746).
//
// The order of operations mirrors v11: access_anomaly first, then
// monitor_abnormal_access, then ip_block. A store error at any step is returned
// (wrapped) and no later step runs — the command must surface the failure, never
// report a partial result as success.
func (s *Service) Prune(ctx context.Context, days int, anomalyDays *int) (Result, error) {
	if days < MinDays || days > MaxDays {
		return Result{}, invalidDaysError(days)
	}

	now := s.now()
	nowStr := now.Format(DateTimeLayout)
	threshold := now.Add(-time.Duration(days) * daySeconds * time.Second).Format(DateTimeLayout)

	// Anomaly window: same as `days` when anomalyDays is nil; otherwise the
	// clamped separate window. The stat_min epoch is computed directly (v11
	// strtotime(date('Y-m-d H:i:s', now - X*86400)) == now - X*86400).
	anomalyThreshold := threshold
	anomalyEpoch := now.Unix() - int64(days)*daySeconds
	if anomalyDays != nil {
		clamped := clampAnomalyDays(*anomalyDays)
		anomalyThreshold = now.Add(-time.Duration(clamped) * daySeconds * time.Second).Format(DateTimeLayout)
		anomalyEpoch = now.Unix() - int64(clamped)*daySeconds
	}

	anomalyDeleted, err := s.store.DeleteAccessAnomalyBefore(ctx, anomalyThreshold)
	if err != nil {
		return Result{}, fmt.Errorf("securityprune: prune access_anomaly: %w", err)
	}

	abnormalDeleted, err := s.store.DeleteMonitorAbnormalAccessBefore(ctx, anomalyEpoch)
	if err != nil {
		return Result{}, fmt.Errorf("securityprune: prune monitor_abnormal_access: %w", err)
	}

	blockDeleted, err := s.store.DeleteExpiredIPBlocksBefore(ctx, threshold, nowStr)
	if err != nil {
		return Result{}, fmt.Errorf("securityprune: prune ip_block: %w", err)
	}

	return Result{
		AccessAnomaly:         anomalyDeleted,
		IPBlock:               blockDeleted,
		MonitorAbnormalAccess: abnormalDeleted,
	}, nil
}
