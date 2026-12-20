package accesslogprune

import (
	"context"
	"time"
)

// Store is the persistence boundary for the access-log:prune slice. GormStore
// implements it in production over the `access_log` table; MemoryStore backs
// tests and local development. There is deliberately a single write method: the
// prune command's only side effect is `DELETE FROM access_log WHERE
// created_at < ?`.
type Store interface {
	// DeleteOlderThan physically removes every access_log row whose created_at
	// is strictly older than threshold, returning the rows affected. Rows whose
	// created_at is NULL are never matched by `created_at < ?` (NULL < ? is
	// NULL/false) and therefore survive.
	DeleteOlderThan(ctx context.Context, threshold time.Time) (int64, error)
}

// Pruner implements the domain-15 access-log:prune command body (v11
// AccessLogPruneService::prune).
type Pruner struct {
	store Store
	now   func() time.Time // wall clock driving the cutoff (tests override)
}

// New returns a Pruner backed by store. now defaults to time.Now.
func New(store Store) *Pruner {
	return &Pruner{store: store, now: time.Now}
}

// Prune removes access_log rows older than `days` days (by created_at),
// mirroring v11 AccessLogPruneService::prune():
//
//   - days < MinDays (0 or negative) or days > MaxDays: return ErrInvalidDays
//     (the command layer maps it to a non-zero exit code). 0 is illegal here
//     (not "skip"), and a negative days would move the cutoff into the future
//     and DELETE the whole table.
//   - a nil store: return errMissingDependency (fail-closed, never a panic and
//     never a fake success).
//   - otherwise: DELETE rows whose created_at is strictly older than
//     now - days*86400s, with now truncated to the second first (v11 truncates
//     clock->now() to integer seconds before subtracting).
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

	// v11 computes the cutoff as date('Y-m-d H:i:s', (int) now() - days*86400):
	// now() is truncated to the second BEFORE subtracting, so the cutoff is
	// second-precision and a sub-second component in the clock never shifts the
	// boundary (which would otherwise delete a row inside the window).
	now := p.now().Truncate(time.Second)
	threshold := now.Add(-time.Duration(days) * 86400 * time.Second)

	deleted, err := p.store.DeleteOlderThan(ctx, threshold)
	if err != nil {
		return Result{}, err
	}
	return Result{Deleted: deleted}, nil
}
