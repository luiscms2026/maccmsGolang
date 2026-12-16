package l2cache

import (
	"context"
	"errors"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// vodSearchRow is the GORM scan/write shape of the `vod_search` table,
// mirroring database/migrations/20260910000004_create_vod_tables.php:217-227:
// primary key search_key (char(32) ascii_bin), word, field (fixed
// CacheField, record-only), hit_count (unsigned biginteger), result_count
// (unsigned integer), result_ids (json, nullable), last_hit_at / updated_at
// (datetime, nullable). There is no surrogate id and no soft delete — expired
// rows are physically deleted by clearExpiredCache.
type vodSearchRow struct {
	SearchKey   string         `gorm:"column:search_key;primaryKey;size:32"`
	Word        string         `gorm:"column:word;size:128;not null;default:''"`
	Field       string         `gorm:"column:field;size:64;not null;default:''"`
	HitCount    int64          `gorm:"column:hit_count;not null;default:0"`
	ResultCount int            `gorm:"column:result_count;not null;default:0"`
	ResultIDs   datatypes.JSON `gorm:"column:result_ids;type:json"`
	LastHitAt   *time.Time     `gorm:"column:last_hit_at"`
	// UpdatedAt is the v11 "cache refresh time", managed explicitly by this
	// package (set on upsert, never touched on a hit increment). GORM would
	// otherwise auto-write updated_at on every Update because of the field
	// name, which would corrupt the fresh/expired boundary — so both auto
	// timestamp behaviours are disabled.
	UpdatedAt *time.Time `gorm:"column:updated_at;autoUpdateTime:false;autoCreateTime:false"`
}

// TableName pins the model to v11's vod_search table name.
func (vodSearchRow) TableName() string { return "vod_search" }

// GormStore is the GORM adapter: it binds Service to the real `vod_search`
// table. The table itself is owned by the migrations/integrator, not this
// package — this adapter only performs the documented SELECT/UPDATE/INSERT/
// delete statements.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertion that GormStore satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// Get implements Store: it reads the row for searchKey, folding
// gorm.ErrRecordNotFound into found=false. result_ids is decoded with
// DecodeResultIDs so the caller gets the ordered id list.
func (s *GormStore) Get(ctx context.Context, searchKey string) (Row, bool, error) {
	var m vodSearchRow
	err := s.db.WithContext(ctx).Where("search_key = ?", searchKey).First(&m).Error
	switch {
	case err == nil:
		return rowFromModel(&m), true, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return Row{}, false, nil
	default:
		return Row{}, false, err
	}
}

// IncrementHit implements Store: a single atomic in-place increment — the SQL
// `UPDATE vod_search SET hit_count = hit_count + 1, last_hit_at = ? WHERE
// search_key = ?`. It never reads hit_count back, so concurrent hits cannot
// lose counts (v11 Db::raw('hit_count + 1')).
func (s *GormStore) IncrementHit(ctx context.Context, searchKey string, now time.Time) error {
	return s.db.WithContext(ctx).Model(&vodSearchRow{}).
		Where("search_key = ?", searchKey).
		Updates(map[string]any{
			"hit_count":   gorm.Expr("hit_count + 1"),
			"last_hit_at": now,
		}).Error
}

// Upsert implements Store: one atomic INSERT ... ON DUPLICATE KEY UPDATE. On
// insert hit_count is the row's HitCount (1, as Service.Write builds it); on
// conflict the cache columns are overwritten with the new values and hit_count
// is incremented in place (hit_count = hit_count + 1). The OnConflict
// assignments use bound values for the cache columns and a literal expression
// for the counter, so the statement renders on both MySQL and SQLite (the
// tests) without a dialect-specific VALUES/excluded reference.
func (s *GormStore) Upsert(ctx context.Context, row Row) error {
	m := vodSearchRow{
		SearchKey:   row.SearchKey,
		Word:        row.Word,
		Field:       row.Field,
		HitCount:    row.HitCount,
		ResultCount: row.ResultCount,
		ResultIDs:   datatypes.JSON(EncodeResultIDs(row.ResultIDs)),
	}
	if !row.LastHitAt.IsZero() {
		m.LastHitAt = &row.LastHitAt
	}
	if !row.UpdatedAt.IsZero() {
		m.UpdatedAt = &row.UpdatedAt
	}

	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "search_key"}},
		DoUpdates: clause.Assignments(map[string]any{
			"word":         m.Word,
			"field":        m.Field,
			"result_count": m.ResultCount,
			"result_ids":   m.ResultIDs,
			"last_hit_at":  m.LastHitAt,
			"updated_at":   m.UpdatedAt,
			"hit_count":    gorm.Expr("hit_count + 1"),
		}),
	}).Create(&m).Error
}

// DeleteExpired implements Store: it physically deletes rows with
// updated_at <= cutoff and returns the number deleted. A NULL updated_at
// compares as NULL and is therefore not matched by `<=`, which is correct —
// clearExpiredCache only removes rows that have an updated_at on or before the
// cutoff.
func (s *GormStore) DeleteExpired(ctx context.Context, cutoff time.Time) (int64, error) {
	res := s.db.WithContext(ctx).Where("updated_at <= ?", cutoff).Delete(&vodSearchRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// rowFromModel projects a stored vod_search row into the domain Row (decoding
// result_ids and mapping nullable times to zero time).
func rowFromModel(m *vodSearchRow) Row {
	row := Row{
		SearchKey:   m.SearchKey,
		Word:        m.Word,
		Field:       m.Field,
		HitCount:    m.HitCount,
		ResultCount: m.ResultCount,
		ResultIDs:   DecodeResultIDs(string(m.ResultIDs)),
	}
	if m.LastHitAt != nil {
		row.LastHitAt = *m.LastHitAt
	}
	if m.UpdatedAt != nil {
		row.UpdatedAt = *m.UpdatedAt
	}
	return row
}
