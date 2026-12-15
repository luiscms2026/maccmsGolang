// Package t20 is the D18 integration slice for the read-only module
// server/service/points/task: it wires the task claim status transition
// (task_log.status 1→2, POST /api/tasks/{id}/claim) to a real SQL database and
// to the real points ledger, and verifies the cross-module behavior end to end.
//
// The task package is self-contained and side-effect free: it expresses
// persistence through task.Repository and the points mutation through
// task.Ledger. This slice owns only the wiring those interfaces describe —
//
//  1. Repository, a GORM adapter over the real `task` / `task_log` column
//     shapes (v11 20260910000009_create_points_trade_tables.php), implementing
//     ClaimLog as the single guarded UPDATE
//     `... WHERE user_id=? AND task_id=? AND log_date=? AND status=1` and
//     reporting RowsAffected (never read-then-write);
//  2. ledgerBridge, adapting task.Ledger to ledger.Service.Record and
//     extracting Entry.BalanceAfter (the exact bridge the task package doc
//     prescribes).
//
// No business rule is re-implemented here: the three-state machine, the v11
// error/idempotency branches and the idempotency-key shape stay in the task
// package (see its unit tests). The integration tests below drive that package
// as-is over this adapter and the real ledger service, asserting what the
// in-memory unit fakes cannot: the SQL conditional update, the column mapping,
// the ledger bridge and the true DB-level concurrency guard.
//
// Pending integrator wiring (documented, not fabricated here):
//
//   - The ledger is driven through ledger.Service backed by ledger.MemoryStore
//     (the ledger package's own test/dev store). A GORM ledger.Store belongs to
//     the ledger integration slice (w6/t17); when it lands, swap MemoryStore for
//     it without touching this package's Repository.
//   - ClaimLog and Ledger.Record are bound into one SQL transaction through
//     WithClaimTx: a ledger failure rolls the status flip back. The ledger in
//     this slice is still backed by ledger.MemoryStore, so the ledger row is
//     not part of the SQL transaction; production wiring needs the GORM
//     ledger.Store on the same *gorm.DB transaction so both durable writes
//     commit/roll back together.
package t20

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/task"
	"gorm.io/gorm"
)

// claimTxKey carries a per-claim transaction slot through the context passed to
// task.Service.Claim. Repository.ClaimLog opens the transaction and
// ledgerBridge.Record commits or rolls it back, which is how this integration
// slice binds the guarded status flip and the ledger write to one unit of work
// without modifying the read-only task package.
type claimTxKey struct{}

type claimTx struct {
	tx *gorm.DB
}

// WithClaimTx returns a context that binds one task claim's Repository.ClaimLog
// and Ledger.Record into a single SQL transaction. Callers must use a fresh
// context per claim (a concurrent claim gets its own transaction slot).
func WithClaimTx(ctx context.Context) context.Context {
	return context.WithValue(ctx, claimTxKey{}, &claimTx{})
}

func claimTxFrom(ctx context.Context) *claimTx {
	st, _ := ctx.Value(claimTxKey{}).(*claimTx)
	return st
}

func (r *Repository) dbFor(ctx context.Context) *gorm.DB {
	if st := claimTxFrom(ctx); st != nil && st.tx != nil {
		return st.tx
	}
	return r.db
}

// taskRow is the GORM scan shape for the `task` columns the claim transition
// reads (id, type, name, points); status is only ever used in the WHERE guard.
type taskRow struct {
	ID     int64  `gorm:"column:id"`
	Type   int8   `gorm:"column:type"`
	Name   string `gorm:"column:name"`
	Points int64  `gorm:"column:points"`
}

// taskLogRow is the GORM scan shape for the `task_log` columns the claim
// transition reads (status, points).
type taskLogRow struct {
	Status int8  `gorm:"column:status"`
	Points int64 `gorm:"column:points"`
}

// Repository adapts the real `task` / `task_log` tables to task.Repository.
// It is safe for concurrent use: every method is a single statement on the
// shared *gorm.DB, and ClaimLog's guarded UPDATE provides the concurrency
// mutex (matching the task package contract).
type Repository struct {
	db *gorm.DB
}

// NewRepository returns a task.Repository backed by db.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// FindTask implements task.Repository: it loads an enabled task by id,
// mirroring v11 claim()'s first lookup `WHERE id = ? AND status = 1`. A missing
// or disabled (status=0) task returns found=false.
func (r *Repository) FindTask(ctx context.Context, taskID int64) (*task.Task, bool, error) {
	var row taskRow
	res := r.dbFor(ctx).WithContext(ctx).Table("task").
		Select("id, type, name, points").
		Where("id = ? AND status = 1", taskID).
		Limit(1).
		Scan(&row)
	if res.Error != nil {
		return nil, false, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, false, nil
	}
	return &task.Task{
		ID:     row.ID,
		Type:   task.TaskType(row.Type),
		Name:   row.Name,
		Points: row.Points,
	}, true, nil
}

// FindLog implements task.Repository: it loads the task_log row for this
// user/task/period (`WHERE user_id=? AND task_id=? AND log_date=?`). A missing
// row returns found=false.
func (r *Repository) FindLog(ctx context.Context, userID, taskID int64, logDate string) (*task.TaskLog, bool, error) {
	var row taskLogRow
	res := r.dbFor(ctx).WithContext(ctx).Table("task_log").
		Select("status, points").
		Where("user_id = ? AND task_id = ? AND log_date = ?", userID, taskID, logDate).
		Limit(1).
		Scan(&row)
	if res.Error != nil {
		return nil, false, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, false, nil
	}
	return &task.TaskLog{Status: task.Status(row.Status), Points: row.Points}, true, nil
}

// ClaimLog implements task.Repository: the guarded status transition
//
//	UPDATE task_log SET status=2, points=?, claimed_at=?
//	 WHERE user_id=? AND task_id=? AND log_date=? AND status=1
//
// returning the number of rows affected (0 or 1). The status=1 guard is the
// concurrency mutex — exactly one racing claim wins.
func (r *Repository) ClaimLog(ctx context.Context, userID, taskID int64, logDate string, points int64, claimedAt time.Time) (int, error) {
	st := claimTxFrom(ctx)
	db := r.db
	if st != nil {
		if st.tx != nil {
			return 0, errors.New("t20: ClaimLog called with an active claim transaction")
		}
		tx := r.db.WithContext(ctx).Begin()
		if tx.Error != nil {
			return 0, tx.Error
		}
		st.tx = tx
		db = tx
	}

	res := db.WithContext(ctx).Table("task_log").
		Where("user_id = ? AND task_id = ? AND log_date = ? AND status = ?",
			userID, taskID, logDate, int(task.StatusClaimable)).
		Updates(map[string]interface{}{
			"status":     int(task.StatusClaimed),
			"points":     points,
			"claimed_at": claimedAt,
		})
	if res.Error != nil {
		if st != nil && st.tx != nil {
			rbErr := st.tx.Rollback().Error
			st.tx = nil
			if rbErr != nil {
				return 0, rbErr
			}
		}
		return 0, res.Error
	}
	affected := int(res.RowsAffected)
	if st != nil && affected == 0 {
		// The guarded UPDATE lost a race. Release the transaction before the
		// service re-reads the winner's committed row.
		rbErr := st.tx.Rollback().Error
		st.tx = nil
		if rbErr != nil {
			return 0, rbErr
		}
	}
	return affected, nil
}
