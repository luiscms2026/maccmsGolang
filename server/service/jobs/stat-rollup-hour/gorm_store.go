package statrolluphour

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `stat_session` /
// `stat_pv` / `stat_event` detail tables and the `stat_hour` / `stat_hour_dim`
// aggregates. UpsertHour runs the v11 DELETE+INSERT inside one transaction
// (GORM nests inside a caller's outer transaction via SAVEPOINT), so the dim
// delete/inserts and the aggregate delete/insert commit or roll back together
// and the uk_bucket_start / uk_bucket_dim unique keys stay the last line of
// defence against a duplicate row. The schema itself is created by migrations,
// not here.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

var _ Store = (*GormStore)(nil)

// Metrics implements Store with the v11 computeMetrics SQL: four queries —
// pv_count, (session_count, uv_count), bounce_session_count (correlated
// subquery), and event_counts grouped by event_name.
func (s *GormStore) Metrics(ctx context.Context, from, to string) (Metrics, error) {
	var m Metrics

	var pvCount int64
	if err := s.db.WithContext(ctx).Raw(
		"SELECT COUNT(*) FROM stat_pv WHERE created_at >= ? AND created_at < ?", from, to,
	).Scan(&pvCount).Error; err != nil {
		return Metrics{}, err
	}
	m.PVCount = int(pvCount)

	var agg struct {
		SessionCount int64 `gorm:"column:session_count"`
		UVCount      int64 `gorm:"column:uv_count"`
	}
	if err := s.db.WithContext(ctx).Raw(
		"SELECT COUNT(*) AS session_count, COUNT(DISTINCT NULLIF(visitor_id, '')) AS uv_count FROM stat_session WHERE started_at >= ? AND started_at < ?",
		from, to,
	).Scan(&agg).Error; err != nil {
		return Metrics{}, err
	}
	m.SessionCount = int(agg.SessionCount)
	m.UVCount = int(agg.UVCount)

	var bounce int64
	if err := s.db.WithContext(ctx).Raw(
		"SELECT COUNT(*) FROM stat_session s WHERE s.started_at >= ? AND s.started_at < ? AND (SELECT COUNT(*) FROM stat_pv p WHERE p.session_id = s.session_id) <= 1",
		from, to,
	).Scan(&bounce).Error; err != nil {
		return Metrics{}, err
	}
	m.BounceSessionCount = int(bounce)

	var rows []struct {
		EventName string `gorm:"column:event_name"`
		Cnt       int64  `gorm:"column:cnt"`
	}
	if err := s.db.WithContext(ctx).Raw(
		"SELECT event_name, COUNT(*) AS cnt FROM stat_event WHERE created_at >= ? AND created_at < ? GROUP BY event_name",
		from, to,
	).Scan(&rows).Error; err != nil {
		return Metrics{}, err
	}
	m.EventCounts = make(map[string]int, len(rows))
	for _, r := range rows {
		m.EventCounts[r.EventName] = int(r.Cnt)
	}

	return m, nil
}

// HourDims implements Store with the v11 computeHourDims SQL: one "all" row
// plus one "device" row per distinct device_type (an empty device_type maps
// to "other"), all over stat_pv LEFT JOIN stat_session in the window.
func (s *GormStore) HourDims(ctx context.Context, from, to string) ([]DimRow, error) {
	var all struct {
		PVCount      int64 `gorm:"column:pv_cnt"`
		UVCount      int64 `gorm:"column:uv_cnt"`
		SessionCount int64 `gorm:"column:session_cnt"`
	}
	if err := s.db.WithContext(ctx).Raw(
		"SELECT COUNT(*) AS pv_cnt, COUNT(DISTINCT NULLIF(p.visitor_id, '')) AS uv_cnt, COUNT(DISTINCT p.session_id) AS session_cnt FROM stat_pv p LEFT JOIN stat_session s ON s.session_id = p.session_id WHERE p.created_at >= ? AND p.created_at < ?",
		from, to,
	).Scan(&all).Error; err != nil {
		return nil, err
	}

	dims := []DimRow{{
		DimType:      "all",
		DimKey:       "",
		PVCount:      int(all.PVCount),
		UVCount:      int(all.UVCount),
		SessionCount: int(all.SessionCount),
	}}

	var devices []struct {
		DimKey       string `gorm:"column:dim_key"`
		PVCount      int64  `gorm:"column:pv_cnt"`
		UVCount      int64  `gorm:"column:uv_cnt"`
		SessionCount int64  `gorm:"column:session_cnt"`
	}
	if err := s.db.WithContext(ctx).Raw(
		"SELECT IFNULL(NULLIF(s.device_type, ''), 'other') AS dim_key, COUNT(*) AS pv_cnt, COUNT(DISTINCT NULLIF(p.visitor_id, '')) AS uv_cnt, COUNT(DISTINCT p.session_id) AS session_cnt FROM stat_pv p LEFT JOIN stat_session s ON s.session_id = p.session_id WHERE p.created_at >= ? AND p.created_at < ? GROUP BY dim_key",
		from, to,
	).Scan(&devices).Error; err != nil {
		return nil, err
	}
	for _, d := range devices {
		dims = append(dims, DimRow{
			DimType:      "device",
			DimKey:       d.DimKey,
			PVCount:      int(d.PVCount),
			UVCount:      int(d.UVCount),
			SessionCount: int(d.SessionCount),
		})
	}

	return dims, nil
}

// UpsertHour implements Store: within one transaction DELETE the existing
// stat_hour_dim rows for bucket_start, INSERT the new dim rows, DELETE the
// existing stat_hour row, INSERT the new one (v11 StatReportRollup::writeHour
// + StatRollupService::rollupHour order). event_counts is stored as JSON.
func (s *GormStore) UpsertHour(ctx context.Context, bucketStart string, metrics Metrics, dims []DimRow) error {
	now := s.now().Format(DateTimeLayout)
	eventJSON, err := json.Marshal(metrics.EventCounts)
	if err != nil {
		return err
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM stat_hour_dim WHERE bucket_start = ?", bucketStart).Error; err != nil {
			return err
		}
		for _, d := range dims {
			if err := tx.Exec(
				"INSERT INTO stat_hour_dim (bucket_start, dim_type, dim_key, pv_count, uv_count, session_count, computed_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
				bucketStart, d.DimType, d.DimKey, d.PVCount, d.UVCount, d.SessionCount, now, now, now,
			).Error; err != nil {
				return err
			}
		}

		if err := tx.Exec("DELETE FROM stat_hour WHERE bucket_start = ?", bucketStart).Error; err != nil {
			return err
		}
		return tx.Exec(
			"INSERT INTO stat_hour (bucket_start, pv_count, uv_count, session_count, bounce_session_count, event_counts, computed_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			bucketStart, metrics.PVCount, metrics.UVCount, metrics.SessionCount, metrics.BounceSessionCount, string(eventJSON), now, now, now,
		).Error
	})
}
