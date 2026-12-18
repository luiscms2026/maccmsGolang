// This file holds the GORM persistence adapter for the D18 优惠券后台 CRUD
// admin slice: it implements Store against the v11 coupon / coupon_user tables,
// so the integrator wires NewService(NewGormStore(db)) once the D18 table
// migration has been registered (the ensure_tables / gorm_biz registration is
// the integrator's wiring-phase job and is deliberately outside this package's
// writable scope).
//
// Unlike the in-memory test double in admin_test.go, this adapter is the
// production persistence path: List/Find/Create/Save map the full row (name,
// type, value, min_price, scene, target, total, received, used, per_user,
// start_at, end_at, status, created_at), Save preserves the server-maintained
// received / used / created_at columns, and Delete runs the existence check,
// the coupon_user reference check and the delete in a single transaction —
// exactly the atomicity the Store contract requires. DeleteMany applies the
// same reference rule with a single NOT EXISTS delete so referenced coupons
// are never orphaned. value/min_price are the decimal(10,2) column strings;
// target is the nullable JSON column (nil = unlimited); start_at/end_at are
// nullable *time.Time and created_at is the v11 string form
// "2006-01-02 15:04:05".
package couponadmin

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// couponRow is the GORM mapping of one `coupon` row (v11 migration
// 20260910000009_create_points_trade_tables.php:139-157). value/min_price are
// the decimal(10,2) column strings exactly as stored; target is nullable (nil =
// unlimited/NULL); start_at/end_at are nullable (NULL = unbounded); created_at
// is the v11 datetime string, a plain string column so GORM's auto-timestamp
// machinery never rewrites it — the service owns that value. CreatedAt is
// normalized back to the canonical Y-m-d H:i:s literal in toAdminCoupon (see
// normalizeCreatedAt) because the production parseTime=true MySQL dialector
// scans DATETIME into a string as RFC3339/RFC3339Nano text.
type couponRow struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement"`
	Name      string     `gorm:"column:name"`
	Type      string     `gorm:"column:type"`
	Value     string     `gorm:"column:value"`
	MinPrice  string     `gorm:"column:min_price"`
	Scene     string     `gorm:"column:scene"`
	Target    *string    `gorm:"column:target"`
	Total     int64      `gorm:"column:total"`
	Received  int64      `gorm:"column:received"`
	Used      int64      `gorm:"column:used"`
	PerUser   int        `gorm:"column:per_user"`
	StartAt   *time.Time `gorm:"column:start_at"`
	EndAt     *time.Time `gorm:"column:end_at"`
	Status    int        `gorm:"column:status"`
	CreatedAt string     `gorm:"column:created_at"`
}

// TableName pins the v11 table name (GORM's convention would otherwise derive
// "coupon_rows").
func (couponRow) TableName() string { return "coupon" }

func (r couponRow) toAdminCoupon() AdminCoupon {
	target := ""
	if r.Target != nil {
		target = *r.Target
	}
	return AdminCoupon{
		ID:        r.ID,
		Name:      r.Name,
		Type:      r.Type,
		Value:     r.Value,
		MinPrice:  r.MinPrice,
		Scene:     r.Scene,
		Target:    target,
		Total:     r.Total,
		Received:  r.Received,
		Used:      r.Used,
		PerUser:   r.PerUser,
		StartAt:   r.StartAt,
		EndAt:     r.EndAt,
		Status:    r.Status,
		CreatedAt: normalizeCreatedAt(r.CreatedAt),
	}
}

func fromAdminCoupon(m AdminCoupon) couponRow {
	var target *string
	if m.Target != "" {
		t := m.Target
		target = &t
	}
	return couponRow{
		ID:        m.ID,
		Name:      m.Name,
		Type:      m.Type,
		Value:     m.Value,
		MinPrice:  m.MinPrice,
		Scene:     m.Scene,
		Target:    target,
		Total:     m.Total,
		Received:  m.Received,
		Used:      m.Used,
		PerUser:   m.PerUser,
		StartAt:   m.StartAt,
		EndAt:     m.EndAt,
		Status:    m.Status,
		CreatedAt: m.CreatedAt,
	}
}

// normalizeCreatedAt converts one scanned coupon.created_at value to the v11
// `date('Y-m-d H:i:s')` literal the AdminCoupon.CreatedAt field documents. The
// SQLite / parseTime=false read returns that literal already; the production
// parseTime=true MySQL dialector scans a DATETIME column into a string as
// RFC3339/RFC3339Nano text, which is rendered back in its own location so the
// original wall-clock round-trips losslessly. A blank or otherwise unparseable
// value is returned unchanged.
func normalizeCreatedAt(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(datetimeLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(datetimeLayout)
		}
	}
	return s
}

