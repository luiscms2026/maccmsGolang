package cards

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"gorm.io/gorm"
)

// cardRedeemRemark is the v11 points_log remark written on a card redemption
// (CardService.php: `$this->pointsLedgerService->record(..., '卡密充值')`).
const cardRedeemRemark = "卡密充值"

// txKey is the context key under which GormStore.Consume passes the active
// *gorm.DB transaction to the credit callback. GormLedger.Credit reads it back
// so the points credit joins the same unit of work instead of opening a second
// connection — gorm nests inside the caller's transaction with a SAVEPOINT,
// mirroring v11 CardService::redeem's single Db::transaction around the card
// update and the ledger record.
type txKey struct{}

// withTx returns ctx carrying tx, the active *gorm.DB transaction.
func withTx(ctx context.Context, tx *gorm.DB) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// txFromContext returns the transaction carried in ctx, or fallback when none
// is present (a direct Credit call outside a GormStore.Consume transaction).
func txFromContext(ctx context.Context, fallback *gorm.DB) *gorm.DB {
	if tx, ok := ctx.Value(txKey{}).(*gorm.DB); ok && tx != nil {
		return tx
	}
	return fallback
}

// GormStore adapts Store to a *gorm.DB over the v11 `card` table. Consume runs
// the conditional card update and the points credit in one transaction; a
// credit failure rolls the card update back — v11 CardService::redeem's
// `Db::transaction` ownership. FindByNo reproduces the `_ci` collation's
// case-insensitive card-number lookup with LOWER(no)=LOWER(?).
//
// The card schema (no/password/money/points/use_status/sale_status/user_id/
// used_at/created_at, uk_no) is created by migrations, not here; this adapter
// maps the Go Card fields onto those column names. `used_at`/`created_at` are
// `datetime` in v11 and are carried as time.Time here (never float/string
// arithmetic), mirroring the cash adapter's treatment of its datetime columns.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db. db must reach the v11 `card`
// table (and, through GormLedger, the `user`/`points_log` tables); the
// migration layer owns creating them.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// cardRow maps the v11 `card` table columns
// (database/migrations/20260910000009_create_points_trade_tables.php). `money`
// is decimal(12,2) and is carried as the fixed two-decimal string so no float
// ever participates in amounts (A04/B: 禁 float 参与金额判定). `password` is
// the sha256 hex hash — the plaintext is never stored.
type cardRow struct {
	ID         int64      `gorm:"column:id;primaryKey;autoIncrement"`
	No         string     `gorm:"column:no"`
	Password   string     `gorm:"column:password"`
	Money      string     `gorm:"column:money"`
	Points     int64      `gorm:"column:points"`
	UseStatus  int8       `gorm:"column:use_status"`
	SaleStatus int8       `gorm:"column:sale_status"`
	UserID     uint64     `gorm:"column:user_id"`
	UsedAt     *time.Time `gorm:"column:used_at"`
	CreatedAt  *time.Time `gorm:"column:created_at"`
}

// TableName pins the v11 table name.
func (cardRow) TableName() string { return "card" }

// toCard converts a scanned row to the redeem Card view. used_at is rendered
// with the same "2006-01-02 15:04:05" layout the service writes (empty when
// unused — a NULL used_at scans to a nil time).
func (r cardRow) toCard() *Card {
	c := &Card{
		No:           r.No,
		PasswordHash: r.Password,
		Money:        r.Money,
		Points:       r.Points,
		UseStatus:    r.UseStatus,
		SaleStatus:   r.SaleStatus,
		UserID:       r.UserID,
	}
	if r.UsedAt != nil {
		c.UsedAt = r.UsedAt.Format("2006-01-02 15:04:05")
	}
	return c
}

// FindByNo implements Store: load a card by number. The lookup is
// case-insensitive — the v11 `no` column is `utf8mb4_0900_ai_ci` collation, so
// `where('no', $no)` matches regardless of case; LOWER(no)=LOWER(?) reproduces
// that for MySQL and SQLite alike (ASCII case folding, which covers the
// uppercase hex/letter/number charsets batchCreate emits and the lowercase
// v10-migrated cards redeem accepts). A missing row returns (nil, nil).
func (s *GormStore) FindByNo(ctx context.Context, no string) (*Card, error) {
	var row cardRow
	err := s.db.WithContext(ctx).Table("card").
		Where("LOWER(no) = LOWER(?)", no).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.toCard(), nil
}

// Consume implements Store: one transaction that conditionally updates the
// card and then invokes credit with a context carrying the active transaction.
//
//	UPDATE card SET use_status=1, sale_status=1, user_id=?, used_at=?
//	WHERE no=? AND use_status=0
//
// Zero affected rows returns (false, nil) — the card was already consumed
// (use_status != 0) and credit must not be called; the service maps that to
// ErrCardAlreadyUsed. Otherwise it invokes credit (passing the transaction via
// context) and, if credit returns an error, rolls the card update back and
// returns that error unchanged. The no argument is the canonical stored number.
func (s *GormStore) Consume(ctx context.Context, no string, userID uint64, usedAt string, credit func(context.Context) error) (bool, error) {
	// usedAt is the service's "2006-01-02 15:04:05" string (v11
	// date('Y-m-d H:i:s')). Parse it to time.Time for the datetime column; an
	// empty string means "not used" and maps to NULL (untyped nil).
	var used any
	if usedAt != "" {
		t, err := time.Parse("2006-01-02 15:04:05", usedAt)
		if err != nil {
			return false, err
		}
		used = t
	}

	consumed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.WithContext(ctx).Table("card").
			Where("no = ? AND use_status = ?", no, 0).
			Updates(map[string]any{
				"use_status":  int8(1),
				"sale_status": int8(1),
				"user_id":     int64(userID),
				"used_at":     used,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if credit != nil {
			if err := credit(withTx(ctx, tx)); err != nil {
				return err
			}
		}
		consumed = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return consumed, nil
}

// GormLedger adapts the 18-domain points ledger to cards.Ledger: it bridges
// Credit to ledger.Service.Record with the v11 card_redeem business type,
// idempotency key and remark. When ctx carries a transaction (see withTx) it
// runs against that tx, so a redeem's credit and card update commit or roll
// back together; otherwise it falls back to its own db connection.
type GormLedger struct {
	db *gorm.DB
}

// NewGormLedger returns a GormLedger backed by db.
func NewGormLedger(db *gorm.DB) *GormLedger {
	return &GormLedger{db: db}
}

var _ Ledger = (*GormLedger)(nil)

// Credit implements Ledger: a positive points record with biz_type
// card_redeem, idempotency key 'card:<no>' (the ledger prefixes
// bizType:uid:) and biz_id <no>. It maps 1:1 to the 18-domain
// ledger.Record(ctx, int64(userID), bizType, idempotencyKey, points, bizID,
// remark). The ledger owns the conditional balance update and the points_log
// row; this adapter only forwards the credit.
func (l *GormLedger) Credit(ctx context.Context, userID uint64, bizType, idempotencyKey, bizID string, points int64) error {
	db := txFromContext(ctx, l.db)
	_, err := ledger.New(ledger.NewGormStore(db), nil, nil).Record(
		ctx, int64(userID), bizType, idempotencyKey, points, bizID, cardRedeemRemark,
	)
	return err
}
