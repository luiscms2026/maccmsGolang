package metricquery

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 metric_minute /
// metric_hour / metric_day tables using raw SQL (the tables are created by
// migrations, not here). The windowing matches v11 MetricQueryService::
// selectRows: minute/hour filter bucket_start in [from 00:00:00,
// to+1day 00:00:00), day filters bucket_date in [from, to]. Rows come back
// ordered by bucket then tag.
//
// Bucket format: the v11 tables store bucket_start as a real DATETIME and
// bucket_date as a real DATE (migrations 20260921000201 /
// 20260921000202 / 20261008605001), not the VARCHAR(19) double other ops
// adapters use. With the production parseTime=true MySQL dialector the driver
// hands database/sql a time.Time, which is re-rendered as RFC3339/RFC3339Nano
// text when scanned into a string column (the wave-9 S41203 P1 class). The
// read path therefore normalizes whatever the driver returns back into the v11
// fixed-width text "Y-m-d H:i:s" / "Y-m-d", so the output never depends on the
// dialector's parseTime setting.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// SelectRows implements Store.
func (s *GormStore) SelectRows(ctx context.Context, granularity, metric, from, to string, tag *string) ([]Row, error) {
	table, column := tableForGranularity(granularity)

	q := s.db.WithContext(ctx).
		Table(table).
		Select(column+" AS bucket, tag, event_count, sum_value, max_value, min_value").
		Where("metric = ?", metric)

	if granularity == GranularityDay {
		q = q.Where(column+" >= ?", from).Where(column+" <= ?", to)
	} else {
		q = q.Where(column+" >= ?", from+" 00:00:00").Where(column+" < ?", nextDay(to)+" 00:00:00")
	}
	if tag != nil {
		q = q.Where("tag = ?", *tag)
	}
	q = q.Order(column + " ASC").Order("tag ASC")

	var rows []Row
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Bucket = normalizeBucket(granularity, rows[i].Bucket)
	}
	return rows, nil
}

// tableForGranularity maps a normalized granularity to its pre-aggregated
// table and bucket column (v11 selectRows match). granularity must already be
// "minute"/"hour"/"day".
func tableForGranularity(granularity string) (table, column string) {
	switch granularity {
	case GranularityMinute:
		return "metric_minute", "bucket_start"
	case GranularityHour:
		return "metric_hour", "bucket_start"
	default:
		return "metric_day", "bucket_date"
	}
}

// bucketFormat returns the v11 fixed-width text layout for a granularity's
// bucket column: "Y-m-d H:i:s" for minute/hour (bucket_start) and "Y-m-d" for
// day (bucket_date).
func bucketFormat(granularity string) string {
	if granularity == GranularityDay {
		return DateLayout
	}
	return DateTimeLayout
}

// normalizeBucket converts a bucket value read from the store into the v11
// fixed-width text form. Two sources must converge on the same output:
//
//   - parseTime=false MySQL (and the SQLite regression schema) return the bare
//     v11 literal "Y-m-d H:i:s" / "Y-m-d" — accepted verbatim.
//   - parseTime=true MySQL returns the DATETIME/DATE as a time.Time, which
//     database/sql re-renders as RFC3339/RFC3339Nano (e.g. "2026-01-01T10:00:00Z")
//     when the scan destination is a string column (the wave-9 S41203 P1 class,
//     same as msgstore.parseTimeText). These are parsed and re-rendered in the
//     location the driver already embedded in the string, preserving the naive
//     wall-clock datetime the bucket label carries.
//
// Anything else passes through unchanged so a NULL/blank/unexpected value can
// never crash the read path.
func normalizeBucket(granularity, raw string) string {
	layout := bucketFormat(granularity)
	if raw == "" {
		return raw
	}
	if _, err := time.Parse(layout, raw); err == nil {
		return raw
	}
	for _, l := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(l, raw); err == nil {
			return t.Format(layout)
		}
	}
	return raw
}
