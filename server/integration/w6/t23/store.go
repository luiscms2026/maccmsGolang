// Package t23 is the wave-6 cross-package integration slice for the read-only
// module server/service/trade/mall (09 商品库存与兑换边界). It closes the
// wave-5 待联调 item: the GORM adapter for mall.Store (conditional stock
// decrement `WHERE stock >= ?`, the exchange transaction, the immutable order
// snapshot, the pending-vs-completed status decision and the status=2 failed
// order) and wires the real 18-domain ledger.Service (via a thin Record
// bridge) as the mall.Ledger the redeem flow deducts through.
//
// No mall rule is re-modeled here: mall.Service owns ValidateRedeem /
// TotalPoints / BuildSnapshot / DeliveryStatus / LedgerArgs / TruncateRemarks
// and the OrderWritten decision; this package only maps them onto SQLite and
// the real ledger. The mall unit tests already lock each pure branch; the
// tests in this package assert only what emerges when those rules are composed
// across the package boundary with real persistence.
//
// 待联调 / scope notes (unchanged from wave-5 T23):
//   - the GORM adapter for ledger.Store (the real `user`/`points_log` tables,
//     single-transaction atomicity across stock + order + points + delivery) is
//     T17's integration item and is NOT built here — this fixture uses the real
//     ledger.Service over its MemoryStore, so the mall adapter computes the
//     delivery result BEFORE the ledger deduction; a delivery fault therefore
//     leaves points untouched, matching G5's "积分不扣". The real
//     deduct-then-deliver in one DB transaction needs T17's adapter.
//   - card issuance (generate/assign), vip extension and download-quota
//     accumulation are delivery internals not wired in this slice; the
//     default delivery for a card goods reports mall.ErrCardStockEmpty (empty
//     card pool).
package t23

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/mall"
	"gorm.io/gorm"
)

// goodsRow is the GORM scan shape for the mall_goods columns the redeem slice
// touches (points/stock/status/type/ext; v11 migration
// 20260910000009_create_points_trade_tables.php:200).
type goodsRow struct {
	ID     int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Name   string `gorm:"column:name"`
	Type   string `gorm:"column:type"`
	Points int64  `gorm:"column:points"`
	Stock  int64  `gorm:"column:stock"`
	Status int8   `gorm:"column:status"`
	Ext    string `gorm:"column:ext"`
}

// TableName pins the mall_goods table name.
func (goodsRow) TableName() string { return "mall_goods" }

// toGoods decodes the ext JSON column into the mall.Goods view (empty/invalid
// ext yields a nil map, which mall.BuildSnapshot normalizes to an empty map).
func (r goodsRow) toGoods() mall.Goods {
	g := mall.Goods{
		ID: r.ID, Name: r.Name, Type: r.Type,
		Points: r.Points, Stock: r.Stock, Status: r.Status,
	}
	if r.Ext != "" {
		var ext map[string]any
		if json.Unmarshal([]byte(r.Ext), &ext) == nil {
			g.Ext = ext
		}
	}
	return g
}

// orderRow is the GORM shape for the mall_order columns the redeem slice
// writes (status 0/1/2, points 实扣, quantity, snapshot/delivery json, remarks).
type orderRow struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64  `gorm:"column:user_id"`
	GoodsID   int64  `gorm:"column:goods_id"`
	GoodsName string `gorm:"column:goods_name"`
	GoodsType string `gorm:"column:goods_type"`
	Points    int64  `gorm:"column:points"`
	Quantity  int    `gorm:"column:quantity"`
	Status    int8   `gorm:"column:status"`
	Snapshot  string `gorm:"column:snapshot"`
	Delivery  string `gorm:"column:delivery"`
	Remarks   string `gorm:"column:remarks"`
}

// TableName pins the mall_order table name.
func (orderRow) TableName() string { return "mall_order" }

// ledgerBridge adapts mall.Ledger to the real 18-domain ledger.Service. The
// two interfaces order their Record arguments differently:
//
//	mall.Ledger.Record(ctx, uid, bizType, bizID, delta, idempotencyKey, remark)
//	ledger.Service.Record(ctx, uid, bizType, idempotencyKey, delta, bizID, remark)
//
// so bizID and idempotencyKey are swapped; delta and remark keep their
// position. A wrong swap would silently write the wrong points_log.biz_id and
// idempotency key, which the integration tests assert end to end.
type ledgerBridge struct {
	svc *ledger.Service
}

func (b *ledgerBridge) Record(ctx context.Context, userID int64, bizType, bizID string, delta int64, idempotencyKey, remark string) error {
	_, err := b.svc.Record(ctx, userID, bizType, idempotencyKey, delta, bizID, remark)
	return err
}

// GormStore adapts mall.Store to a *gorm.DB over mall_goods / mall_order and
// delegates the points balance (pre-check and deduction) to the real
// 18-domain ledger.Service.
type GormStore struct {
	db     *gorm.DB
	ledger *ledger.Service
	// deliver computes the delivery result for a goods type. nil means "entity
	// goods, stays pending"; a non-nil map means "auto-delivered, completed".
	// Overridable in tests to inject a delivery fault.
	deliver func(g mall.Goods, quantity int) (map[string]any, error)
}

// NewGormStore returns a GormStore backed by db and the given ledger service.
func NewGormStore(db *gorm.DB, l *ledger.Service) *GormStore {
	return &GormStore{db: db, ledger: l, deliver: defaultDeliver}
}

