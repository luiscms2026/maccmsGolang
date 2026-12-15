// Package t45 is the wave-6 cross-package integration slice for the D18
// 「秒杀库存与每人限购序号」 seckill purchase path. It wires the real
// service/points/seckill service to a GORM adapter over the v11 `seckill` /
// `seckill_user` column shapes and verifies the two anti-oversell layers end
// to end against a real SQL database (isolated SQLite in tests, MySQL in
// production wiring):
//
//   - Layer 1 — conditional stock decrement:
//     `UPDATE seckill SET sold=sold+1 WHERE id=? AND sold<total` and 0
//     affected rows → seckill_sold_out (never "select then decrement").
//   - Layer 2 — per-user limit via the three-column unique key
//     `uk_seckill_user(seckill_id,user_id,seq)`: the seckill_user row is
//     inserted with an atomically chosen seq starting at max(existing seq)+1,
//     retrying the next slot on a duplicate-key collision, so per_user>1
//     allows several legal purchases while the unique key still rejects the
//     (per_user+1)-th and concurrent duplicates.
//
// The seckill package is read-only here: no business rule is re-implemented.
// The adapter owns only the persistence boundary (the transaction owner),
// mirroring v11 SeckillService::purchase / insertSeckillUserWithSeq
// (app/common/service/seckill/SeckillService.php:333-404). The points
// deduction and the vip_group extension are cross-domain effects that the
// seckill service only produces a seq and idempotency key for; the
// points-ledger wiring is not implemented here (see the task report).
package t45

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/seckill"
	"gorm.io/gorm"
)

// seckillRow maps the v11 `seckill` table columns the purchase slice touches
// (20260910000009_create_points_trade_tables.php:172). start_at/end_at are
// nullable in v11 (NULL = unbounded window).
type seckillRow struct {
	ID          int64      `gorm:"column:id"`
	Status      int8       `gorm:"column:status"`
	StartAt     *time.Time `gorm:"column:start_at"`
	EndAt       *time.Time `gorm:"column:end_at"`
	Total       int64      `gorm:"column:total"`
	Sold        int64      `gorm:"column:sold"`
	PerUser     int64      `gorm:"column:per_user"`
	PricePoints int64      `gorm:"column:price_points"`
	TargetType  string     `gorm:"column:target_type"`
	TargetID    int64      `gorm:"column:target_id"`
	TargetLong  string     `gorm:"column:target_long"`
}

func (seckillRow) TableName() string { return "seckill" }

// seckillUserRow maps the v11 `seckill_user` table with the three-column
// unique key `uk_seckill_user(seckill_id,user_id,seq)` (the seq column was
// added by 20260918000301_add_seq_to_coupon_seckill_user.php).
type seckillUserRow struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	SeckillID int64     `gorm:"column:seckill_id"`
	UserID    int64     `gorm:"column:user_id"`
	Seq       int64     `gorm:"column:seq"`
	OrderCode string    `gorm:"column:order_code"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

func (seckillUserRow) TableName() string { return "seckill_user" }

// sqlStore adapts the real seckill/seckill_user tables to seckill.Store. The
// Reserve method is the single transaction owner of the two anti-oversell
// layers, exactly like v11's Db::transaction in purchase().
type sqlStore struct{ db *gorm.DB }

// NewStore returns a seckill.Store backed by db. The caller is responsible
// for having created the seckill and seckill_user tables (with the
// uk_seckill_user unique key) — the production wiring owns migrations.
func NewStore(db *gorm.DB) seckill.Store { return &sqlStore{db: db} }

// Find implements seckill.Store: load the activity row, found=false when the
// id is unknown.
func (s *sqlStore) Find(ctx context.Context, id int64) (*seckill.Seckill, bool, error) {
	var row seckillRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &seckill.Seckill{
		ID:          row.ID,
		Status:      seckill.Status(row.Status),
		StartAt:     row.StartAt,
		EndAt:       row.EndAt,
		Total:       row.Total,
		Sold:        row.Sold,
		PerUser:     int(row.PerUser),
		PricePoints: row.PricePoints,
		TargetType:  row.TargetType,
		TargetID:    row.TargetID,
		TargetLong:  row.TargetLong,
	}, true, nil
}

// CountPurchases implements seckill.Store: the number of successful
// seckill_user rows for (seckillID, userID), used by the service's quick-fail
// pre-check and the list endpoint's purchased_count.
func (s *sqlStore) CountPurchases(ctx context.Context, seckillID, userID int64) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&seckillUserRow{}).
		Where("seckill_id = ? AND user_id = ?", seckillID, userID).
		Count(&n).Error
	return int(n), err
}

// Reserve implements seckill.Store: one transaction applying the two
// anti-oversell layers. The conditional stock update and the seq allocation
// share a single transaction, so a seq allocation failure rolls the stock
// increment back (no sold-but-not-issued intermediate state persists).
func (s *sqlStore) Reserve(ctx context.Context, seckillID, userID int64, perUser int, orderCode string) (int, error) {
	seq := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Layer 1 — conditional stock decrement (v11 sold<total guard).
		res := tx.Exec(
			`UPDATE seckill SET sold = sold + 1 WHERE id = ? AND sold < total`,
			seckillID,
		)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			// 0 rows means the id is unknown or sold >= total. The service
			// already 404s unknown ids via Find, but distinguish anyway to
			// stay robust against a concurrent delete between Find and Reserve.
			var exists int64
			if err := tx.Model(&seckillRow{}).Where("id = ?", seckillID).Count(&exists).Error; err != nil {
				return err
			}
			if exists == 0 {
				return seckill.ErrSeckillNotFound
			}
			return seckill.ErrSeckillSoldOut
		}

		// Layer 2 — per-user seq allocation via uk_seckill_user retry loop.
		// Start at max(existing seq)+1 (v11 insertSeckillUserWithSeq); a
		// duplicate key means a concurrent writer already took that slot, so
		// walk to the next seq up to perUser.
		var maxSeq int64
		if err := tx.Raw(
			`SELECT COALESCE(MAX(seq), 0) FROM seckill_user WHERE seckill_id = ? AND user_id = ?`,
			seckillID, userID,
		).Scan(&maxSeq).Error; err != nil {
			return err
		}

		now := time.Now()
		for candidate := maxSeq + 1; candidate <= int64(perUser); candidate++ {
			insertErr := tx.Create(&seckillUserRow{
				SeckillID: seckillID,
				UserID:    userID,
				Seq:       candidate,
				OrderCode: orderCode,
				CreatedAt: now,
			}).Error
			if insertErr == nil {
				seq = int(candidate)
				return nil
			}
			if errors.Is(insertErr, gorm.ErrDuplicatedKey) {
				// Slot already taken by a concurrent writer; try the next one.
				continue
			}
			return insertErr
		}

		return seckill.ErrSeckillLimitExceeded
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}
