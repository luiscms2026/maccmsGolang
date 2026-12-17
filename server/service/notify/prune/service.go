package prune

import (
	"context"
	"time"
)

// Store is the persistence boundary for the prune slice. The integrator
// implements it against the `notify`/`notify_read` tables; MemoryStore backs
// tests and local development. The three methods are deliberately separate so
// the service can reproduce the v11 ordering — select the expired broadcast ids
// FIRST, delete their notify_read rows, THEN delete the expired notify rows —
// and the GORM adapter can express each statement 1:1 without re-deriving the
// order.
type Store interface {
	// ExpiredBroadcastIDs returns the ids of broadcast rows (user_id=0) whose
	// created_at is strictly older than threshold, ascending by id (v11
	// `where user_id=0 AND created_at < ?` column('id')).
	ExpiredBroadcastIDs(ctx context.Context, threshold time.Time) ([]int64, error)

	// DeleteReadsByNotifies removes every notify_read row whose notify_id is in
	// notifyIDs (the broadcast cascade that keeps notify_read from becoming
	// orphans), returning the rows affected. notifyIDs may be empty (no-op).
	DeleteReadsByNotifies(ctx context.Context, notifyIDs []int64) (int64, error)

	// DeleteNotifyOlderThan physically removes every notify row (broadcast and
	// targeted) whose created_at is strictly older than threshold, returning the
	// rows affected.
	DeleteNotifyOlderThan(ctx context.Context, threshold time.Time) (int64, error)
}

// Pruner implements the D12 notify:prune command body.
type Pruner struct {
	store Store
	now   func() time.Time // wall clock driving the cutoff (tests override)
}

// New returns a Pruner backed by store. now defaults to time.Now.
func New(store Store) *Pruner {
	return &Pruner{store: store, now: time.Now}
}

// Prune removes notify rows older than `days` days (by created_at), mirroring
// v11 NotifyPrune::execute():
//
//   - days < 0 or days > RetainDaysMax: return ErrInvalidDays (the command
//     layer maps it to a non-zero exit code). A negative days would otherwise
//     move the cutoff into the future and DELETE the whole table.
//   - days == 0: skip — return Result{Skipped: true} with no delete and no
//     store access (the --days=0 "不删" contract).
//   - otherwise: SELECT the expired broadcast ids, cascade-delete their
//     notify_read rows, then DELETE the expired notify rows.
//
// The caller resolves the effective days from config (config.notify.retain_days
// default 90 when the --days option is omitted); this method only validates and
// executes.
func (p *Pruner) Prune(ctx context.Context, days int) (Result, error) {
	if days < RetainDaysMin || days > RetainDaysMax {
		return Result{}, ErrInvalidDays
	}
	if days == 0 {
		return Result{Skipped: true}, nil
	}

	threshold := p.now().Add(-time.Duration(days) * 86400 * time.Second)

	// 1. SELECT the expired broadcast ids first (v11 column('id')).
	ids, err := p.store.ExpiredBroadcastIDs(ctx, threshold)
	if err != nil {
		return Result{}, err
	}

	// 2. Cascade-delete notify_read for exactly those broadcasts, before the
	// notify rows are removed, so no notify_read row ever points at a deleted
	// notify (no orphan window corrupting the unread count).
	var readDeleted int64
	if len(ids) > 0 {
		readDeleted, err = p.store.DeleteReadsByNotifies(ctx, ids)
		if err != nil {
			return Result{}, err
		}
	}

	// 3. Delete the expired notify rows (broadcast and targeted alike).
	deleted, err := p.store.DeleteNotifyOlderThan(ctx, threshold)
	if err != nil {
		return Result{}, err
	}

	return Result{Deleted: deleted, ReadDeleted: readDeleted}, nil
}
