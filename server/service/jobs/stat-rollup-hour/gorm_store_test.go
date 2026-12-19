package statrolluphour

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 stat_session / stat_pv / stat_event detail shapes and the
// stat_hour / stat_hour_dim aggregates (with their uk_bucket_start /
// uk_bucket_dim unique keys). event_counts is TEXT here (SQLite has no JSON
// type; the JSON column is semantically a JSON-encoded string).
var schemaDDL = []string{
	`CREATE TABLE stat_session (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		visitor_id TEXT NOT NULL DEFAULT '',
		device_type TEXT NOT NULL DEFAULT '',
		started_at TEXT NOT NULL
	)`,
	`CREATE UNIQUE INDEX uk_session_id ON stat_session (session_id)`,
	`CREATE TABLE stat_pv (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		visitor_id TEXT NOT NULL DEFAULT '',
		created_at TEXT
	)`,
	`CREATE TABLE stat_event (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		event_name TEXT NOT NULL,
		created_at TEXT
	)`,
	`CREATE TABLE stat_hour (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		bucket_start TEXT NOT NULL,
		pv_count INTEGER NOT NULL DEFAULT 0,
		uv_count INTEGER NOT NULL DEFAULT 0,
		session_count INTEGER NOT NULL DEFAULT 0,
		bounce_session_count INTEGER NOT NULL DEFAULT 0,
		event_counts TEXT,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE UNIQUE INDEX uk_bucket_start ON stat_hour (bucket_start)`,
	`CREATE TABLE stat_hour_dim (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		bucket_start TEXT NOT NULL,
		dim_type TEXT NOT NULL,
		dim_key TEXT NOT NULL DEFAULT '',
		pv_count INTEGER NOT NULL DEFAULT 0,
		uv_count INTEGER NOT NULL DEFAULT 0,
		session_count INTEGER NOT NULL DEFAULT 0,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE UNIQUE INDEX uk_bucket_dim ON stat_hour_dim (bucket_start, dim_type, dim_key)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "rolluphour.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema %q: %v", s, err)
		}
	}
	return db
}

// seedSQLite inserts the same synthetic window as seedRollupFixtures into the
// real SQLite detail tables.
func seedSQLite(t *testing.T, db *gorm.DB) {
	t.Helper()
	exec := func(stmt string, args ...any) {
		t.Helper()
		if err := db.Exec(stmt, args...).Error; err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	sessions := [][4]string{
		{"s1", "v1", "mobile", "2026-09-20 13:05:00"},
		{"s2", "v1", "mobile", "2026-09-20 13:20:00"},
		{"s3", "v2", "desktop", "2026-09-20 13:40:00"},
		{"s4", "", "", "2026-09-20 13:55:00"},
		{"s5", "v9", "desktop", "2026-09-20 14:05:00"},
	}
	for _, s := range sessions {
		exec("INSERT INTO stat_session (session_id, visitor_id, device_type, started_at) VALUES (?, ?, ?, ?)", s[0], s[1], s[2], s[3])
	}
	pvs := [][3]string{
		{"s1", "v1", "2026-09-20 13:06:00"},
		{"s1", "v1", "2026-09-20 13:07:00"},
		{"s2", "v1", "2026-09-20 13:21:00"},
		{"s3", "v2", "2026-09-20 13:41:00"},
		{"s5", "v9", "2026-09-20 14:06:00"},
	}
	for _, p := range pvs {
		exec("INSERT INTO stat_pv (session_id, visitor_id, created_at) VALUES (?, ?, ?)", p[0], p[1], p[2])
	}
	events := [][2]string{
		{"play", "2026-09-20 13:10:00"},
		{"play", "2026-09-20 13:30:00"},
		{"click", "2026-09-20 13:45:00"},
		{"play", "2026-09-20 14:10:00"},
	}
	for _, e := range events {
		exec("INSERT INTO stat_event (event_name, created_at) VALUES (?, ?)", e[0], e[1])
	}
}

func TestGormStoreRollupHour(t *testing.T) {
	db := openTestDB(t)
	seedSQLite(t, db)

	store := NewGormStore(db)
	svc := New(store, WithClock(func() time.Time { return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local) }))

	res, err := svc.RollupHour(context.Background(), "2026-09-20 13:00")
	if err != nil {
		t.Fatalf("RollupHour: %v", err)
	}
	if res.PVCount != 4 || res.SessionCount != 4 || res.UVCount != 2 || res.BounceSessionCount != 3 {
		t.Errorf("metrics = pv=%d session=%d uv=%d bounce=%d, want 4/4/2/3",
			res.PVCount, res.SessionCount, res.UVCount, res.BounceSessionCount)
	}

	// stat_hour row persisted with the JSON event_counts.
	var row struct {
		BucketStart string
		PVCount     int
		UVCount     int
		EventCounts string
	}
	if err := db.Raw("SELECT bucket_start, pv_count, uv_count, event_counts FROM stat_hour WHERE bucket_start = ?",
		"2026-09-20 13:00:00").Scan(&row).Error; err != nil {
		t.Fatalf("read stat_hour: %v", err)
	}
	if row.BucketStart != "2026-09-20 13:00:00" || row.PVCount != 4 || row.UVCount != 2 {
		t.Errorf("stat_hour row = %+v, want bucket=13:00 pv=4 uv=2", row)
	}
	var ec map[string]int
	if err := json.Unmarshal([]byte(row.EventCounts), &ec); err != nil {
		t.Fatalf("event_counts not valid JSON %q: %v", row.EventCounts, err)
	}
	if ec["play"] != 2 || ec["click"] != 1 {
		t.Errorf("event_counts = %v, want {play:2 click:1}", ec)
	}

	// stat_hour_dim rows: all + mobile + desktop.
	var dims []DimRow
	if err := db.Raw("SELECT dim_type, dim_key, pv_count, uv_count, session_count FROM stat_hour_dim WHERE bucket_start = ? ORDER BY dim_type, dim_key",
		"2026-09-20 13:00:00").Scan(&dims).Error; err != nil {
		t.Fatalf("read stat_hour_dim: %v", err)
	}
	if len(dims) != 3 {
		t.Fatalf("dim rows = %d, want 3", len(dims))
	}
	if dims[0].DimType != "all" || dims[0].PVCount != 4 || dims[0].SessionCount != 3 {
		t.Errorf("all dim = %+v, want pv=4 session=3", dims[0])
	}
}

func TestGormStoreReplayIdempotent(t *testing.T) {
	db := openTestDB(t)
	seedSQLite(t, db)

	store := NewGormStore(db)
	svc := New(store, WithClock(func() time.Time { return time.Date(2026, 9, 20, 14, 0, 0, 0, time.Local) }))

	if _, err := svc.RollupHour(context.Background(), "2026-09-20 13:00"); err != nil {
		t.Fatalf("first RollupHour: %v", err)
	}
	if _, err := svc.RollupHour(context.Background(), "2026-09-20 13:00"); err != nil {
		t.Fatalf("replay RollupHour: %v", err)
	}

	var hourCount int64
	if err := db.Raw("SELECT COUNT(*) FROM stat_hour WHERE bucket_start = ?", "2026-09-20 13:00:00").Scan(&hourCount).Error; err != nil {
		t.Fatalf("count stat_hour: %v", err)
	}
	if hourCount != 1 {
		t.Fatalf("stat_hour rows = %d, want exactly 1 after replay", hourCount)
	}
	var dimCount int64
	if err := db.Raw("SELECT COUNT(*) FROM stat_hour_dim WHERE bucket_start = ?", "2026-09-20 13:00:00").Scan(&dimCount).Error; err != nil {
		t.Fatalf("count stat_hour_dim: %v", err)
	}
	if dimCount != 3 {
		t.Fatalf("stat_hour_dim rows = %d, want exactly 3 after replay", dimCount)
	}
}
