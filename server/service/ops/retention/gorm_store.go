package retention

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `stat_session` and
// `stat_retention` tables. UpsertCell runs the v11 DELETE+INSERT inside one
// transaction (GORM nests inside a caller's outer transaction via SAVEPOINT,
// mirroring v11 Db::transaction), so the delete and the insert commit or roll
// back together and the uk_cohort_type_interval unique key stays the last line
// of defence against a duplicate row. The schema itself is created by
// migrations, not here.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

var _ Store = (*GormStore)(nil)

// DistinctVisitors implements Store: one GROUP BY query over stat_session,
// returning the distinct (ip_truncated, device_category) identities whose
// started_at is in [from, to).
func (s *GormStore) DistinctVisitors(ctx context.Context, from, to string) (map[VisitorKey]struct{}, error) {
	var rows []VisitorKey
	err := s.db.WithContext(ctx).
		Table("stat_session").
		Select("ip_truncated", "device_category").
		Where("started_at >= ? AND started_at < ?", from, to).
		Group("ip_truncated, device_category").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	set := make(map[VisitorKey]struct{}, len(rows))
	for _, r := range rows {
		set[r] = struct{}{}
	}
	return set, nil
}

// UpsertCell implements Store: within one transaction DELETE the existing
// (cohort_date, cohort_type, interval_days) row, then INSERT the new one.
// retention_rate is deliberately not persisted — v11 stores only the two
// counts and computes the rate at read time.
func (s *GormStore) UpsertCell(ctx context.Context, cell Cell) error {
	now := s.now().Format(DateTimeLayout)

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"DELETE FROM stat_retention WHERE cohort_date = ? AND cohort_type = ? AND interval_days = ?",
			cell.CohortDate, cell.CohortType, cell.IntervalDays,
		).Error; err != nil {
			return err
		}

		return tx.Exec(
			"INSERT INTO stat_retention (cohort_date, cohort_type, interval_days, cohort_size, returned_count, computed_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			cell.CohortDate, cell.CohortType, cell.IntervalDays, cell.CohortSize, cell.ReturnedCount, now, now, now,
		).Error
	})
}
