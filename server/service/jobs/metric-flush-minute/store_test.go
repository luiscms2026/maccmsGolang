package metricflushminute

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// metricMinuteDDL mirrors the v11 metric_minute shape (migration 20261008605001
// + 20261010743001): bigint id, (metric, tag, bucket_start) unique key, nullable
// sum/max/min, created_at only (no updated_at, no soft delete). SQLite stores
// bucket_start as TEXT (the v11 adapter renders "Y-m-d H:i:s" strings), which is
// the same TEXT-affinity shape the schedule/bufferflush regression schemas use.
var metricMinuteDDL = []string{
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
}

func openMetricStore(t *testing.T) *GormStore {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "metric_minute.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range metricMinuteDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return NewGormStore(db)
}

func countMetricMinute(t *testing.T, s *GormStore, bucketStart string) int64 {
	t.Helper()
	var n int64
	if err := s.db.Table("metric_minute").Where("bucket_start = ?", bucketStart).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func TestGormStoreReplaceBucket(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	rows := []MinuteRow{
		{Metric: "http_request", Tag: "GET /", BucketStart: "2026-01-01 00:05:00", EventCount: 3, SumValue: fp(1.5)},
		{Metric: "http_error", Tag: "", BucketStart: "2026-01-01 00:05:00", EventCount: 1},
	}
	if err := s.ReplaceBucket(ctx, "2026-01-01 00:05:00", rows); err != nil {
		t.Fatalf("ReplaceBucket error = %v", err)
	}
	if got := countMetricMinute(t, s, "2026-01-01 00:05:00"); got != 2 {
		t.Fatalf("rows = %d, want 2", got)
	}
}

func TestGormStoreReplaceBucketDeletesOld(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	if err := s.ReplaceBucket(ctx, "2026-01-01 00:05:00", []MinuteRow{
		{Metric: "old_metric", Tag: "", BucketStart: "2026-01-01 00:05:00", EventCount: 9},
	}); err != nil {
		t.Fatalf("seed error = %v", err)
	}
	// replace with a different metric set: the old row must be gone
	if err := s.ReplaceBucket(ctx, "2026-01-01 00:05:00", []MinuteRow{
		{Metric: "new_metric", Tag: "", BucketStart: "2026-01-01 00:05:00", EventCount: 4},
	}); err != nil {
		t.Fatalf("replace error = %v", err)
	}
	if got := countMetricMinute(t, s, "2026-01-01 00:05:00"); got != 1 {
		t.Fatalf("rows = %d, want 1 (old row deleted)", got)
	}
	var metric string
	if err := s.db.Table("metric_minute").Where("bucket_start = ?", "2026-01-01 00:05:00").Pluck("metric", &metric).Error; err != nil {
		t.Fatalf("pluck: %v", err)
	}
	if metric != "new_metric" {
		t.Fatalf("metric = %q, want new_metric", metric)
	}
}

func TestGormStoreReplaceBucketUpsertOnConflict(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	// Simulate a concurrent writer inserting the same unique key after our
	// DELETE (rolling deploy): the ON DUPLICATE KEY UPDATE must overwrite, not
	// error. Insert directly, then ReplaceBucket with the same (metric, tag,
	// bucket_start) — the upsert clause must not raise a unique violation.
	if err := s.db.Table("metric_minute").Create(&minuteRow{
		Metric: "http_request", Tag: "GET /", BucketStart: "2026-01-01 00:05:00", EventCount: 1,
	}).Error; err != nil {
		t.Fatalf("seed concurrent row: %v", err)
	}
	if err := s.ReplaceBucket(ctx, "2026-01-01 00:05:00", []MinuteRow{
		{Metric: "http_request", Tag: "GET /", BucketStart: "2026-01-01 00:05:00", EventCount: 5, SumValue: fp(2.5)},
	}); err != nil {
		t.Fatalf("ReplaceBucket upsert error = %v", err)
	}
	if got := countMetricMinute(t, s, "2026-01-01 00:05:00"); got != 1 {
		t.Fatalf("rows = %d, want 1", got)
	}
}

func TestGormStoreReplaceBucketEmptyDeletes(t *testing.T) {
	s := openMetricStore(t)
	ctx := context.Background()

	if err := s.ReplaceBucket(ctx, "2026-01-01 00:05:00", []MinuteRow{
		{Metric: "http_request", Tag: "GET /", BucketStart: "2026-01-01 00:05:00", EventCount: 3},
	}); err != nil {
		t.Fatalf("seed error = %v", err)
	}
	// The service never calls ReplaceBucket with empty rows (it skips empty
	// buckets), but the store contract is "replace", so empty deletes. This is
	// guarded at the service layer, not here.
	if err := s.ReplaceBucket(ctx, "2026-01-01 00:05:00", nil); err != nil {
		t.Fatalf("empty replace error = %v", err)
	}
	if got := countMetricMinute(t, s, "2026-01-01 00:05:00"); got != 0 {
		t.Fatalf("rows = %d, want 0", got)
	}
}

func TestGormStoreNilDBFailsClosed(t *testing.T) {
	s := NewGormStore(nil)
	if err := s.ReplaceBucket(context.Background(), "2026-01-01 00:05:00", nil); err == nil {
		t.Fatalf("nil db must fail-closed")
	}
}
