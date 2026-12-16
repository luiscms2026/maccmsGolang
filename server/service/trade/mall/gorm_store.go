package mall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `mall_goods` / `mall_order`
// tables, sharing one database transaction with the 18-domain ledger. Exchange
// opens a single transaction and runs the four redeem steps inside it — the
// conditional stock decrement, the order insert, the points deduction and the
// delivery — so any post-insert failure (a ledger rejection or a delivery
// fault) rolls stock, order and points back together, exactly like v11
// MallOrderService::redeemInTransaction + recordFailedOrder.
//
// The points deduction is made through a transaction-scoped *ledger.Service
// built from the same tx (see txLedger): because ledger.GormStore wraps each
// mutation in gorm's Transaction and tx is already a transaction, GORM emits a
// SAVEPOINT so the deduction joins the same unit of work instead of opening a
// second connection. The `Ledger` parameter Store.Exchange passes in is
// therefore ignored: it exists for MemoryStore, while GormStore owns its
// transaction-scoped ledger directly.
//
// Delivery mirrors defaultDeliver: vip/download_quota auto-deliver (a non-nil
// delivery map → status=1), entity stays pending (nil delivery → status=0),
// and card reports ErrCardStockEmpty because card issuance/assignment is not
// wired in this package (T46) — the empty-pool failure v11 surfaces when the
// assign/generate path finds no card. The delivery side-effects themselves
// (VIP extension, card write, down_quota accumulation) are out of scope here;
// only the delivery result is computed and persisted into mall_order.delivery.
//
// The mall_goods / mall_order schema is created by migrations, not here; this
// adapter maps the Go Goods/Order fields onto those column names.
type GormStore struct {
	db      *gorm.DB
	now     func() time.Time
	deliver func(g Goods, quantity int) (map[string]any, error)
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// `mall_goods`, `mall_order`, `user` and `points_log` tables in the same
// database; the migration layer owns creating them.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now, deliver: defaultDeliver}
}

var _ Store = (*GormStore)(nil)

// txLedger returns a *ledger.Service whose store is scoped to tx, so its
// Record runs inside the caller's transaction (gorm SAVEPOINT) instead of on a
// second connection.
func txLedger(tx *gorm.DB) *ledger.Service {
	return ledger.New(ledger.NewGormStore(tx), nil, nil)
}

// mallGoodsRow maps the v11 `mall_goods` columns the redeem flow touches
// (20260910000009_create_points_trade_tables.php). `ext` is the JSON column
// carried as text here and decoded by decodeExt (invalid/empty → empty map,
// mirroring v11 decodeJsonMap). sort/created_at/updated_at are not needed by
// this slice and are left unmapped.
type mallGoodsRow struct {
	ID     int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Name   string `gorm:"column:name"`
	Type   string `gorm:"column:type"`
	Points int64  `gorm:"column:points"`
	Stock  int64  `gorm:"column:stock"`
	Status int8   `gorm:"column:status"`
	Ext    string `gorm:"column:ext"`
}

func (mallGoodsRow) TableName() string { return "mall_goods" }

// mallOrderRow maps the v11 `mall_order` columns. snapshot/delivery are JSON
// columns carried as text; Delivery is a pointer so an entity (pending) order
// stores NULL delivery exactly like v11 (which only sets delivery when
// auto-delivered).
type mallOrderRow struct {
	ID          int64      `gorm:"column:id;primaryKey;autoIncrement"`
	UserID      int64      `gorm:"column:user_id"`
	GoodsID     int64      `gorm:"column:goods_id"`
	GoodsName   string     `gorm:"column:goods_name"`
	GoodsType   string     `gorm:"column:goods_type"`
	Points      int64      `gorm:"column:points"`
	Quantity    int        `gorm:"column:quantity"`
	Status      int8       `gorm:"column:status"`
	Snapshot    string     `gorm:"column:snapshot"`
	Delivery    *string    `gorm:"column:delivery"`
	Remarks     string     `gorm:"column:remarks"`
	CompletedAt *time.Time `gorm:"column:completed_at"`
	CreatedAt   time.Time  `gorm:"column:created_at"`
}

func (mallOrderRow) TableName() string { return "mall_order" }

// Goods implements Store: load a mall_goods row by id and decode its ext JSON.
// A missing row returns ErrGoodsUnavailable (v11 merges "not found" and
// "off-shelf" into one code; only the former is a DB miss here).
func (s *GormStore) Goods(ctx context.Context, id int64) (Goods, error) {
	var row mallGoodsRow
	err := s.db.WithContext(ctx).Table("mall_goods").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Goods{}, ErrGoodsUnavailable
	}
	if err != nil {
		return Goods{}, err
	}
	return Goods{
		ID:     row.ID,
		Name:   row.Name,
		Type:   row.Type,
		Points: row.Points,
		Stock:  row.Stock,
		Status: row.Status,
		Ext:    decodeExt(row.Ext),
	}, nil
}

