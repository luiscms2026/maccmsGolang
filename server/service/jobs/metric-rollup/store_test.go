package metricrollup

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// metricDDL mirrors the v11 metric_minute / metric_hour / metric_day shapes
// (migrations 20260921000201/20260921000202/20261008605001 + 20261003000301 +
// 20261010743001): unique key on (metric, tag, bucket), nullable sum/max/min,
// minute_count on hour/day, computed_at/created_at/updated_at on hour/day,
// created_at only on minute. SQLite stores bucket/text columns as TEXT.
var metricDDL = []string{
	`CREATE TABLE metric_minute (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_start TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL,
		max_value REAL,
		min_value REAL,
		created_at TEXT NOT NULL,
		UNIQUE (metric, tag, bucket_start)
	)`,
	`CREATE TABLE metric_hour (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_start TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL,
		max_value REAL,
		min_value REAL,
		minute_count INTEGER,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE (metric, tag, bucket_start)
	)`,
	`CREATE TABLE metric_day (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_date TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL,
		max_value REAL,
		min_value REAL,
		minute_count INTEGER,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE (metric, tag, bucket_date)
	)`,
}

func openMetricStore(t *testing.T) *GormStore {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "metric.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range metricDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return NewGormStore(db)
}

func countRows(t *testing.T, db *gorm.DB, table, where string, args ...interface{}) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestGormStoreReplaceHour(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	rows := []HourRow{
		{Metric: "http_request", Tag: "GET /", EventCount: 3, SumValue: fp(1.5), MinuteCount: 2},
		{Metric: "http_error", Tag: "", EventCount: 1, MinuteCount: 1},
	}
	if err := s.ReplaceHour(ctx, "2026-01-01 10:00:00", rows); err != nil {
		t.Fatalf("ReplaceHour error = %v", err)
	}
	if got := countRows(t, s.db, "metric_hour", "bucket_start = ?", "2026-01-01 10:00:00"); got != 2 {
		t.Fatalf("rows = %d, want 2", got)
	}
}

func TestGormStoreReplaceHourDeletesOld(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	if err := s.ReplaceHour(ctx, "2026-01-01 10:00:00", []HourRow{
		{Metric: "old_metric", Tag: "", EventCount: 9, MinuteCount: 1},
	}); err != nil {
		t.Fatalf("seed error = %v", err)
	}
	if err := s.ReplaceHour(ctx, "2026-01-01 10:00:00", []HourRow{
		{Metric: "new_metric", Tag: "", EventCount: 4, MinuteCount: 1},
	}); err != nil {
		t.Fatalf("replace error = %v", err)
	}
	if got := countRows(t, s.db, "metric_hour", "bucket_start = ?", "2026-01-01 10:00:00"); got != 1 {
		t.Fatalf("rows = %d, want 1 (old row deleted)", got)
	}
	var metric string
	if err := s.db.Table("metric_hour").Where("bucket_start = ?", "2026-01-01 10:00:00").Pluck("metric", &metric).Error; err != nil {
		t.Fatalf("pluck: %v", err)
	}
	if metric != "new_metric" {
		t.Fatalf("metric = %q, want new_metric", metric)
	}
}

func TestGormStoreReplaceBucket(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	rows := []MinuteRow{
		{Metric: "http_request", Tag: "GET /", BucketStart: "2026-01-01 10:05:00", EventCount: 3, SumValue: fp(1.5)},
		{Metric: "http_error", Tag: "", BucketStart: "2026-01-01 10:05:00", EventCount: 1},
	}
	if err := s.ReplaceBucket(ctx, "2026-01-01 10:05:00", rows); err != nil {
		t.Fatalf("ReplaceBucket error = %v", err)
	}
	if got := countRows(t, s.db, "metric_minute", "bucket_start = ?", "2026-01-01 10:05:00"); got != 2 {
		t.Fatalf("rows = %d, want 2", got)
	}
}

