package metricseries

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 metric_minute /
// metric_hour tables using raw SQL (the tables are created by migrations, not
// here). The exact-(metric,tag) matching and the bucket_start window
// [fromUnix, toUnix] (unix seconds, inclusive both ends) mirror v11
// MetricSeriesService::fetch: the PHP side queries metric IN (...) AND tag IN
// (...) and then keeps only the exact metric|tag pairs client-side; this
// adapter encodes the exact pairs directly in the WHERE clause, which is
// equivalent.
//
// Bucket conversion: bucket_start is a real DATETIME in the v11 schema. With
// parseTime=true MySQL the driver hands database/sql a time.Time re-rendered as
// RFC3339/RFC3339Nano when scanned into a string; with parseTime=false it stays
// the bare "Y-m-d H:i:s". parseBucketUnix normalises both to unix seconds in the
// location the value already carries (time.Local for the naive literal),
// mirroring v11 strtotime(bucket_start), so the bucket key lines up with the
// pure-unix axis the service builds.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// DateTimeLayout mirrors v11 date('Y-m-d H:i:s').
const DateTimeLayout = "2006-01-02 15:04:05"

// gormRow is the raw scan shape; bucket_start is scanned as text and converted
// to unix seconds afterwards.
type gormRow struct {
	Metric      string   `gorm:"column:metric"`
	Tag         string   `gorm:"column:tag"`
	BucketStart string   `gorm:"column:bucket_start"`
	EventCount  int64    `gorm:"column:event_count"`
	SumValue    *float64 `gorm:"column:sum_value"`
	MaxValue    *float64 `gorm:"column:max_value"`
	MinuteCount *int64   `gorm:"column:minute_count"`
}

// SelectRows implements Store.
func (s *GormStore) SelectRows(ctx context.Context, granularity string, pairs []Pair, fromUnix, toUnix int64) ([]Row, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	table := "metric_minute"
	cols := "metric, tag, bucket_start, event_count, sum_value, max_value"
	if granularity == GranularityHour {
		table = "metric_hour"
		cols += ", minute_count"
	}

	fromStr := time.Unix(fromUnix, 0).In(time.Local).Format(DateTimeLayout)
	toStr := time.Unix(toUnix, 0).In(time.Local).Format(DateTimeLayout)

	var cond strings.Builder
	args := make([]interface{}, 0, len(pairs)*2+2)
	for i, p := range pairs {
		if i > 0 {
			cond.WriteString(" OR ")
		}
		cond.WriteString("(metric = ? AND tag = ?)")
		args = append(args, p.Metric, p.Tag)
	}

	var raw []gormRow
	if err := s.db.WithContext(ctx).
		Table(table).
		Select(cols).
		Where("("+cond.String()+")", args...).
		Where("bucket_start >= ?", fromStr).
		Where("bucket_start <= ?", toStr).
		Order("bucket_start ASC").
		Scan(&raw).Error; err != nil {
		return nil, err
	}

	rows := make([]Row, 0, len(raw))
	for _, r := range raw {
		rows = append(rows, Row{
			Metric:      r.Metric,
			Tag:         r.Tag,
			BucketUnix:  parseBucketUnix(r.BucketStart),
			EventCount:  r.EventCount,
			SumValue:    r.SumValue,
			MaxValue:    r.MaxValue,
			MinuteCount: r.MinuteCount,
		})
	}
	return rows, nil
}

// parseBucketUnix converts a bucket_start value read from the store to unix
// seconds. Two sources must converge: the bare "Y-m-d H:i:s" literal
// (parseTime=false) is parsed in time.Local (mirroring PHP strtotime), and the
// RFC3339/RFC3339Nano text a parseTime=true driver re-renders is parsed with its
// embedded offset. Anything else yields 0 (a bucket that can never match the
// positive axis, so it is effectively dropped).
func parseBucketUnix(raw string) int64 {
	if raw == "" {
		return 0
	}
	if t, err := time.ParseInLocation(DateTimeLayout, raw, time.Local); err == nil {
		return t.Unix()
	}
	for _, l := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(l, raw); err == nil {
			return t.Unix()
		}
	}
	return 0
}
