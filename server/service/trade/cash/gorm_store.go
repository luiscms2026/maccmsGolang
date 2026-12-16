package cash

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `cash` table, sharing one
// database transaction with the 18-domain ledger. Every write method opens a
// single transaction and runs the cash-row change and the ledger call inside
// it, so a ledger failure rolls the row change back — v11 CashService's
// `Db::transaction` ownership (apply freezes then inserts status=0; approve/
// reject/cancel conditionally update `WHERE status=0` then settleFrozen/
// unfreeze, all in one transaction).
//
// The ledger call is made through a transaction-scoped *ledger.Service built
// from the same tx (see txLedger): because ledger.GormStore wraps each
// mutation in gorm's Transaction and tx is already a transaction, GORM emits a
// SAVEPOINT so the ledger write joins the same unit of work rather than
// opening a second connection. That is what makes `UPDATE ... WHERE id=? AND
// status=0` and `settleFrozen`/`unfreeze` atomic together. The `Ledger`
// parameter the Store interface passes into Apply/Approve/Reject/Cancel is
// therefore ignored: it exists for MemoryStore, while GormStore owns its
// transaction-scoped ledger directly.
//
// The cash schema itself (status/points/money decimal(12,2)/bank_name/bank_no/
// payee_name/audited_at/audited_by/created_at) is created by migrations, not
// here; this adapter maps the Go Cash fields onto those column names.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// `cash`, `user` and `points_log` tables in the same database; the migration
// layer owns creating them.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

var _ Store = (*GormStore)(nil)

// txLedger returns a *ledger.Service whose store is scoped to tx, so its
// freeze/unfreeze/settleFrozen run inside the caller's transaction (gorm
// SAVEPOINT) instead of on a second connection.
func txLedger(tx *gorm.DB) *ledger.Service {
	return ledger.New(ledger.NewGormStore(tx), nil, nil)
}

// cashRow maps the v11 `cash` table columns
// (20260910000009_create_points_trade_tables.php + the audited_by ALTER).
// money is decimal(12,2) in v11 and is carried as the fixed two-decimal string
// so no float ever participates in the amount (A04/B: 禁 float 参与金额判定).
type cashRow struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64      `gorm:"column:user_id"`
	Status    int8       `gorm:"column:status"`
	Points    int64      `gorm:"column:points"`
	Money     string     `gorm:"column:money"`
	BankName  string     `gorm:"column:bank_name"`
	BankNo    string     `gorm:"column:bank_no"`
	PayeeName string     `gorm:"column:payee_name"`
	AuditedAt *time.Time `gorm:"column:audited_at"`
	AuditedBy int64      `gorm:"column:audited_by"`
	CreatedAt time.Time  `gorm:"column:created_at"`
}

// TableName pins the v11 table name.
func (cashRow) TableName() string { return "cash" }

// toCash converts a scanned row to the Cash view, parsing the decimal money
// string back into integer cents.
func (r cashRow) toCash() *Cash {
	return &Cash{
		ID:         r.ID,
		UserID:     r.UserID,
		Status:     Status(r.Status),
		Points:     r.Points,
		MoneyCents: parseMoneyCents(r.Money),
		BankName:   r.BankName,
		BankNo:     r.BankNo,
		PayeeName:  r.PayeeName,
		AuditedAt:  r.AuditedAt,
		AuditedBy:  r.AuditedBy,
		CreatedAt:  r.CreatedAt,
	}
}

// Find implements Store: load a cash row by id; a missing row reports
// found=false.
func (s *GormStore) Find(ctx context.Context, id int64) (*Cash, bool, error) {
	var row cashRow
	err := s.db.WithContext(ctx).Table("cash").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toCash(), true, nil
}