func TestGormStoreReplaceDayFromHours(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	// Seed metric_hour rows across two hours of 2026-01-01 plus an
	// out-of-window hour.
	seed := func(bs string, rows []HourRow) {
		t.Helper()
		if err := s.ReplaceHour(ctx, bs, rows); err != nil {
			t.Fatalf("seed hour %s: %v", bs, err)
		}
	}
	seed("2026-01-01 10:00:00", []HourRow{
		{Metric: "http_request", Tag: "GET /", EventCount: 3, MinuteCount: 2},
		{Metric: "http_request", Tag: "POST /x", EventCount: 1, MinuteCount: 1},
		{Metric: "host_cpu_percent", Tag: "node1", EventCount: 2, SumValue: fp(30), MaxValue: fp(20), MinValue: fp(10), MinuteCount: 2},
	})
	seed("2026-01-01 11:00:00", []HourRow{
		{Metric: "http_request", Tag: "GET /", EventCount: 2, MinuteCount: 1},
		{Metric: "host_cpu_percent", Tag: "node1", EventCount: 1, SumValue: fp(15), MaxValue: fp(25), MinValue: fp(5), MinuteCount: 1},
	})
	seed("2025-12-31 23:00:00", []HourRow{
		{Metric: "http_request", Tag: "GET /", EventCount: 99, MinuteCount: 1},
	})

	groups, err := s.ReplaceDayFromHours(ctx, "2026-01-01", "2026-01-01 00:00:00", "2026-01-02 00:00:00")
	if err != nil {
		t.Fatalf("ReplaceDayFromHours error = %v", err)
	}
	if groups != 3 {
		t.Fatalf("groups = %d, want 3", groups)
	}

	// out-of-window hour must be excluded, the two in-window tags summed.
	if got := countRows(t, s.db, "metric_day", "bucket_date = ?", "2026-01-01"); got != 3 {
		t.Fatalf("day rows = %d, want 3", got)
	}
	var reqSum int64
	var reqMinuteCount int64
	if err := s.db.Table("metric_day").
		Select("event_count", "minute_count").
		Where("bucket_date = ? AND metric = ? AND tag = ?", "2026-01-01", "http_request", "GET /").
		Row().Scan(&reqSum, &reqMinuteCount); err != nil {
		t.Fatalf("scan http_request day row: %v", err)
	}
	if reqSum != 5 || reqMinuteCount != 3 {
		t.Fatalf("http_request day row event_count/minute_count = %d/%d, want 5/3", reqSum, reqMinuteCount)
	}
	// gauge max = 25, min = 5
	var gmax, gmin float64
	if err := s.db.Table("metric_day").
		Select("max_value", "min_value").
		Where("bucket_date = ? AND metric = ? AND tag = ?", "2026-01-01", "host_cpu_percent", "node1").
		Row().Scan(&gmax, &gmin); err != nil {
		t.Fatalf("scan gauge day row: %v", err)
	}
	wantFloat(t, gmax, 25)
	wantFloat(t, gmin, 5)
}

func TestGormStoreReplaceDayReplacesOld(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	if err := s.ReplaceHour(ctx, "2026-01-01 10:00:00", []HourRow{
		{Metric: "old_metric", Tag: "", EventCount: 9, MinuteCount: 1},
	}); err != nil {
		t.Fatalf("seed error = %v", err)
	}
	if _, err := s.ReplaceDayFromHours(ctx, "2026-01-01", "2026-01-01 00:00:00", "2026-01-02 00:00:00"); err != nil {
		t.Fatalf("first day replace = %v", err)
	}
	// now change the hour data and rebuild: the old day row must be replaced
	if err := s.ReplaceHour(ctx, "2026-01-01 10:00:00", []HourRow{
		{Metric: "new_metric", Tag: "", EventCount: 4, MinuteCount: 1},
	}); err != nil {
		t.Fatalf("replace hour = %v", err)
	}
	if _, err := s.ReplaceDayFromHours(ctx, "2026-01-01", "2026-01-01 00:00:00", "2026-01-02 00:00:00"); err != nil {
		t.Fatalf("second day replace = %v", err)
	}
	if got := countRows(t, s.db, "metric_day", "bucket_date = ?", "2026-01-01"); got != 1 {
		t.Fatalf("day rows = %d, want 1 (old replaced)", got)
	}
	var metric string
	if err := s.db.Table("metric_day").Where("bucket_date = ?", "2026-01-01").Pluck("metric", &metric).Error; err != nil {
		t.Fatalf("pluck: %v", err)
	}
	if metric != "new_metric" {
		t.Fatalf("metric = %q, want new_metric", metric)
	}
}

func TestGormStoreNilDBFailsClosed(t *testing.T) {
	s := NewGormStore(nil)
	ctx := context.Background()
	if err := s.ReplaceHour(ctx, "2026-01-01 10:00:00", nil); err == nil {
		t.Fatalf("nil db ReplaceHour must fail-closed")
	}
	if err := s.ReplaceBucket(ctx, "2026-01-01 10:05:00", nil); err == nil {
		t.Fatalf("nil db ReplaceBucket must fail-closed")
	}
	if _, err := s.ReplaceDayFromHours(ctx, "2026-01-01", "2026-01-01 00:00:00", "2026-01-02 00:00:00"); err == nil {
		t.Fatalf("nil db ReplaceDayFromHours must fail-closed")
	}
}
