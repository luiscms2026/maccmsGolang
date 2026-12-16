package quota

import (
	"context"
	"database/sql"
	"errors"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 ai_member_quota_usage and
// ai_member_quota_ledger tables (migration 20261015117701). Each guarded step
// is one raw conditional UPDATE whose RowsAffected is the concurrency mutex —
// never a read-then-write — so racing charges/refunds genuinely serialize at
// the database level. ChargeUsage runs inside Store.Transact's transaction, so
// the deduction and the ledger insert commit or roll back together.
//
// The schema itself is created by migrations (owned by the D16a task-base
// slice), not here. This adapter only expresses the Store contract over that
// column shape; its test builds a minimal synthetic schema in SQLite to prove
// the conditional-update semantics.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// EnsureUsageRow implements Store with an idempotent insert of the day row.
// MySQL uses INSERT IGNORE; SQLite (the test/offline adapter) uses the
// equivalent INSERT OR IGNORE. The insert runs OUTSIDE any transaction (see
// the Store contract).
func (s *GormStore) EnsureUsageRow(ctx context.Context, userID, day int64, updatedAt string) error {
	stmt := "INSERT IGNORE INTO ai_member_quota_usage (user_id, day, used, updated_at) VALUES (?, ?, 0, ?)"
	if s.db.Dialector.Name() == "sqlite" {
		stmt = "INSERT OR IGNORE INTO ai_member_quota_usage (user_id, day, used, updated_at) VALUES (?, ?, 0, ?)"
	}
	return s.db.WithContext(ctx).Exec(stmt, userID, day, updatedAt).Error
}

// UsedOn implements Store.
func (s *GormStore) UsedOn(ctx context.Context, userID, day int64) (int64, error) {
	var used sql.NullInt64
	err := s.db.WithContext(ctx).
		Raw("SELECT used FROM ai_member_quota_usage WHERE user_id = ? AND day = ?", userID, day).
		Row().Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return used.Int64, nil
}

// Transact implements Store. The callback runs inside a single transaction;
// an error it returns rolls the transaction back and is surfaced. ChargeUsage
// and MarkRefunded operate on the transaction-scoped connection so their
// conditional updates and the paired insert/decrement commit atomically.
func (s *GormStore) Transact(ctx context.Context, fn func(tx Tx) error) error {
	return s.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		return fn(&gormTx{db: db})
	})
}

// gormTx is the Tx view into an in-flight gorm transaction.
type gormTx struct{ db *gorm.DB }

func (t *gormTx) ChargeUsage(userID, day, amount, limit int64, updatedAt string) (bool, error) {
	res := t.db.Exec(
		"UPDATE ai_member_quota_usage SET used = used + ?, updated_at = ? WHERE user_id = ? AND day = ? AND used + ? <= ?",
		amount, updatedAt, userID, day, amount, limit,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// ledgerInsertRow is the GORM insert shape for ai_member_quota_ledger. The
// pointer fields mirror the nullable ref_type / ref_id columns; status is
// pinned to 1 (charged) via Select.
type ledgerInsertRow struct {
	ID        int64   `gorm:"primaryKey;column:id"`
	UserID    int64   `gorm:"column:user_id"`
	Day       int64   `gorm:"column:day"`
	Purpose   string  `gorm:"column:purpose"`
	Amount    int64   `gorm:"column:amount"`
	RefType   *string `gorm:"column:ref_type"`
	RefID     *string `gorm:"column:ref_id"`
	Status    int8    `gorm:"column:status"`
	CreatedAt string  `gorm:"column:created_at"`
}

// TableName pins the ai_member_quota_ledger table for Create.
func (ledgerInsertRow) TableName() string { return "ai_member_quota_ledger" }

func (t *gormTx) InsertLedger(in LedgerInput) (int64, error) {
	row := ledgerInsertRow{
		UserID:    in.UserID,
		Day:       in.Day,
		Purpose:   in.Purpose,
		Amount:    in.Amount,
		RefType:   in.RefType,
		RefID:     in.RefID,
		Status:    StatusCharged,
		CreatedAt: in.CreatedAt,
	}
	err := t.db.Select("user_id", "day", "purpose", "amount", "ref_type", "ref_id", "status", "created_at").
		Create(&row).Error
	if err != nil {
		return 0, err
	}
	return row.ID, nil
}

func (t *gormTx) FindLedger(ledgerID int64) (*Ledger, bool, error) {
	var (
		row        Ledger
		refType    sql.NullString
		refID      sql.NullString
		refundedAt sql.NullString
	)
	err := t.db.Raw(
		`SELECT id, user_id, day, purpose, amount, ref_type, ref_id, status, created_at, refunded_at
		   FROM ai_member_quota_ledger WHERE id = ?`, ledgerID,
	).Row().Scan(
		&row.ID, &row.UserID, &row.Day, &row.Purpose, &row.Amount,
		&refType, &refID, &row.Status, &row.CreatedAt, &refundedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if refType.Valid {
		row.RefType = &refType.String
	}
	if refID.Valid {
		row.RefID = &refID.String
	}
	if refundedAt.Valid {
		row.RefundedAt = &refundedAt.String
	}
	return &row, true, nil
}

func (t *gormTx) MarkRefunded(ledgerID int64, refundedAt string) (bool, error) {
	res := t.db.Exec(
		"UPDATE ai_member_quota_ledger SET status = ?, refunded_at = ? WHERE id = ? AND status = ?",
		StatusRefunded, refundedAt, ledgerID, StatusCharged,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

func (t *gormTx) RefundUsage(userID, day, amount int64, updatedAt string) error {
	res := t.db.Exec(
		`UPDATE ai_member_quota_usage
		    SET used = CASE WHEN used >= ? THEN used - ? ELSE 0 END, updated_at = ?
		  WHERE user_id = ? AND day = ?`,
		amount, amount, updatedAt, userID, day,
	)
	return res.Error
}
