package alertprune

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// createdLayout is the alert_event.created_at datetime format (v11
// date('Y-m-d H:i:s')). The cutoff is formatted to this layout and compared
// with the `<` operator, so the comparison is the same string-vs-datetime
// coercion v11 performs in `where('created_at', '<', $threshold)` — and the
// layout is lexicographically sortable, which keeps the comparison exact on
// the TEXT column the SQLite regression schema uses.
const createdLayout = "2006-01-02 15:04:05"

// eventRow is the GORM scan shape of the `alert_event` table needed for a
// conditional DELETE. Only the identity column matters; the DELETE statement
// never materializes rows, so no full-column model is required here. The
// schema itself is created by the alert slice's migrations, not by this
// package.
type eventRow struct {
	ID int64 `gorm:"column:id;primaryKey"`
}

// TableName pins the model to the v11 alert_event table name.
func (eventRow) TableName() string { return "alert_event" }

// GormStore adapts Store to a *gorm.DB over the v11 `alert_event` table. It is
// the real production handler: a single conditional DELETE
// (`DELETE FROM alert_event WHERE created_at < ?`), never a read-then-delete
// round-trip, so there is no TOCTOU window. It reports the rows affected
// exactly as the SQL engine counts them; the table is created by the alert
// slice's migrations, not here.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time proof that GormStore satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// DeleteEventsOlderThan implements Store: deletes every alert_event row whose
// created_at is strictly older than threshold and returns RowsAffected. A nil
// db fails closed (gorm returns an error from a nil handle) rather than
// panicking or reporting success.
func (s *GormStore) DeleteEventsOlderThan(ctx context.Context, threshold time.Time) (int64, error) {
	res := s.db.WithContext(ctx).
		Where("created_at < ?", threshold.Format(createdLayout)).
		Delete(&eventRow{})
	return res.RowsAffected, res.Error
}
