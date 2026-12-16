package order

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `payment_order` table.
// Insert writes exactly one status=0 row with native SQL and maps a uk_code
// unique-index collision to ErrCodeCollision (nil order), which is the signal
// Service.CreateOrder consumes to retry a fresh candidate up to MaxCodeRetry —
// the same "撞单号重试" loop v11 OrderService::insertOrderRow implements.
//
// The adapter never touches the 18-domain ledger and never changes an order's
// pay status: under A02 (payment is config-only) the only write path here is a
// status=0 insert, and paid_at is left NULL because no payment callback exists
// in this slice. The schema itself (payment_order columns, uk_code unique index
// on code) is created by migrations, not here; this adapter only maps the Go
// Order fields onto those column names.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// `payment_order` table; the migration layer owns creating it.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

var _ Store = (*GormStore)(nil)

// createdLayout is the payment_order.created_at format, mirroring v11's
// `date('Y-m-d H:i:s')` in insertOrderRow and the ledger's createdLayout.
const createdLayout = "2006-01-02 15:04:05"

// orderRow maps the v11 `payment_order` table columns
// (20260910000009_create_points_trade_tables.php). price is decimal(12,2) and
// is carried as the fixed two-decimal string so no float ever participates in
// the amount (A04/B: 禁 float 参与金额判定). remarks (json) is intentionally
// not mapped — this slice never reads or writes the internal snapshot column.
type orderRow struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64      `gorm:"column:user_id"`
	Status    int8       `gorm:"column:status"`
	Code      string     `gorm:"column:code"`
	Price     string     `gorm:"column:price"`
	Points    int64      `gorm:"column:points"`
	PayType   string     `gorm:"column:pay_type"`
	PaidAt    *time.Time `gorm:"column:paid_at"`
	CreatedAt time.Time  `gorm:"column:created_at"`
}

// TableName pins the v11 table name.
func (orderRow) TableName() string { return "payment_order" }

// toOrder converts a scanned row to the Order view.
func (r orderRow) toOrder() *Order {
	return &Order{
		ID:        r.ID,
		UserID:    r.UserID,
		Status:    r.Status,
		Code:      r.Code,
		Price:     r.Price,
		Points:    r.Points,
		PayType:   r.PayType,
		PaidAt:    r.PaidAt,
		CreatedAt: r.CreatedAt,
	}
}

// Insert implements Store: one native INSERT of a status=0 row, then a re-read
// by code to obtain the auto-increment id. A uk_code unique-index collision is
// reported as ErrCodeCollision (nil order) so the service retries; any other
// error is returned verbatim. paid_at is left NULL (A02: no payment callback).
func (s *GormStore) Insert(ctx context.Context, req InsertRequest) (*Order, error) {
	res := s.db.WithContext(ctx).Exec(
		"INSERT INTO payment_order (user_id, status, code, price, points, pay_type, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		req.UserID, int8(StatusPending), req.Code, req.Price, req.Points, req.PayType, s.now().Format(createdLayout),
	)
	if res.Error != nil {
		if isUniqueViolation(res.Error) {
			return nil, ErrCodeCollision
		}
		return nil, res.Error
	}

	var row orderRow
	if err := s.db.WithContext(ctx).Table("payment_order").Where("code = ?", req.Code).Take(&row).Error; err != nil {
		return nil, err
	}
	return row.toOrder(), nil
}

// FindByCode implements Store: load the row by code AND user_id (the owner
// scope). A code that does not exist, or exists for a different member,
// reports found=false — v11 showOrder's merged "not found / not yours" 404.
func (s *GormStore) FindByCode(ctx context.Context, code string, userID int64) (*Order, bool, error) {
	var row orderRow
	err := s.db.WithContext(ctx).Table("payment_order").
		Where("code = ? AND user_id = ?", code, userID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toOrder(), true, nil
}

// isUniqueViolation reports whether err is a primary-key / unique-index
// conflict. glebarez/sqlite translates SQLITE_CONSTRAINT_* to
// gorm.ErrDuplicatedKey when TranslateError is on; the string checks cover the
// raw driver error and the MySQL 1062 "Duplicate entry" text. payment_order's
// only unique index is uk_code (code), so any unique violation here is a code
// collision.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") ||
		strings.Contains(s, "PRIMARY KEY constraint failed") ||
		strings.Contains(s, "Duplicate entry")
}
