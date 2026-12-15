package t20

import (
	"context"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/task"
)

// ledgerBridge adapts task.Ledger to the real ledger.Service. It is the exact
// bridge the task package doc prescribes: ledger.Service.Record has the same
// parameter list but returns (*Entry, error), so the bridge extracts
// Entry.BalanceAfter for the task.Ledger int64 return.
//
// The ledger is the single entry point for points mutation; the task slice only
// records the task_reward row, so no other ledger surface is needed here.
type ledgerBridge struct {
	svc *ledger.Service
}

// NewLedgerBridge returns a task.Ledger backed by the real ledger service.
func NewLedgerBridge(svc *ledger.Service) task.Ledger {
	return &ledgerBridge{svc: svc}
}

// Record writes one points ledger entry via ledger.Service.Record and returns
// the user's resulting balance. delta is the positive task reward; the ledger
// prefixes bizType:uid to the caller-scoped idempotency key itself.
func (b *ledgerBridge) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	st := claimTxFrom(ctx)
	entry, err := b.svc.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
	if st != nil && st.tx != nil {
		tx := st.tx
		st.tx = nil
		if err != nil {
			if rbErr := tx.Rollback().Error; rbErr != nil {
				return 0, fmt.Errorf("ledger record: %w (rollback claim tx: %v)", err, rbErr)
			}
			return 0, err
		}
		if commitErr := tx.Commit().Error; commitErr != nil {
			return 0, fmt.Errorf("commit claim tx: %w", commitErr)
		}
	}
	if err != nil {
		return 0, err
	}
	return entry.BalanceAfter, nil
}
