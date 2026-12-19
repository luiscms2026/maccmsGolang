package accesslogprune

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `access_log` table using
// raw SQL (the table is created by the D15 migration, not here). The prune is
// a single `DELETE FROM access_log WHERE created_at < ?` statement, exactly
// the v11 AccessLogPruneService::prune() `where('created_at', '<', $threshold)`
// — keyed on the indexed created_at column, so no batching is needed.
//
// The threshold is formatted as DateTimeLayout ("2006-01-02 15:04:05", the
// fixed-width "Y-m-d H:i:s" the v11 date() call produces) and compared by the
// database against the datetime column. Rows with a NULL created_at never
// match `created_at < ?` (NULL < ? is NULL/false), so they survive — the same
// v11 behaviour.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// errMissingDB marks a mis-wired GormStore (nil db): it fails closed instead
// of panicking.
var errMissingDB = errors.New("accesslogprune: database not wired")

// DeleteOlderThan implements Store.
func (s *GormStore) DeleteOlderThan(ctx context.Context, threshold time.Time) (int64, error) {
	if s.db == nil {
		return 0, errMissingDB
	}
	res := s.db.WithContext(ctx).
		Exec("DELETE FROM access_log WHERE created_at < ?", threshold.Format(DateTimeLayout))
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
