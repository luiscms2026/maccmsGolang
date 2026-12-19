package metricprune

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// metricSchemaDDL is the regression schema for the metric tables (same column
// shape as the other ops gorm_store tests). bucket_start is TEXT holding the
// v11 "Y-m-d H:i:s" literal, so the lexicographic `< ?` comparison is exact.
var metricSchemaDDL = []string{
	`CREATE TABLE metric_hour (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_start TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL NULL,
		max_value REAL NULL,
		min_value REAL NULL,
		minute_count INTEGER NULL,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE TABLE metric_minute (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_start TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL NULL,
		max_value REAL NULL,
		min_value REAL NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE metric_day (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		bucket_date TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 0,
		sum_value REAL NULL,
		max_value REAL NULL,
		min_value REAL NULL,
		minute_count INTEGER NULL,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
}

func openMetricDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "metric.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, stmt := range metricSchemaDDL {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestGormStoreDeleteHourOlderThan proves the real SQL: DELETE FROM metric_hour
// WHERE bucket_start < '<cutoff>' removes exactly the over-age rows and reports
// the affected count. The boundary row (exactly the cutoff) survives.
func TestGormStoreDeleteHourOlderThan(t *testing.T) {
	db := openMetricDB(t)
	store := NewGormStore(db)

	cutoff := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	seeds := []string{
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01 00:00:00', 10, 'x', 'x', 'x')`,  // over-age
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01 23:00:00', 5, 'x', 'x', 'x')`,   // over-age
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, computed_at, created_at, updated_at) VALUES ('http_request', 'POST /x', '2026-01-02 00:00:00', 2, 'x', 'x', 'x')`, // boundary
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, computed_at, created_at, updated_at) VALUES ('http_request', 'POST /x', '2026-01-02 01:00:00', 1, 'x', 'x', 'x')`, // fresh
	}
	for _, s := range seeds {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	deleted, err := store.DeleteHourOlderThan(context.Background(), cutoff)
	if err != nil {
		t.Fatalf("DeleteHourOlderThan error = %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	if n := countRows(t, db, "metric_hour"); n != 2 {
		t.Fatalf("metric_hour rows = %d, want 2 (boundary + fresh)", n)
	}
}

// TestGormStoreDeleteMinuteOlderThan proves the minute-table DELETE.
func TestGormStoreDeleteMinuteOlderThan(t *testing.T) {
	db := openMetricDB(t)
	store := NewGormStore(db)

	cutoff := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	seeds := []string{
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, created_at) VALUES ('http_request', '', '2026-01-01 23:59:00', 10, 'x')`,
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, created_at) VALUES ('http_request', '', '2026-01-02 00:00:00', 5, 'x')`,
	}
	for _, s := range seeds {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	deleted, err := store.DeleteMinuteOlderThan(context.Background(), cutoff)
	if err != nil {
		t.Fatalf("DeleteMinuteOlderThan error = %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	if n := countRows(t, db, "metric_minute"); n != 1 {
		t.Fatalf("metric_minute rows = %d, want 1", n)
	}
}

// TestGormStoreDoesNotTouchMetricDay pins the v11 contract that metric_day is
// long-lived and never pruned by this command.
func TestGormStoreDoesNotTouchMetricDay(t *testing.T) {
	db := openMetricDB(t)
	store := NewGormStore(db)

	seeds := []string{
		`INSERT INTO metric_hour (metric, tag, bucket_start, event_count, computed_at, created_at, updated_at) VALUES ('http_request', 'GET /', '2026-01-01 00:00:00', 1, 'x', 'x', 'x')`,
		`INSERT INTO metric_minute (metric, tag, bucket_start, event_count, created_at) VALUES ('http_request', '', '2026-01-01 00:00:00', 1, 'x')`,
		`INSERT INTO metric_day (metric, tag, bucket_date, event_count, computed_at, created_at, updated_at) VALUES ('http_request', '', '2025-01-01', 1, 'x', 'x', 'x')`, // extremely old
	}
	for _, s := range seeds {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	cutoff := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if _, err := store.DeleteHourOlderThan(context.Background(), cutoff); err != nil {
		t.Fatalf("DeleteHourOlderThan error = %v", err)
	}
	if _, err := store.DeleteMinuteOlderThan(context.Background(), cutoff); err != nil {
		t.Fatalf("DeleteMinuteOlderThan error = %v", err)
	}

	if n := countRows(t, db, "metric_day"); n != 1 {
		t.Fatalf("metric_day rows = %d, want 1 (never pruned)", n)
	}
}
