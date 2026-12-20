package notifyprune

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/prune"
	"gorm.io/gorm"
)

// timeLayout is the `notify.created_at` datetime format used by v11
// (date('Y-m-d H:i:s'); identical to notify/message.TimeLayout). The GORM
// adapter compares created_at against a threshold formatted in this fixed-width
// layout, so string comparison is chronological for both the SQLite TEXT column
// in tests and the MySQL DATETIME column in production.
const timeLayout = "2006-01-02 15:04:05"

// errMissingDB marks a GormStore built over a nil *gorm.DB: it fails closed
// instead of panicking on the first query.
var errMissingDB = errors.New("notify:prune: gorm store: nil database (missing dependency)")

// GormStore adapts prune.Store to a *gorm.DB over the v11 `notify` /
// `notify_read` tables. It never AutoMigrates — the schema is owned by the D12
// notify migration (database/migrations/20260910000010_create_notify_tables.php),
// and the model structs below only map the columns this slice reads/deletes.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertion that GormStore satisfies the prune persistence
// boundary, so a mis-wiring fails at build time rather than at the first run.
var _ prune.Store = (*GormStore)(nil)

// notifyRow maps the `notify` table for the DELETE ... WHERE created_at < ?
// statement. Only the identity columns are declared; the created_at filter is a
// raw WHERE fragment, so no created_at field is needed here.
type notifyRow struct {
	ID     int64 `gorm:"column:id;primaryKey"`
	UserID int64 `gorm:"column:user_id"`
}

// TableName returns the v11 notify table name.
func (notifyRow) TableName() string { return "notify" }

// notifyReadRow maps the `notify_read` table (composite primary key
// (user_id, notify_id)) for the cascade DELETE ... WHERE notify_id IN ?.
type notifyReadRow struct {
	UserID   int64 `gorm:"column:user_id;primaryKey"`
	NotifyID int64 `gorm:"column:notify_id;primaryKey"`
}

// TableName returns the v11 notify_read table name.
func (notifyReadRow) TableName() string { return "notify_read" }

// ExpiredBroadcastIDs implements prune.Store: the broadcast ids (user_id=0)
// whose created_at is strictly older than threshold, ascending by id (v11
// `where user_id=0 AND created_at < threshold` column('id')).
func (s *GormStore) ExpiredBroadcastIDs(ctx context.Context, threshold time.Time) ([]int64, error) {
	if s.db == nil {
		return nil, errMissingDB
	}
	var ids []int64
	err := s.db.WithContext(ctx).
		Table("notify").
		Where("user_id = ? AND created_at < ?", 0, threshold.Format(timeLayout)).
		Order("id ASC").
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// DeleteReadsByNotifies implements prune.Store: removes every notify_read row
// whose notify_id is in notifyIDs (the broadcast cascade that keeps notify_read
// from becoming orphans), returning the rows affected. An empty notifyIDs is a
// no-op.
func (s *GormStore) DeleteReadsByNotifies(ctx context.Context, notifyIDs []int64) (int64, error) {
	if s.db == nil {
		return 0, errMissingDB
	}
	if len(notifyIDs) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("notify_id IN ?", notifyIDs).Delete(&notifyReadRow{})
	return res.RowsAffected, res.Error
}

// DeleteNotifyOlderThan implements prune.Store: physically removes every notify
// row (broadcast and targeted alike) whose created_at is strictly older than
// threshold, returning the rows affected.
func (s *GormStore) DeleteNotifyOlderThan(ctx context.Context, threshold time.Time) (int64, error) {
	if s.db == nil {
		return 0, errMissingDB
	}
	res := s.db.WithContext(ctx).
		Where("created_at < ?", threshold.Format(timeLayout)).
		Delete(&notifyRow{})
	return res.RowsAffected, res.Error
}
