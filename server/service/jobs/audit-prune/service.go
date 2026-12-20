package auditprune

import (
	"context"
	"time"
)

// Store is the persistence boundary for the audit:prune slice. The integrator
// implements it against the admin_audit table; MemoryStore backs tests and
// local development. The two methods are deliberately separate so the service
// reproduces the v11 ordering — DELETE the over-age rows, THEN insert the
// audit:prune self-record — and the GORM adapter can express each statement 1:1
// without re-deriving the order. The two statements are not wrapped in a
// transaction (matching v11): if the self-record insert fails after the delete
// committed, the service still returns the error so the command fails closed
// instead of reporting a success that omitted the audit trail.
type Store interface {
	// DeleteOlderThan physically removes every admin_audit row whose created_at
	// is strictly older than threshold, returning the rows affected.
	DeleteOlderThan(ctx context.Context, threshold time.Time) (int64, error)

	// InsertPruneRecord appends the audit:prune self-record to admin_audit.
	InsertPruneRecord(ctx context.Context, rec PruneRecord) error
}

// Pruner implements the domain-15 audit:prune command body (v11
// AdminAuditPruneService::prune).
type Pruner struct {
	store Store
	now   func() time.Time // wall clock driving the cutoff (tests override)
}

// New returns a Pruner backed by store. now defaults to time.Now.
func New(store Store) *Pruner {
	return &Pruner{store: store, now: time.Now}
}

// Prune removes admin_audit rows older than `days` days (by created_at) and
// appends the audit:prune self-record, mirroring v11
// AdminAuditPruneService::prune():
//
//   - days < MinDays or days > MaxDays: return ErrInvalidDays (the command
//     layer maps it to a non-zero exit code). 0 is invalid here — the audit
//     retention floor is 180 days, so --days=0 must fail, not skip.
//   - otherwise: DELETE ... WHERE created_at < now - days*86400s, then INSERT
//     the self-record (admin_id=0, admin_username="system",
//     action="audit:prune", target_resource="admin_audit",
//     request_summary={"days":…,"deleted":…}, success=1).
//
// The caller (Command.Run) resolves the effective days from the --days option
// (DefaultDays when omitted); this method only validates and executes.
func (p *Pruner) Prune(ctx context.Context, days int) (Result, error) {
	if days < MinDays || days > MaxDays {
		return Result{}, ErrInvalidDays
	}
	if p.store == nil {
		return Result{}, errMissingDependency
	}

	threshold := p.now().Add(-time.Duration(days) * 86400 * time.Second)

	deleted, err := p.store.DeleteOlderThan(ctx, threshold)
	if err != nil {
		return Result{}, err
	}

	rec := PruneRecord{
		AdminID:        0,
		AdminUsername:  "system",
		Action:         "audit:prune",
		TargetResource: "admin_audit",
		RequestSummary: summaryJSON(days, deleted),
		Success:        1,
		IPTruncated:    "",
		UACategory:     "unknown",
		CreatedAt:      p.now().Format(DateTimeLayout),
	}
	if err := p.store.InsertPruneRecord(ctx, rec); err != nil {
		return Result{}, err
	}

	return Result{Deleted: deleted}, nil
}
