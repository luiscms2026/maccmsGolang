package alertprune

import (
	"context"
	"time"
)

// Store is the persistence boundary for the prune slice. The integrator wires
// it against the `alert_event` table (gorm_store.go); MemoryStore backs tests
// and local development. The single method keeps the contract minimal — the
// command body is one conditional DELETE, so the store exposes exactly that
// statement rather than a generic query surface.
type Store interface {
	// DeleteEventsOlderThan physically removes every alert_event row whose
	// created_at is strictly older than threshold, returning the rows affected
	// (v11 `where created_at < ?` delete).
	DeleteEventsOlderThan(ctx context.Context, threshold time.Time) (int64, error)
}

// Pruner implements the D15 alert:prune command body.
type Pruner struct {
	store Store
	now   func() time.Time // wall clock driving the cutoff (tests override)
}

// New returns a Pruner backed by store. now defaults to time.Now.
func New(store Store) *Pruner {
	return &Pruner{store: store, now: time.Now}
}

// Prune removes alert_event rows older than `days` days (by created_at),
// mirroring v11 AlertPruneService::prune():
//
//   - days < MinDays (including 0 — 取舍 8) or days > MaxDays: return
//     ErrInvalidDays (the command layer maps it to a non-zero exit code) and
//     delete nothing. A zero or negative days would otherwise move the cutoff
//     to "now" or into the future and DELETE the whole table.
//   - otherwise: DELETE every alert_event row whose created_at is strictly
//     older than now - days*86400s.
//
// A non-nil store error is returned verbatim (never rewritten into a skipped
// result), so a persistence failure surfaces as a visible command failure —
// fail-closed, never a fake success. The caller resolves the effective days
// from the --days option (DefaultDays when omitted); this method only
// validates and executes.
func (p *Pruner) Prune(ctx context.Context, days int) (Result, error) {
	if days < MinDays || days > MaxDays {
		return Result{}, ErrInvalidDays
	}

	threshold := p.now().Add(-time.Duration(days) * 86400 * time.Second)

	deleted, err := p.store.DeleteEventsOlderThan(ctx, threshold)
	if err != nil {
		return Result{}, err
	}

	return Result{Deleted: deleted}, nil
}
