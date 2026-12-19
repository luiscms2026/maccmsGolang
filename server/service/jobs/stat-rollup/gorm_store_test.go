package statrollup

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the SQLite double of the v11 stat_session / stat_pv /
// stat_event / stat_hour / stat_day tables, matching the ops-domain shapes
// (datetimes stored as TEXT in SQLite; the GORM adapter always renders the
// window thresholds and bucket keys as fixed-width text, so the comparison
// works lexicographically against this double and against a real MySQL
// DATETIME/DATE column alike). The uk_bucket_start / uk_bucket_date unique
// indexes back the DELETE+INSERT upsert.
var schemaDDL = []string{
	`CREATE TABLE stat_session (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		first_source TEXT,
		device_category TEXT,
		ip_truncated TEXT,
		visitor_id TEXT NOT NULL DEFAULT '',
		started_at TEXT,
		ended_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_session_id ON stat_session (session_id)`,
	`CREATE TABLE stat_pv (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL DEFAULT '',
		route TEXT NOT NULL DEFAULT '',
		content_ref TEXT NOT NULL DEFAULT '',
		created_at TEXT
	)`,
	`CREATE INDEX idx_session_id ON stat_pv (session_id)`,
	`CREATE TABLE stat_event (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL DEFAULT '',
		event_name TEXT NOT NULL DEFAULT '',
		properties TEXT,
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
	`CREATE TABLE stat_day (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		bucket_date TEXT NOT NULL,
		pv_count INTEGER NOT NULL DEFAULT 0,
		uv_count INTEGER NOT NULL DEFAULT 0,
		session_count INTEGER NOT NULL DEFAULT 0,
		bounce_session_count INTEGER NOT NULL DEFAULT 0,
		event_counts TEXT,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE UNIQUE INDEX uk_bucket_date ON stat_day (bucket_date)`,
}

// openTestDB opens a temp-file SQLite database (unique per test) with the
// synthetic schema.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "statrollup.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, ddl := range schemaDDL {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedGormSession(t *testing.T, db *gorm.DB, sessionID, visitorID, startedAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, visitor_id, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sessionID, "", "desktop", "10.0.0.1", visitorID, startedAt, startedAt,
	).Error; err != nil {
		t.Fatalf("seed session %q: %v", sessionID, err)
	}
}

func seedGormPV(t *testing.T, db *gorm.DB, sessionID, createdAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_pv (session_id, route, content_ref, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, "/vod/1", "vod:1", createdAt,
	).Error; err != nil {
		t.Fatalf("seed pv %q: %v", sessionID, err)
	}
}

func seedGormEvent(t *testing.T, db *gorm.DB, eventName, createdAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_event (session_id, event_name, properties, created_at) VALUES (?, ?, ?, ?)`,
		"", eventName, "{}", createdAt,
	).Error; err != nil {
		t.Fatalf("seed event %q: %v", eventName, err)
	}
}

// TestGormStoreComputeMetrics locks the real SQL aggregations, including the
// issue #1950 UV (NULLIF empty visitor_id) and the lifetime bounce correlated
// subquery.
func TestGormStoreComputeMetrics(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedGormSession(t, db, "sA", "v1", "2026-09-20 13:05:00")
	seedGormSession(t, db, "sB", "v1", "2026-09-20 13:10:00")
	seedGormSession(t, db, "sC", "", "2026-09-20 13:15:00")   // empty visitor_id
	seedGormSession(t, db, "sD", "v3", "2026-09-20 14:05:00") // next hour
	seedGormPV(t, db, "sA", "2026-09-20 13:06:00")
	seedGormPV(t, db, "sA", "2026-09-20 13:06:30")
	seedGormPV(t, db, "sC", "2026-09-20 13:16:00")
	seedGormPV(t, db, "orphan", "2026-09-20 13:20:00")
	seedGormEvent(t, db, "vod_play_start", "2026-09-20 13:07:00")
	seedGormEvent(t, db, "vod_play_start", "2026-09-20 13:09:00")
	seedGormEvent(t, db, "search_submit", "2026-09-20 13:11:00")

	store := NewGormStore(db)
	m, err := store.ComputeMetrics(ctx, "2026-09-20 13:00:00", "2026-09-20 14:00:00")
	if err != nil {
		t.Fatalf("ComputeMetrics: %v", err)
	}
	if m.PvCount != 4 {
		t.Fatalf("PvCount = %d, want 4", m.PvCount)
	}
	if m.SessionCount != 3 { // A/B/C
		t.Fatalf("SessionCount = %d, want 3", m.SessionCount)
	}
	if m.UvCount != 1 { // A+B share v1; C empty visitor_id is not counted
		t.Fatalf("UvCount = %d, want 1", m.UvCount)
	}
	if m.BounceSessionCount != 2 { // B (0 PV), C (1 PV)
		t.Fatalf("BounceSessionCount = %d, want 2", m.BounceSessionCount)
	}
	wantEvents := map[string]int{"vod_play_start": 2, "search_submit": 1}
	if !reflect.DeepEqual(m.EventCounts, wantEvents) {
		t.Fatalf("EventCounts = %v, want %v", m.EventCounts, wantEvents)
	}
}

