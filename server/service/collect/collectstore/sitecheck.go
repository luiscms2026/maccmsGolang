package collectstore

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sitecheck"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Upsert implements sitecheck.Store: inserts a new check row or overwrites the
// existing row carrying the same url_hash, returning the row id. The uk_url_hash
// unique index collapses equivalent normalized URLs to exactly one row; on
// conflict only the health columns + url + updated_at are replaced (created_at
// and id are preserved). After the upsert the row id is re-read by url_hash so
// the returned id is correct for both the insert and the conflict paths.
func (s *Store) Upsert(ctx context.Context, row sitecheck.Row) (int64, error) {
	now := s.nowString()
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "url_hash"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"url", "check_status", "checked_at", "check_latency_ms", "check_error", "updated_at",
		}),
	}).Create(&ResourceSiteCheck{
		URLHash:        row.URLHash,
		URL:            row.URL,
		Status:         int(row.Status),
		CheckedAt:      row.CheckedAt,
		CheckLatencyMs: row.CheckLatencyMs,
		CheckError:     row.CheckError,
		CreatedAt:      now,
		UpdatedAt:      now,
	}).Error
	if err != nil {
		return 0, err
	}
	var id int64
	if err := s.db.WithContext(ctx).
		Table("resource_site_check").
		Select("id").
		Where("url_hash = ?", row.URLHash).
		Scan(&id).Error; err != nil {
		return 0, err
	}
	return id, nil
}

// FindByHash implements sitecheck.Store: returns the row for a url_hash, or
// sitecheck.ErrNotFound.
func (s *Store) FindByHash(ctx context.Context, urlHash string) (*sitecheck.Row, error) {
	var m ResourceSiteCheck
	if err := s.db.WithContext(ctx).Where("url_hash = ?", urlHash).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, sitecheck.ErrNotFound
		}
		return nil, err
	}
	row := s.siteToRow(m)
	return &row, nil
}
