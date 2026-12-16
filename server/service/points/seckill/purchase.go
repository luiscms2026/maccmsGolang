package seckill

import (
	"context"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/upgrade"
)

// purchaseWithTx runs one purchase's reservation and post-reservation effects
// against a single PurchaseTx: the two anti-oversell layers (Reserve), the
// points deduction (price_points > 0), the vip_group membership extension and
// the 0-point benefit note. Any failure rolls the whole transaction back, so
// the stock increment and seq allocation from Reserve are undone together with
// the failed ledger/vip write (v11 Db::transaction). The deduction and note are
// only attempted when a Ledger is wired, and the extension only when a Vip is
// wired, so a reservation-only Service (New) keeps its pre-wiring behavior
// regardless of whether the Store implements BeginPurchaser.
func (s *Service) purchaseWithTx(ctx context.Context, tx PurchaseTx, userID int64, sk *Seckill, orderCode string) (*Purchase, error) {
	seq, err := tx.Reserve(ctx, sk.ID, userID, sk.PerUser, orderCode)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	key := IdempotencyKey(sk.ID, userID, seq)
	bizID := strconv.FormatInt(sk.ID, 10)

	p := &Purchase{
		SeckillID:   sk.ID,
		UserID:      userID,
		Seq:         seq,
		OrderCode:   orderCode,
		PricePoints: sk.PricePoints,
		Key:         key,
	}

	if sk.PricePoints > 0 && s.ledger != nil {
		balanceAfter, err := tx.Record(ctx, userID, BizTypeSeckillPurchase, key, -sk.PricePoints, bizID, seckillPurchaseRemark)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		p.BalanceAfter = &balanceAfter
	}

	if sk.TargetType == TargetTypeVipGroup && s.vip != nil {
		vipEndAt, groupName, err := tx.ExtendVip(ctx, userID, sk.TargetID, sk.TargetLong)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		p.VipEndAt = vipEndAt
		if s.ledger != nil {
			if err := tx.RecordNote(ctx, userID, BizTypeSeckillReward, key, seckillRewardRemark(groupName, sk.TargetLong), bizID); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return p, nil
}

// legacyPurchaseWriter adapts the non-transactional Store.Reserve, Ledger.Record
// / RecordNote and Vip.ExtendVip to the PurchaseTx shape with no-op
// Commit/Rollback. It is the backward-compatible fallback path used when the
// Store does not implement BeginPurchaser: the writes are not atomic here, so
// an adapter that binds them into a real transaction must continue to do so
// (see BeginPurchaser). A nil ledger or vip bound into the writer simply means
// the corresponding effect is skipped by purchaseWithTx, exactly as with the
// transactional path.
type legacyPurchaseWriter struct {
	store  Store
	ledger Ledger
	vip    Vip
}

func (w legacyPurchaseWriter) Reserve(ctx context.Context, seckillID, userID int64, perUser int, orderCode string) (int, error) {
	return w.store.Reserve(ctx, seckillID, userID, perUser, orderCode)
}

func (w legacyPurchaseWriter) Record(ctx context.Context, uid int64, bizType, idempotencyKey string, delta int64, bizID, remark string) (int64, error) {
	return w.ledger.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
}

func (w legacyPurchaseWriter) RecordNote(ctx context.Context, uid int64, bizType, idempotencyKey, remark, bizID string) error {
	return w.ledger.RecordNote(ctx, uid, bizType, idempotencyKey, remark, bizID)
}

func (w legacyPurchaseWriter) ExtendVip(ctx context.Context, uid, groupID int64, duration string) (vipEndAt, groupName string, err error) {
	return w.vip.ExtendVip(ctx, uid, groupID, duration)
}

func (w legacyPurchaseWriter) Commit() error   { return nil }
func (w legacyPurchaseWriter) Rollback() error { return nil }

// seckillRewardRemark builds the 0-point benefit note remark, mirroring v11
// SeckillService::purchase's `'秒杀到账：' . group_name . '（' .
// durationDisplayLabel(duration) . '）'`. The duration label is the single
// repo-wide authority in service/trade/upgrade.
func seckillRewardRemark(groupName, duration string) string {
	return "秒杀到账：" + groupName + "（" + upgrade.DurationDisplayLabel(duration) + "）"
}
