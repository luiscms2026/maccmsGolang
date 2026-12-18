// This file holds the GORM persistence adapter for the D18 秒杀管理/列表 admin
// slice: it implements Store against the v11 seckill / seckill_user tables, so
// the integrator wires NewService(NewGormStore(db)) once the D18 table
// migration has been registered (the ensure_tables / gorm_biz registration is
// the integrator's wiring-phase job and is deliberately outside this package's
// writable scope).
//
// Unlike the in-memory test double, this adapter is the production persistence
// path: List/Find/Create/Save map the full row (name, target_type, target_id,
// target_long, origin_points, price_points, total, sold, per_user, start_at,
// end_at, status, created_at), Save preserves the server-maintained sold /
// created_at columns, Delete/DeleteMany are physical deletes and SetStatus uses
// a conditional `status != ?` update so the returned count is the number of
// rows that actually changed on both MySQL and SQLite. The start_at/end_at
// columns are *time.Time (nullable = unbounded, matching the seckill package's
// Seckill shape) and created_at is the v11 string form "2006-01-02 15:04:05".
package seckilladmin

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// seckillRow is the GORM mapping of one `seckill` row (v11 migration
// 20260910000009_create_points_trade_tables.php:172). start_at/end_at are
// nullable (NULL = unbounded); created_at is the v11 datetime string, a plain
// string column so GORM's auto-timestamp machinery never rewrites it — the
// service owns that value. CreatedAt is normalized back to the canonical
// Y-m-d H:i:s literal in toAdminSeckill (see normalizeCreatedAt) because the
// production parseTime=true MySQL dialector scans DATETIME into a string as
// RFC3339/RFC3339Nano text.
type seckillRow struct {
	ID           int64      `gorm:"column:id;primaryKey;autoIncrement"`
	Name         string     `gorm:"column:name"`
	TargetType   string     `gorm:"column:target_type"`
	TargetID     int64      `gorm:"column:target_id"`
	TargetLong   string     `gorm:"column:target_long"`
	OriginPoints int64      `gorm:"column:origin_points"`
	PricePoints  int64      `gorm:"column:price_points"`
	Total        int64      `gorm:"column:total"`
	Sold         int64      `gorm:"column:sold"`
	PerUser      int        `gorm:"column:per_user"`
	StartAt      *time.Time `gorm:"column:start_at"`
	EndAt        *time.Time `gorm:"column:end_at"`
	Status       int        `gorm:"column:status"`
	CreatedAt    string     `gorm:"column:created_at"`
}

// TableName pins the v11 table name (GORM's convention would otherwise derive
// "seckill_rows").
func (seckillRow) TableName() string { return "seckill" }

func (r seckillRow) toAdminSeckill() AdminSeckill {
	return AdminSeckill{
		ID:           r.ID,
		Name:         r.Name,
		TargetType:   r.TargetType,
		TargetID:     r.TargetID,
		TargetLong:   r.TargetLong,
		OriginPoints: r.OriginPoints,
		PricePoints:  r.PricePoints,
		Total:        r.Total,
		Sold:         r.Sold,
		PerUser:      r.PerUser,
		StartAt:      r.StartAt,
		EndAt:        r.EndAt,
		Status:       r.Status,
		CreatedAt:    normalizeCreatedAt(r.CreatedAt),
	}
}

// normalizeCreatedAt converts one scanned seckill.created_at value to the v11
// `date('Y-m-d H:i:s')` literal the AdminSeckill.CreatedAt field documents. The
// SQLite / parseTime=false read returns that literal already; the production
// parseTime=true MySQL dialector scans a DATETIME column into a string as
// RFC3339/RFC3339Nano text (carrying the DSN loc), which is rendered back in
// its own location so the original wall-clock round-trips losslessly — fixing
// the r23-343 / r23-348 S71800 P1 where a RFC3339 value broke the
// Create/Detail/List/Update response consistency. A blank or otherwise
// unparseable value is returned unchanged.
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

func fromAdminSeckill(m AdminSeckill) seckillRow {
	return seckillRow{
		ID:           m.ID,
		Name:         m.Name,
		TargetType:   m.TargetType,
		TargetID:     m.TargetID,
		TargetLong:   m.TargetLong,
		OriginPoints: m.OriginPoints,
		PricePoints:  m.PricePoints,
		Total:        m.Total,
		Sold:         m.Sold,
		PerUser:      m.PerUser,
		StartAt:      m.StartAt,
		EndAt:        m.EndAt,
		Status:       m.Status,
		CreatedAt:    m.CreatedAt,
	}
}

