package securityprune

import (
	"context"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `access_anomaly`,
// `monitor_abnormal_access` and `ip_block` tables. The schema itself is created
// by migrations, not here; this adapter only issues the three DELETEs the
// service needs, each returning its affected-row count (v11
// Db::name(...)->where(...)->delete()). All datetime comparisons use the
// fixed-width "Y-m-d H:i:s" strings so the permanent-expiry sentinel
// (9999-12-31 23:59:59) and the age/expiry predicates are handled purely
// lexicographically, exactly like v11.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// DeleteAccessAnomalyBefore implements Store.
func (s *GormStore) DeleteAccessAnomalyBefore(ctx context.Context, before string) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		"DELETE FROM access_anomaly WHERE created_at < ?", before,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// DeleteMonitorAbnormalAccessBefore implements Store. stat_min is an epoch
// integer column, so the comparison is numeric.
func (s *GormStore) DeleteMonitorAbnormalAccessBefore(ctx context.Context, beforeUnix int64) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		"DELETE FROM monitor_abnormal_access WHERE stat_min < ?", beforeUnix,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// DeleteExpiredIPBlocksBefore implements Store: delete only rows that are both
// older than `before` and ineffective (revoked_at IS NOT NULL OR expires_at <
// now). Active rows are never touched.
func (s *GormStore) DeleteExpiredIPBlocksBefore(ctx context.Context, before, now string) (int64, error) {
	res := s.db.WithContext(ctx).Exec(
		"DELETE FROM ip_block WHERE created_at < ? AND (revoked_at IS NOT NULL OR expires_at < ?)",
		before, now,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
