package share

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// shareLogRow is the GORM scan/write shape of the share_log table (migration
// 20260910000011_create_social_tables.php): bigint id, int user_id, tinyint
// mid, int rid, varchar platform/ip, date share_date, datetime created_at, with
// the per-day dedup unique key uk_user_content_day (user_id, mid, rid,
// share_date).
type shareLogRow struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    int64  `gorm:"column:user_id"`
	MID       int8   `gorm:"column:mid"`
	RID       int32  `gorm:"column:rid"`
	Platform  string `gorm:"column:platform"`
	IP        string `gorm:"column:ip"`
	ShareDate string `gorm:"column:share_date"`
	CreatedAt string `gorm:"column:created_at"`
}

// TableName pins the model to v11's share_log table name.
func (shareLogRow) TableName() string { return "share_log" }

// Store is the GORM Store adapter: it binds Service to the real share_log
// table.
type Store struct {
	db *gorm.DB
}

// NewStore returns a Store backed by db.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Compile-time assertion that Store satisfies the persistence boundary.
var _ Repository = (*Store)(nil)

// UpsertShare implements Repository: one atomic
// INSERT ... ON DUPLICATE KEY UPDATE id=id keyed on the unique
// (user_id, mid, rid, share_date). A brand-new row reports created=true
// (affected=1); a duplicate reports false (affected=0).
//
// clause.OnConflict{DoNothing:true} renders exactly v11's
// `ON DUPLICATE KEY UPDATE id=id` on MySQL (the dialect fills a no-op update of
// the primary key, whose affected-rows count is 1 for an insert and 0 for a
// set-to-current-value update), and `ON CONFLICT ... DO NOTHING` on SQLite
// (whose changes() count is likewise 1 for an insert and 0 for a skip) — so the
// same adapter yields the same created flag on both dialects. The production
// MySQL DSN does not set clientFoundRows, so RowsAffected is "changed rows",
// matching v11's affected>0 semantics.
func (s *Store) UpsertShare(ctx context.Context, row *Row) (bool, error) {
	m := shareLogRow{
		UserID:    row.UserID,
		MID:       row.MID,
		RID:       row.RID,
		Platform:  row.Platform,
		IP:        row.IP,
		ShareDate: row.ShareDate,
		CreatedAt: row.CreatedAt,
	}
	res := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "mid"}, {Name: "rid"}, {Name: "share_date"}},
		DoNothing: true,
	}).Create(&m)
	if res.Error != nil {
		return false, res.Error
	}
	row.ID = m.ID
	return res.RowsAffected > 0, nil
}

// List implements Repository: one COUNT plus one page query (created_at desc, id
// desc) with each filter applied only when its pointer is non-nil (v11
// adminList's conditional where clauses). Page is 1-based; PerPage is already
// normalized by Service.
func (s *Store) List(ctx context.Context, q ListQuery) ([]Row, int, error) {
	var total int64
	if err := shareLogQuery(s.db.WithContext(ctx), q).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []shareLogRow
	if err := shareLogQuery(s.db.WithContext(ctx), q).
		Order("created_at DESC").
		Order("id DESC").
		Offset((q.Page - 1) * q.PerPage).
		Limit(q.PerPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	out := make([]Row, 0, len(rows))
	for i := range rows {
		out = append(out, toRow(&rows[i]))
	}
	return out, int(total), nil
}

// DeleteByIDs implements Repository: a physical DELETE ... WHERE id IN (...). An
// empty ids is a no-op (the service already guards this, but the store stays
// defensive).
func (s *Store) DeleteByIDs(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Delete(&shareLogRow{}, "id IN ?", ids)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// DeleteByFilters implements Repository: a physical DELETE guarded by id>0 (so empty
// filters clear the whole table — v11 adminDelete's恒带条件), with each filter
// applied only when its pointer is non-nil.
func (s *Store) DeleteByFilters(ctx context.Context, f DeleteFilters) (int, error) {
	qq := s.db.WithContext(ctx).Model(&shareLogRow{}).Where("id > ?", 0)
	if f.MID != nil {
		qq = qq.Where("mid = ?", *f.MID)
	}
	if f.RID != nil {
		qq = qq.Where("rid = ?", *f.RID)
	}
	if f.UserID != nil {
		qq = qq.Where("user_id = ?", *f.UserID)
	}
	if f.Platform != nil && *f.Platform != "" {
		qq = qq.Where("platform = ?", *f.Platform)
	}
	res := qq.Delete(&shareLogRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// shareLogQuery builds the share_log filter query for a list (and its count),
// mirroring v11 adminList's conditional where clauses.
func shareLogQuery(db *gorm.DB, q ListQuery) *gorm.DB {
	qq := db.Model(&shareLogRow{})
	if q.MID != nil {
		qq = qq.Where("mid = ?", *q.MID)
	}
	if q.RID != nil {
		qq = qq.Where("rid = ?", *q.RID)
	}
	if q.UserID != nil {
		qq = qq.Where("user_id = ?", *q.UserID)
	}
	if q.Platform != nil && *q.Platform != "" {
		qq = qq.Where("platform = ?", *q.Platform)
	}
	return qq
}

// toRow projects a stored share_log row into the domain Row.
func toRow(r *shareLogRow) Row {
	return Row{
		ID:        r.ID,
		UserID:    r.UserID,
		MID:       r.MID,
		RID:       r.RID,
		Platform:  r.Platform,
		IP:        r.IP,
		ShareDate: r.ShareDate,
		CreatedAt: r.CreatedAt,
	}
}