// TestGormStoreUpsertIdempotent locks the DELETE+INSERT upsert at the SQL
// level: replaying UpsertHour converges to one row with the latest values, and
// the uk_bucket_start unique key rejects a duplicate insert without a prior
// delete.
func TestGormStoreUpsertIdempotent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	store := NewGormStore(db)
	m1 := Metrics{PvCount: 1, UvCount: 1, SessionCount: 1, BounceSessionCount: 1, EventCounts: map[string]int{"a": 1}}
	if err := store.UpsertHour(ctx, "2026-09-20 13:00:00", m1); err != nil {
		t.Fatalf("first UpsertHour: %v", err)
	}

	m2 := Metrics{PvCount: 2, UvCount: 2, SessionCount: 2, BounceSessionCount: 1, EventCounts: map[string]int{"a": 2}}
	if err := store.UpsertHour(ctx, "2026-09-20 13:00:00", m2); err != nil {
		t.Fatalf("second UpsertHour: %v", err)
	}

	var n int64
	if err := db.Table("stat_hour").Where("bucket_start = ?", "2026-09-20 13:00:00").Count(&n).Error; err != nil {
		t.Fatalf("count stat_hour: %v", err)
	}
	if n != 1 {
		t.Fatalf("stat_hour rows = %d, want 1", n)
	}

	var row struct {
		PvCount int    `gorm:"column:pv_count"`
		EventJ  string `gorm:"column:event_counts"`
	}
	if err := db.Table("stat_hour").
		Select("pv_count", "event_counts").
		Where("bucket_start = ?", "2026-09-20 13:00:00").
		Scan(&row).Error; err != nil {
		t.Fatalf("read stat_hour: %v", err)
	}
	if row.PvCount != 2 {
		t.Fatalf("pv_count = %d, want 2 (recomputed, not accumulated)", row.PvCount)
	}
	var events map[string]int
	if err := json.Unmarshal([]byte(row.EventJ), &events); err != nil {
		t.Fatalf("event_counts JSON %q: %v", row.EventJ, err)
	}
	if !reflect.DeepEqual(events, map[string]int{"a": 2}) {
		t.Fatalf("event_counts = %v, want {a:2}", events)
	}

	// The unique key itself: a second insert without a prior delete must fail.
	err := db.Exec(
		`INSERT INTO stat_hour (bucket_start, pv_count, uv_count, session_count, bounce_session_count, event_counts, computed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"2026-09-20 13:00:00", 0, 0, 0, 0, "{}", "2026-09-20 00:00:00", "2026-09-20 00:00:00", "2026-09-20 00:00:00",
	).Error
	if err == nil {
		t.Fatal("duplicate insert into uk_bucket_start must fail")
	}
}

// TestGormStoreTransactionRollback pins the transactional boundary: when the
// INSERT fails (simulated by a BEFORE INSERT trigger raising ABORT when
// pv_count = 2), the DELETE in the same transaction must roll back, leaving the
// original row untouched (same computed_at, same values) — the v11 "先删后插
// 同一事务" guarantee.
func TestGormStoreTransactionRollback(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	store := NewGormStore(db)
	m1 := Metrics{PvCount: 1, UvCount: 1, SessionCount: 1, BounceSessionCount: 1, EventCounts: map[string]int{}}
	if err := store.UpsertHour(ctx, "2026-09-26 08:00:00", m1); err != nil {
		t.Fatalf("seed UpsertHour: %v", err)
	}

	var before struct {
		ID         int64
		PvCount    int
		ComputedAt string
	}
	if err := db.Table("stat_hour").Select("id", "pv_count", "computed_at").
		Where("bucket_start = ?", "2026-09-26 08:00:00").Scan(&before).Error; err != nil {
		t.Fatalf("read before: %v", err)
	}

	// Force the INSERT (pv_count=2) to fail, leaving only the DELETE in the
	// transaction.
	if err := db.Exec(`
		CREATE TRIGGER force_insert_fail BEFORE INSERT ON stat_hour
		FOR EACH ROW WHEN NEW.pv_count = 2
		BEGIN
			SELECT RAISE(ABORT, 'forced insert failure');
		END`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	m2 := Metrics{PvCount: 2, UvCount: 2, SessionCount: 2, BounceSessionCount: 2, EventCounts: map[string]int{}}
	if err := store.UpsertHour(ctx, "2026-09-26 08:00:00", m2); err == nil {
		t.Fatal("UpsertHour with forced insert failure err = nil, want non-nil")
	}

	var after struct {
		ID         int64
		PvCount    int
		ComputedAt string
	}
	if err := db.Table("stat_hour").Select("id", "pv_count", "computed_at").
		Where("bucket_start = ?", "2026-09-26 08:00:00").Scan(&after).Error; err != nil {
		t.Fatalf("read after: %v", err)
	}
	if after.ID != before.ID || after.ComputedAt != before.ComputedAt {
		t.Fatalf("row replaced on rollback: before=(%d,%q) after=(%d,%q)", before.ID, before.ComputedAt, after.ID, after.ComputedAt)
	}
	if after.PvCount != 1 {
		t.Fatalf("pv_count after rollback = %d, want 1 (old row preserved)", after.PvCount)
	}
}

// TestGormStoreEndToEnd runs the whole Service over the GORM adapter: compute
// metrics and upsert both granularities, then assert the persisted rows.
func TestGormStoreEndToEnd(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedGormSession(t, db, "sA", "v1", "2026-09-20 13:05:00")
	seedGormSession(t, db, "sB", "v2", "2026-09-20 13:10:00")
	seedGormPV(t, db, "sA", "2026-09-20 13:06:00")
	seedGormPV(t, db, "sB", "2026-09-20 13:11:00")
	seedGormEvent(t, db, "search_submit", "2026-09-20 13:07:00")

	svc := New(NewGormStore(db), WithClock(fixedNow))

	hour, err := svc.RollupHour(ctx, "2026-09-20 13:00")
	if err != nil {
		t.Fatalf("RollupHour: %v", err)
	}
	if hour.PvCount != 2 || hour.UvCount != 2 || hour.SessionCount != 2 || hour.BounceSessionCount != 2 {
		t.Fatalf("hour metrics = %+v", hour.Metrics)
	}

	day, err := svc.RollupDay(ctx, "2026-09-20")
	if err != nil {
		t.Fatalf("RollupDay: %v", err)
	}
	if day.PvCount != 2 || day.UvCount != 2 || day.SessionCount != 2 || day.BounceSessionCount != 2 {
		t.Fatalf("day metrics = %+v", day.Metrics)
	}

	var hourN, dayN int64
	if err := db.Table("stat_hour").Count(&hourN).Error; err != nil {
		t.Fatalf("count stat_hour: %v", err)
	}
	if err := db.Table("stat_day").Count(&dayN).Error; err != nil {
		t.Fatalf("count stat_day: %v", err)
	}
	if hourN != 1 || dayN != 1 {
		t.Fatalf("stat_hour=%d stat_day=%d, want 1/1", hourN, dayN)
	}
}
