package metricprune

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// dateTimeLayout is the v11 datetime format used for metric bucket_start
// (PHP date('Y-m-d H:i:s')). The cutoff is formatted in the threshold value's
// own location, matching v11's server-local `date()` semantics: bucket_start
// values are written by metric:rollup / metric:flush-minute in the same local
// wall-clock, so the string comparison is exact and location-consistent.
const dateTimeLayout = "2006-01-02 15:04:05"

// GormStore adapts Store to a *gorm.DB over the v11 metric_hour /
// metric_minute tables using raw SQL (the tables are created by migrations,
// not here). The prune matches v11 MetricPruneService::prune / pruneMinutes:
// `DELETE FROM <table> WHERE bucket_start < '<cutoff>'` (strictly less than).
//
// The cutoff is rendered as the fixed-width "Y-m-d H:i:s" text, which compares
// exactly against both the production MySQL DATETIME column and the
// VARCHAR(19)-style double used in regression tests (the same trick as v11's
// string datetimes). metric_day is deliberately absent — this command never
// deletes from it.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// DeleteHourOlderThan implements Store.
func (s *GormStore) DeleteHourOlderThan(ctx context.Context, threshold time.Time) (int64, error) {
	return s.deleteOlderThan(ctx, "metric_hour", threshold)
}

// DeleteMinuteOlderThan implements Store.
func (s *GormStore) DeleteMinuteOlderThan(ctx context.Context, threshold time.Time) (int64, error) {
	return s.deleteOlderThan(ctx, "metric_minute", threshold)
}

func (s *GormStore) deleteOlderThan(ctx context.Context, table string, threshold time.Time) (int64, error) {
	// The table name is a fixed constant from this package, never caller input,
	// so direct SQL assembly is safe.
	res := s.db.WithContext(ctx).Exec("DELETE FROM "+table+" WHERE bucket_start < ?", threshold.Format(dateTimeLayout))
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