// GormStore is the GORM-backed Store. It is safe for concurrent use (each
// method opens its own query on the shared *gorm.DB).
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore over db. The seckill / seckill_user tables
// must exist (the D18 migration), otherwise the methods surface the driver
// error.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// compile-time assertion that GormStore implements Store.
var _ Store = (*GormStore)(nil)

// List implements Store: every seckill row in no particular order (the service
// applies filter/sort/pagination).
func (s *GormStore) List(ctx context.Context) ([]AdminSeckill, error) {
	var rows []seckillRow
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]AdminSeckill, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toAdminSeckill())
	}
	return out, nil
}

// Find implements Store.
func (s *GormStore) Find(ctx context.Context, id int64) (*AdminSeckill, bool, error) {
	var r seckillRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	m := r.toAdminSeckill()
	return &m, true, nil
}

// Create implements Store: inserts the full row and returns it with the
// database-assigned id.
func (s *GormStore) Create(ctx context.Context, m AdminSeckill) (*AdminSeckill, error) {
	row := fromAdminSeckill(m)
	row.ID = 0 // let the database assign the auto-increment id
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	out := row.toAdminSeckill()
	return &out, nil
}

// Save implements Store: rewrites the settable columns for id and returns the
// refreshed row. sold and created_at are server-maintained and are deliberately
// not in the update map; the service supplies only the settable values (Sold
// and CreatedAt are zero in its input). A map update is used so every settable
// column — including zero/empty values — is written, matching the whole-row
// rewrite. The committed row is re-read after the update (rather than trusting
// RowsAffected, which MySQL reports as 0 for a same-value update), so a no-op
// update still returns the row and only a genuinely vanished row surfaces
// ErrAdminNotFound.
func (s *GormStore) Save(ctx context.Context, id int64, m AdminSeckill) (*AdminSeckill, error) {
	res := s.db.WithContext(ctx).Model(&seckillRow{}).Where("id = ?", id).Updates(map[string]interface{}{
		"name":          m.Name,
		"target_type":   m.TargetType,
		"target_id":     m.TargetID,
		"target_long":   m.TargetLong,
		"origin_points": m.OriginPoints,
		"price_points":  m.PricePoints,
		"total":         m.Total,
		"per_user":      m.PerUser,
		"start_at":      m.StartAt,
		"end_at":        m.EndAt,
		"status":        m.Status,
	})
	if res.Error != nil {
		return nil, res.Error
	}

	var row seckillRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAdminNotFound
	}
	if err != nil {
		return nil, err
	}
	out := row.toAdminSeckill()
	return &out, nil
}

// Delete implements Store: a single physical delete whose affected-row count
// decides not_found (0 affected rows = no such row). Two concurrent deletes of
// the same row yield exactly one success and one not_found because the DELETE
// itself is atomic.
func (s *GormStore) Delete(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Delete(&seckillRow{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrAdminNotFound
	}
	return nil
}

// DeleteMany implements Store: a physical delete of the given ids returning the
// number of rows actually deleted (absent ids simply match nothing), mirroring
// v11 SeckillService::deleteMany.
func (s *GormStore) DeleteMany(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Delete(&seckillRow{}, "id IN ?", ids)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// SetStatus implements Store: a conditional status update (`WHERE id IN ? AND
// status != ?`) so RowsAffected is the number of rows whose status actually
// changed on both MySQL and SQLite — already-at-target and absent ids are not
// counted, mirroring v11 SeckillService::setStatus.
func (s *GormStore) SetStatus(ctx context.Context, ids []int64, status int) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Model(&seckillRow{}).
		Where("id IN ? AND status != ?", ids, status).
		Update("status", status)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// CountPurchases implements Store: the number of successful seckill_user rows
// for (seckillID, userID), mirroring seckill.Store.CountPurchases.
func (s *GormStore) CountPurchases(ctx context.Context, seckillID, userID int64) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("seckill_user").
		Where("seckill_id = ? AND user_id = ?", seckillID, userID).
		Count(&n).Error
	return int(n), err
}