// defaultDeliver computes the delivery result from the goods type. The actual
// delivery side-effects (vip extension, card issuance/transfer, download-quota
// accumulation) are not wired in this slice; a card goods reports
// mall.ErrCardStockEmpty (empty card pool), matching the v11 failure the
// adapter surfaces when card assign finds no card.
func defaultDeliver(g mall.Goods, quantity int) (map[string]any, error) {
	switch g.Type {
	case mall.TypeEntity:
		return nil, nil
	case mall.TypeVip:
		return map[string]any{"type": "vip"}, nil
	case mall.TypeDownloadQuota:
		return map[string]any{"type": "download_quota", "quantity": quantity}, nil
	case mall.TypeCard:
		return nil, mall.ErrCardStockEmpty
	default:
		return nil, mall.ErrGoodsUnavailable
	}
}

// Goods implements mall.Store: load a mall_goods row by id; a missing row
// reports mall.ErrGoodsUnavailable.
func (s *GormStore) Goods(ctx context.Context, id int64) (mall.Goods, error) {
	var row goodsRow
	err := s.db.WithContext(ctx).Table("mall_goods").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return mall.Goods{}, mall.ErrGoodsUnavailable
	}
	if err != nil {
		return mall.Goods{}, err
	}
	return row.toGoods(), nil
}

// UserPoints implements mall.Store: the pre-transaction balance pre-check reads
// the real 18-domain ledger balance (v11 reads user.points).
func (s *GormStore) UserPoints(ctx context.Context, userID int64) (int64, error) {
	return s.ledger.Balance(ctx, userID)
}

// Exchange implements mall.Store as one SQLite transaction over the steps the
// contract requires, reordered so the delivery result is computed before the
// ledger deduction:
//
//  1. conditional stock decrement `WHERE id=? AND stock>=?` — 0 rows changed →
//     mall.ErrStockInsufficient (OrderWritten=false, no order, no deduction);
//  2. insert the order row (tentative status; snapshot captured, id assigned);
//  3. deliver (compute the result; a delivery fault returns OrderWritten=true
//     before any points move, so the rollback leaves points untouched);
//  4. when points > 0, deduct through the ledger via mall.LedgerArgs; a
//     deduction failure returns OrderWritten=true;
//  5. finalize status = mall.DeliveryStatus(delivery) and persist delivery.
//
// Any post-insert failure rolls the whole transaction back and is wrapped in
// *mall.ExchangeError so mall.Service records the status=2 failed order.
func (s *GormStore) Exchange(ctx context.Context, req mall.ExchangeRequest, l mall.Ledger) (mall.Order, error) {
	var saved mall.Order
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Table("mall_goods").
			Where("id = ? AND stock >= ?", req.Goods.ID, req.Quantity).
			Update("stock", gorm.Expr("stock - ?", req.Quantity))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return &mall.ExchangeError{Err: mall.ErrStockInsufficient}
		}

		delivery, err := s.deliver(req.Goods, req.Quantity)
		if err != nil {
			return &mall.ExchangeError{Err: err, OrderWritten: true}
		}

		snap := mall.BuildSnapshot(req.Goods)
		row := orderRow{
			UserID:    req.UserID,
			GoodsID:   req.Goods.ID,
			GoodsName: req.Goods.Name,
			GoodsType: req.Goods.Type,
			Points:    req.Points,
			Quantity:  req.Quantity,
			Status:    int8(mall.OrderPending),
			Snapshot:  mustJSON(snap),
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}

		if req.Points > 0 {
			bizType, bizID, delta, idemKey, remark := mall.LedgerArgs(row.ID, req.Points, req.Goods.Name)
			if err := l.Record(ctx, req.UserID, bizType, bizID, delta, idemKey, remark); err != nil {
				return &mall.ExchangeError{Err: err, OrderWritten: true}
			}
		}

		status := mall.DeliveryStatus(delivery)
		update := map[string]any{"status": status}
		if delivery != nil {
			update["delivery"] = mustJSON(delivery)
		}
		if err := tx.Model(&orderRow{}).Where("id = ?", row.ID).Updates(update).Error; err != nil {
			return err
		}

		saved = mall.Order{
			ID: row.ID, UserID: req.UserID, GoodsID: req.Goods.ID,
			GoodsName: req.Goods.Name, GoodsType: req.Goods.Type,
			Points: req.Points, Quantity: req.Quantity, Status: status,
			Snapshot: snap, Delivery: delivery,
		}
		return nil
	})
	if err != nil {
		return mall.Order{}, err
	}
	return saved, nil
}

// RecordFailure implements mall.Store: persist a status=2 failed order for a
// rolled-back exchange (v11 recordFailedOrder). The reason is already truncated
// by mall.Service before this call; the adapter only writes the row.
func (s *GormStore) RecordFailure(ctx context.Context, req mall.ExchangeRequest, reason string) error {
	row := orderRow{
		UserID:    req.UserID,
		GoodsID:   req.Goods.ID,
		GoodsName: req.Goods.Name,
		GoodsType: req.Goods.Type,
		Points:    req.Points,
		Quantity:  req.Quantity,
		Status:    int8(mall.OrderFailed),
		Snapshot:  mustJSON(mall.BuildSnapshot(req.Goods)),
		Remarks:   reason,
	}
	return s.db.WithContext(ctx).Create(&row).Error
}

// mustJSON marshals v to JSON; the values passed here (mall.Snapshot and
// map[string]any delivery results) are always marshalable, so an error is
// treated as an empty column rather than failing the transaction.
func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