// FindOwn implements Store: load a cash row by id AND user_id (the cancel
// pre-read). An id that exists for a different user reports found=false,
// mirroring v11's merged "not found / not yours" semantics.
func (s *GormStore) FindOwn(ctx context.Context, id, userID int64) (*Cash, bool, error) {
	var row cashRow
	err := s.db.WithContext(ctx).Table("cash").
		Where("id = ? AND user_id = ?", id, userID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toCash(), true, nil
}

// Apply implements Store: one transaction that freezes req.Points through the
// ledger and then inserts the status=0 row. A freeze failure returns before
// any insert, so no row is written; a later insert failure rolls the freeze
// back too (single transaction).
func (s *GormStore) Apply(ctx context.Context, req ApplyRequest, _ Ledger) (*Cash, error) {
	var saved *Cash
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := txLedger(tx).Freeze(ctx, req.UserID, req.Points); err != nil {
			return err
		}
		row := cashRow{
			UserID:    req.UserID,
			Status:    int8(StatusPending),
			Points:    req.Points,
			Money:     FormatMoney(req.MoneyCents),
			BankName:  req.BankName,
			BankNo:    req.BankNo,
			PayeeName: req.PayeeName,
			CreatedAt: s.now(),
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		saved = row.toCash()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// Approve implements Store: conditional update `status 0→1` (plus audited_at
// and audited_by, all in the one UPDATE so the gate and the write are atomic),
// then settleFrozen with the negative cash_withdraw ledger row, in one
// transaction. A 0-row update returns ErrCashNotPending; a settle failure
// rolls the status change back.
func (s *GormStore) Approve(ctx context.Context, id, adminID int64, _ Ledger) (*Cash, error) {
	var saved *Cash
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Table("cash").
			Where("id = ? AND status = ?", id, int8(StatusPending)).
			Updates(map[string]any{
				"status":     int8(StatusPaid),
				"audited_at": s.now(),
				"audited_by": adminID,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrCashNotPending
		}

		var row cashRow
		if err := tx.Table("cash").Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}

		bizType, idemKey, bizID, remark := SettleArgs(row.ID)
		if _, err := txLedger(tx).SettleFrozen(ctx, row.UserID, bizType, idemKey, row.Points, bizID, remark); err != nil {
			return err
		}
		saved = row.toCash()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// Reject implements Store: conditional update `status 0→2` (plus audited_at /
// audited_by), then unfreeze the points back without a ledger row, in one
// transaction. A 0-row update returns ErrCashNotPending; an unfreeze failure
// rolls the status change back.
func (s *GormStore) Reject(ctx context.Context, id, adminID int64, _ Ledger) (*Cash, error) {
	var saved *Cash
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Table("cash").
			Where("id = ? AND status = ?", id, int8(StatusPending)).
			Updates(map[string]any{
				"status":     int8(StatusRejected),
				"audited_at": s.now(),
				"audited_by": adminID,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrCashNotPending
		}

		var row cashRow
		if err := tx.Table("cash").Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		if err := txLedger(tx).Unfreeze(ctx, row.UserID, row.Points); err != nil {
			return err
		}
		saved = row.toCash()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// Cancel implements Store: conditional update `status 0→3` filtered by user_id
// (only the owner's still-pending row; audited_at set, audited_by left 0),
// then unfreeze the points back without a ledger row, in one transaction. A
// 0-row update returns ErrCashNotPending; an unfreeze failure rolls the status
// change back.
func (s *GormStore) Cancel(ctx context.Context, id, userID int64, _ Ledger) (*Cash, error) {
	var saved *Cash
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Table("cash").
			Where("id = ? AND user_id = ? AND status = ?", id, userID, int8(StatusPending)).
			Updates(map[string]any{
				"status":     int8(StatusCanceled),
				"audited_at": s.now(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrCashNotPending
		}

		var row cashRow
		if err := tx.Table("cash").Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		if err := txLedger(tx).Unfreeze(ctx, row.UserID, row.Points); err != nil {
			return err
		}
		saved = row.toCash()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// ListOwn implements Store: the member's own rows newest-first, paginated
// (v11 listOwn: WHERE user_id=? ORDER BY id DESC).
func (s *GormStore) ListOwn(ctx context.Context, userID int64, page, perPage int) ([]*Cash, int64, error) {
	offset, limit := normalizePage(page, perPage)
	var total int64
	if err := s.db.WithContext(ctx).Table("cash").Where("user_id = ?", userID).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []cashRow
	if err := s.db.WithContext(ctx).Table("cash").
		Where("user_id = ?", userID).
		Order("id DESC").
		Offset(offset).Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return toCashSlice(rows), total, nil
}

// List implements Store: the admin list filtered/paginated newest-first (v11
// adminList). The status filter matches the v11 idx_status_time index; user_id
// and keyword (bank_no substring) are optional.
func (s *GormStore) List(ctx context.Context, f ListFilter, page, perPage int) ([]*Cash, int64, error) {
	offset, limit := normalizePage(page, perPage)
	apply := func(db *gorm.DB) *gorm.DB {
		db = db.Table("cash")
		if f.Status != nil {
			db = db.Where("status = ?", int8(*f.Status))
		}
		if f.UserID != nil {
			db = db.Where("user_id = ?", *f.UserID)
		}
		if f.Keyword != "" {
			db = db.Where("bank_no LIKE ?", "%"+escapeLike(f.Keyword)+"%")
		}
		return db
	}
	var total int64
	if err := apply(s.db.WithContext(ctx)).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []cashRow
	if err := apply(s.db.WithContext(ctx)).Order("id DESC").Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return toCashSlice(rows), total, nil
}

// ShowOwn implements Store: one of the member's own rows, or found=false when
// the id is missing or belongs to another member (v11 showOwn merged 404).
func (s *GormStore) ShowOwn(ctx context.Context, id, userID int64) (*Cash, bool, error) {
	var row cashRow
	err := s.db.WithContext(ctx).Table("cash").
		Where("id = ? AND user_id = ?", id, userID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toCash(), true, nil
}

// BatchApprove implements Store: per-id approve reusing the single-row
// status=0 conditional update + settleFrozen (v11 approveMany). Missing ids
// and rows that already left status=0 are skipped; other errors fail fast.
func (s *GormStore) BatchApprove(ctx context.Context, ids []int64, adminID int64, _ Ledger) (BatchResult, error) {
	var res BatchResult
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if _, err := s.Approve(ctx, id, adminID, nil); err != nil {
			if errors.Is(err, ErrCashNotPending) || errors.Is(err, ErrNotFound) {
				res.Skipped = append(res.Skipped, id)
				continue
			}
			return BatchResult{}, err
		}
		res.Approved = append(res.Approved, id)
	}
	return res, nil
}

// BatchDelete implements Store: per-id physical delete in one transaction each
// (v11 deleteRows/adminDelete). A still-pending row is deleted under the
// status=0 conditional gate and its frozen points unfrozen; a row that already
// left status=0 is deleted without touching funds; a missing id deletes
// nothing. Returns the number of rows actually deleted.
func (s *GormStore) BatchDelete(ctx context.Context, ids []int64, _ Ledger) (int64, error) {
	var deleted int64
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		var n int64
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var row cashRow
			if err := tx.Table("cash").Where("id = ?", id).Take(&row).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil // missing id: nothing to delete
				}
				return err
			}
			res := tx.Table("cash").
				Where("id = ? AND user_id = ? AND status = ?", id, row.UserID, int8(StatusPending)).
				Delete(nil)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected > 0 {
				if err := txLedger(tx).Unfreeze(ctx, row.UserID, row.Points); err != nil {
					return err
				}
				n = 1
				return nil
			}
			res2 := tx.Table("cash").
				Where("id = ? AND user_id = ? AND status <> ?", id, row.UserID, int8(StatusPending)).
				Delete(nil)
			if res2.Error != nil {
				return res2.Error
			}
			n = res2.RowsAffected
			return nil
		})
		if err != nil {
			return deleted, err
		}
		deleted += n
	}
	return deleted, nil
}

// toCashSlice maps scanned rows to Cash views.
func toCashSlice(rows []cashRow) []*Cash {
	out := make([]*Cash, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].toCash())
	}
	return out
}

// escapeLike escapes %, _ and \ in a LIKE pattern so a user keyword cannot act
// as a wildcard (v11 addcslashes($keyword, '%_\\')).
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// parseMoneyCents converts a decimal(12,2) string ("30.00", "42.50") back to
// integer cents. Values written by this adapter always have exactly two
// fractional digits (FormatMoney), but the parse tolerates a driver that trims
// trailing zeros ("30", "30.5") by padding/truncating to two digits. Money is
// non-negative in v11 (unsigned decimal), so no sign handling is needed.
func parseMoneyCents(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
	}
	whole, _ := strconv.ParseInt(intPart, 10, 64)
	if len(fracPart) > 2 {
		fracPart = fracPart[:2]
	}
	for len(fracPart) < 2 {
		fracPart += "0"
	}
	frac, _ := strconv.ParseInt(fracPart, 10, 64)
	return whole*100 + frac
}