// UserPoints implements Store: read the user's available points for the
// pre-transaction balance pre-check (v11 reads user.points directly). A
// missing user reads as 0, mirroring v11 `(int) null = 0`; the service's
// `balance < total` check then rejects the redeem as points_insufficient.
func (s *GormStore) UserPoints(ctx context.Context, userID int64) (int64, error) {
	var pts int64
	err := s.db.WithContext(ctx).Raw("SELECT points FROM user WHERE id = ?", userID).Row().Scan(&pts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return pts, nil
}

// Exchange implements Store: the four-step atomic transaction, in v11 order —
//
//  1. conditional stock decrement `UPDATE mall_goods SET stock = stock - ?
//     WHERE id = ? AND stock >= ?`; 0 rows → ErrStockInsufficient
//     (OrderWritten=false, no order inserted);
//  2. order insert (status=0, immutable deep-copied snapshot);
//  3. points deduction through the transaction-scoped ledger (LedgerArgs
//     idempotency key = order id) when req.Points > 0;
//  4. delivery (vip/card/download_quota auto-deliver → status=1 + delivery +
//     completed_at; entity stays pending with nil delivery).
//
// A ledger or delivery failure returns *ExchangeError{OrderWritten:true} and
// the transaction rolls the stock, order and points back together; the service
// then records the status=2 failed order. A stock insufficiency happens before
// the insert and reports OrderWritten=false so no failed order is written.
func (s *GormStore) Exchange(ctx context.Context, req ExchangeRequest, _ Ledger) (Order, error) {
	var saved Order
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. Conditional stock decrement — the anti-oversell guard.
		qty := int64(req.Quantity)
		res := tx.WithContext(ctx).Exec(
			"UPDATE mall_goods SET stock = stock - ? WHERE id = ? AND stock >= ?",
			qty, req.Goods.ID, qty,
		)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return &ExchangeError{Err: ErrStockInsufficient}
		}

		// 2. Order insert with an immutable (deep-copied) snapshot.
		snap := BuildSnapshot(req.Goods)
		snapJSON, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		now := s.now()
		row := mallOrderRow{
			UserID:    req.UserID,
			GoodsID:   req.Goods.ID,
			GoodsName: req.Goods.Name,
			GoodsType: req.Goods.Type,
			Points:    req.Points,
			Quantity:  req.Quantity,
			Status:    int8(OrderPending),
			Snapshot:  string(snapJSON),
			CreatedAt: now,
		}
		if err := tx.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}

		// 3. Points deduction (idempotency key = order id).
		if req.Points > 0 {
			bizType, bizID, delta, idemKey, remark := LedgerArgs(row.ID, req.Points, req.Goods.Name)
			if _, err := txLedger(tx).Record(ctx, req.UserID, bizType, idemKey, delta, bizID, remark); err != nil {
				return &ExchangeError{Err: err, OrderWritten: true}
			}
		}

		// 4. Delivery (vip/card/download_quota auto, entity pending).
		delivery, err := s.deliver(req.Goods, req.Quantity)
		if err != nil {
			return &ExchangeError{Err: err, OrderWritten: true}
		}
		if delivery != nil {
			deliveryJSON, err := json.Marshal(delivery)
			if err != nil {
				return &ExchangeError{Err: err, OrderWritten: true}
			}
			if err := tx.WithContext(ctx).Model(&mallOrderRow{}).Where("id = ?", row.ID).
				Updates(map[string]any{
					"status":       int8(OrderCompleted),
					"delivery":     string(deliveryJSON),
					"completed_at": now,
				}).Error; err != nil {
				return err
			}
		}

		saved = Order{
			ID:        row.ID,
			UserID:    req.UserID,
			GoodsID:   req.Goods.ID,
			GoodsName: req.Goods.Name,
			GoodsType: req.Goods.Type,
			Points:    req.Points,
			Quantity:  req.Quantity,
			Status:    DeliveryStatus(delivery),
			Snapshot:  snap,
			Delivery:  delivery,
		}
		return nil
	})
	if err != nil {
		return Order{}, err
	}
	return saved, nil
}

// RecordFailure implements Store: write a status=2 failed order for a
// rolled-back exchange (v11 recordFailedOrder). It is a standalone best-effort
// write outside the rolled-back transaction; the reason is already truncated
// by Service before this call, and the service ignores this error so the
// original exchange error stays the response.
func (s *GormStore) RecordFailure(ctx context.Context, req ExchangeRequest, reason string) error {
	snapJSON, err := json.Marshal(BuildSnapshot(req.Goods))
	if err != nil {
		return err
	}
	now := s.now()
	row := mallOrderRow{
		UserID:      req.UserID,
		GoodsID:     req.Goods.ID,
		GoodsName:   req.Goods.Name,
		GoodsType:   req.Goods.Type,
		Points:      req.Points,
		Quantity:    req.Quantity,
		Status:      int8(OrderFailed),
		Snapshot:    string(snapJSON),
		Remarks:     reason,
		CompletedAt: &now,
		CreatedAt:   now,
	}
	return s.db.WithContext(ctx).Create(&row).Error
}

// decodeExt decodes a mall_goods.ext JSON text column into a map, mirroring
// v11 decodeJsonMap: an empty or invalid value yields an empty non-nil map.
func decodeExt(raw string) map[string]any {
	if raw == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}