// GormStore is the GORM-backed Store. It is safe for concurrent use (each
// method opens its own query/tx on the shared *gorm.DB).
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore over db. The coupon / coupon_user tables
// must exist (the D18 migration), otherwise the methods surface the driver
// error.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// compile-time assertion that GormStore implements Store.
var _ Store = (*GormStore)(nil)

// List implements Store: every coupon row in no particular order (the service
// applies filter/sort/pagination).
func (s *GormStore) List(ctx context.Context) ([]AdminCoupon, error) {
	var rows []couponRow
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]AdminCoupon, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toAdminCoupon())
	}
	return out, nil
}

// Find implements Store.
func (s *GormStore) Find(ctx context.Context, id int64) (*AdminCoupon, bool, error) {
	var r couponRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	m := r.toAdminCoupon()
	return &m, true, nil
}

// Create implements Store: inserts the full row and returns it with the
// database-assigned id.
func (s *GormStore) Create(ctx context.Context, m AdminCoupon) (*AdminCoupon, error) {
	row := fromAdminCoupon(m)
	row.ID = 0 // let the database assign the auto-increment id
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	out := row.toAdminCoupon()
	return &out, nil
}

// Save implements Store: rewrites the settable columns for id and returns the
// refreshed row. received, used and created_at are server-maintained and are
// deliberately not in the update map; the service supplies only the settable
// values (Received/Used/CreatedAt are zero in its input). A map update is used
// so every settable column — including zero/empty values and a NULL target — is
// written, matching the whole-row rewrite. The committed row is re-read after
// the update (rather than trusting RowsAffected, which MySQL reports as 0 for a
// same-value update), so a no-op update still returns the row and only a
// genuinely vanished row surfaces ErrAdminNotFound.
func (s *GormStore) Save(ctx context.Context, id int64, m AdminCoupon) (*AdminCoupon, error) {
	var target any
	if m.Target != "" {
		target = m.Target
	}
	res := s.db.WithContext(ctx).Model(&couponRow{}).Where("id = ?", id).Updates(map[string]any{
		"name":      m.Name,
		"type":      m.Type,
		"value":     m.Value,
		"min_price": m.MinPrice,
		"scene":     m.Scene,
		"target":    target,
		"total":     m.Total,
		"per_user":  m.PerUser,
		"start_at":  m.StartAt,
		"end_at":    m.EndAt,
		"status":    m.Status,
	})
	if res.Error != nil {
		return nil, res.Error
	}

	var row couponRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAdminNotFound
	}
	if err != nil {
		return nil, err
	}
	out := row.toAdminCoupon()
	return &out, nil
}

// Delete implements Store atomically: one transaction locks the coupon row
// (SELECT ... FOR UPDATE — emitted on MySQL; the SQLite dialector strips it
// while still serializing writers through its own write lock), then performs
// the coupon_user reference check and the delete. The row lock makes two
// concurrent deletes of the same row serialize to "exactly one success, one
// not_found", and keeps the existence check, the reference check and the delete
// one unit of work. A full serialization against a *concurrent claim insert*
// additionally needs a foreign key on coupon_user.coupon_id, which the D18
// migration owns — out of this package's writable scope — so that residual race
// is documented, not silently claimed closed.
func (s *GormStore) Delete(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockRow couponRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).Take(&lockRow).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return ErrAdminNotFound
		case err != nil:
			return err
		}

		var refs int64
		if err := tx.Table("coupon_user").Where("coupon_id = ?", id).Count(&refs).Error; err != nil {
			return err
		}
		if refs > 0 {
			return ErrCouponInUse
		}

		return tx.Where("id = ?", id).Delete(&couponRow{}).Error
	})
}

// DeleteMany implements Store: a single physical delete restricted to the rows
// not referenced by coupon_user (NOT EXISTS), returning the number of rows
// actually deleted. Absent ids and referenced ids match nothing (or are excluded)
// and are therefore skipped, so a coupon_user row is never orphaned — the same
// reference rule as Delete, applied to a batch.
func (s *GormStore) DeleteMany(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).
		Where("id IN ?", ids).
		Where("NOT EXISTS (SELECT 1 FROM coupon_user WHERE coupon_user.coupon_id = coupon.id)").
		Delete(&couponRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}
