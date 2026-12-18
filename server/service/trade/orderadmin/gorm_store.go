package orderadmin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `payment_order` table.
// The schema (columns, uk_code, idx_user_time, idx_status_time) is created by
// migrations, not here (20260910000009_create_points_trade_tables.php); this
// adapter only maps the Go Order fields onto those column names and performs
// the list/detail/hard-delete reads and writes. It never touches the 18-domain
// ledger and never changes an order's pay status — this slice is admin read +
// physical delete only.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// `payment_order` table; the migration layer owns creating it.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// orderRow maps the v11 `payment_order` columns. price is carried as the fixed
// two-decimal string (no float), and remarks is the raw JSON column text
// (nullable) decoded in toOrder.
type orderRow struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64      `gorm:"column:user_id"`
	Status    int8       `gorm:"column:status"`
	Code      string     `gorm:"column:code"`
	Price     string     `gorm:"column:price"`
	Points    int64      `gorm:"column:points"`
	PayType   string     `gorm:"column:pay_type"`
	PaidAt    *time.Time `gorm:"column:paid_at"`
	Remarks   *string    `gorm:"column:remarks"`
	CreatedAt *time.Time `gorm:"column:created_at"`
}

// TableName pins the v11 table name.
func (orderRow) TableName() string { return "payment_order" }

func (r orderRow) toOrder() *Order {
	o := &Order{
		ID:      r.ID,
		UserID:  r.UserID,
		Status:  r.Status,
		Code:    r.Code,
		Price:   r.Price,
		Points:  r.Points,
		PayType: r.PayType,
		Remarks: decodeRemarks(r.Remarks),
	}
	if r.PaidAt != nil {
		t := *r.PaidAt
		o.PaidAt = &t
	}
	if r.CreatedAt != nil {
		o.CreatedAt = *r.CreatedAt
	}
	return o
}

// ListAdmin implements Store: all orders ordered `id desc`, optional
// status/pay_type/user_id filters and a code LIKE with escaped wildcards, plus
// the date range mapped onto created_at (v11 appends " 00:00:00"/" 23:59:59").
func (s *GormStore) ListAdmin(ctx context.Context, f Filter, page, perPage int) ([]Order, int64, error) {
	base := s.db.WithContext(ctx).Table("payment_order")
	if f.Status != nil {
		base = base.Where("status = ?", *f.Status)
	}
	if f.PayType != "" {
		base = base.Where("pay_type = ?", f.PayType)
	}
	if f.UserID != 0 {
		base = base.Where("user_id = ?", f.UserID)
	}
	if f.Code != "" {
		base = base.Where("code LIKE ?", "%"+escapeLike(f.Code)+"%")
	}
	if f.StartDate != "" {
		base = base.Where("created_at >= ?", f.StartDate+" 00:00:00")
	}
	if f.EndDate != "" {
		base = base.Where("created_at <= ?", f.EndDate+" 23:59:59")
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []orderRow
	if err := base.
		Order("id desc").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Order, 0, len(rows))
	for i := range rows {
		items = append(items, *rows[i].toOrder())
	}
	return items, total, nil
}

// FindAdmin implements Store: load the row by id (admin view). A missing id
// reports found=false.
func (s *GormStore) FindAdmin(ctx context.Context, id int64) (*Order, bool, error) {
	var row orderRow
	err := s.db.WithContext(ctx).Table("payment_order").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toOrder(), true, nil
}

// DeleteMany implements Store: hard-delete the ids, return the actual deleted
// count (missing ids ignored).
func (s *GormStore) DeleteMany(ctx context.Context, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Table("payment_order").Where("id IN ?", ids).Delete(&orderRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// DeleteAll implements Store: physically removes every row in bounded batches
// (v11 BatchDeleteTarget::ALL_CHUNK = 5000) and returns the rows affected.
func (s *GormStore) DeleteAll(ctx context.Context) (int64, error) {
	var total int64
	for {
		var ids []int64
		if err := s.db.WithContext(ctx).
			Table("payment_order").
			Select("id").
			Order("id asc").
			Limit(allChunk).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			break
		}
		res := s.db.WithContext(ctx).Table("payment_order").Where("id IN ?", ids).Delete(&orderRow{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if len(ids) < allChunk {
			break
		}
	}
	return total, nil
}

// escapeLike escapes the LIKE wildcard characters (`\`/`%`/`_`) so the search
// term matches literally, mirroring v11's addcslashes under MySQL's default
// `\` escape character.
func escapeLike(value string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(value)
}

// decodeRemarks parses the payment_order.remarks JSON object column back into
// a map; NULL/empty/`null`/non-object yields nil (v11 stores either a JSON
// object snapshot or NULL). Integral JSON numbers decode as int64 (not
// float64) via UseNumber + normalization, so a stored snapshot round-trips to
// stable Go types.
func decodeRemarks(s *string) map[string]any {
	if s == nil || *s == "" || *s == "null" {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(*s))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil || m == nil {
		return nil
	}
	return normalizeJSONNumbers(m).(map[string]any)
}

// normalizeJSONNumbers converts integral json.Number values to int64 (and
// non-integral ones to float64) throughout a decoded JSON object.
func normalizeJSONNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		if f, err := t.Float64(); err == nil {
			return f
		}
		return t.String()
	case map[string]any:
		for k, e := range t {
			t[k] = normalizeJSONNumbers(e)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = normalizeJSONNumbers(e)
		}
		return t
	default:
		return v
	}
}
