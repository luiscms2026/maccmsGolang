package statrollup

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 stat_session / stat_pv /
// stat_event / stat_hour / stat_day tables using raw SQL (the tables are
// created by the ops domain's migrations, not here). UpsertHour / UpsertDay
// run the v11 DELETE+INSERT inside one transaction (GORM nests inside a
// caller's outer transaction via SAVEPOINT, mirroring v11 Db::transaction), so
// the delete and the insert commit or roll back together and the
// uk_bucket_start / uk_bucket_date unique keys stay the last line of defence
// against a duplicate row.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// Compile-time proof that GormStore satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// ComputeMetrics implements Store: four SQL aggregations over the detail tables.
//
//   - pv_count: COUNT(*) over stat_pv in [from, to);
//   - session_count / uv_count: one scan over stat_session in [from, to) with
//     COUNT(*) and COUNT(DISTINCT non-empty visitor_id) (issue #1950);
//   - bounce_session_count: stat_session in [from, to) with a correlated
//     subquery counting that session's stat_pv rows across its entire
//     lifetime, kept only when <= 1;
//   - event_counts: GROUP BY event_name over stat_event in [from, to).
func (s *GormStore) ComputeMetrics(ctx context.Context, from, to string) (Metrics, error) {
	var pv int64
	if err := s.db.WithContext(ctx).Table("stat_pv").
		Where("created_at >= ? AND created_at < ?", from, to).
		Count(&pv).Error; err != nil {
		return Metrics{}, err
	}

	var agg struct {
		SessionCount int64 `gorm:"column:session_count"`
		UvCount      int64 `gorm:"column:uv_count"`
	}
	if err := s.db.WithContext(ctx).Table("stat_session").
		Select("COUNT(*) AS session_count, COUNT(DISTINCT NULLIF(visitor_id, '')) AS uv_count").
		Where("started_at >= ? AND started_at < ?", from, to).
		Scan(&agg).Error; err != nil {
		return Metrics{}, err
	}

	var bounce int64
	if err := s.db.WithContext(ctx).Table("stat_session AS s").
		Where("s.started_at >= ? AND s.started_at < ?", from, to).
		Where("(SELECT COUNT(*) FROM stat_pv p WHERE p.session_id = s.session_id) <= 1").
		Count(&bounce).Error; err != nil {
		return Metrics{}, err
	}

	var eventRows []struct {
		EventName string `gorm:"column:event_name"`
		Cnt       int64  `gorm:"column:cnt"`
	}
	if err := s.db.WithContext(ctx).Table("stat_event").
		Select("event_name, COUNT(*) AS cnt").
		Where("created_at >= ? AND created_at < ?", from, to).
		Group("event_name").
		Scan(&eventRows).Error; err != nil {
		return Metrics{}, err
	}
	events := make(map[string]int, len(eventRows))
	for _, r := range eventRows {
		events[r.EventName] = int(r.Cnt)
	}

	return Metrics{
		PvCount:            int(pv),
		UvCount:            int(agg.UvCount),
		SessionCount:       int(agg.SessionCount),
		BounceSessionCount: int(bounce),
		EventCounts:        events,
	}, nil
}

// UpsertHour implements Store: in one transaction DELETE the existing
// stat_hour row for bucketStart, then INSERT the freshly computed row.
func (s *GormStore) UpsertHour(ctx context.Context, bucketStart string, m Metrics) error {
	return s.upsert(ctx, "stat_hour", "bucket_start", bucketStart, m)
}

// UpsertDay implements Store: in one transaction DELETE the existing stat_day
// row for bucketDate, then INSERT the freshly computed row.
func (s *GormStore) UpsertDay(ctx context.Context, bucketDate string, m Metrics) error {
	return s.upsert(ctx, "stat_day", "bucket_date", bucketDate, m)
}

// upsert runs the shared DELETE+INSERT transaction. table and bucketColumn are
// compile-time literals from within this package (never user input), and the
// values are bound as parameters, so the statements are not injectable. A SQL
// error is returned as-is (never converted into a fake success), so the caller
// fails closed.
func (s *GormStore) upsert(ctx context.Context, table, bucketColumn, bucket string, m Metrics) error {
	eventJSON, err := json.Marshal(m.EventCounts)
	if err != nil {
		return err
	}
	now := s.now().Format(DateTimeLayout)

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"DELETE FROM "+table+" WHERE "+bucketColumn+" = ?",
			bucket,
		).Error; err != nil {
			return err
		}

		return tx.Exec(
			"INSERT INTO "+table+" ("+bucketColumn+", pv_count, uv_count, session_count, bounce_session_count, event_counts, computed_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			bucket, m.PvCount, m.UvCount, m.SessionCount, m.BounceSessionCount, string(eventJSON), now, now, now,
		).Error
	})
}
