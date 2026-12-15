package retention

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 `stat_session` and `stat_retention` shapes: stat_session
// stores a string started_at and is grouped by (ip_truncated, device_category);
// stat_retention carries the uk_cohort_type_interval unique index on
// (cohort_date, cohort_type, interval_days) that the DELETE+INSERT upsert
// relies on.
var schemaDDL = []string{
	`CREATE TABLE stat_session (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		first_source TEXT,
		device_category TEXT,
		ip_truncated TEXT,
		started_at TEXT,
		ended_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_session_id ON stat_session (session_id)`,
	`CREATE TABLE stat_retention (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		cohort_date TEXT NOT NULL,
		cohort_type TEXT NOT NULL DEFAULT 'visitor',
		interval_days INTEGER NOT NULL,
		cohort_size INTEGER NOT NULL DEFAULT 0,
		returned_count INTEGER NOT NULL DEFAULT 0,
		computed_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE UNIQUE INDEX uk_cohort_type_interval ON stat_retention (cohort_date, cohort_type, interval_days)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "retention.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedSession inserts one synthetic stat_session row (session_id is unique and
// synthetic; a caller that passes "" gets a distinct placeholder to keep the
// uk_session_id constraint satisfied).
func seedSession(t *testing.T, db *gorm.DB, sessionID, ipTruncated, deviceCategory, startedAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO stat_session (session_id, first_source, device_category, ip_truncated, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sessionID, "direct", deviceCategory, ipTruncated, startedAt, startedAt,
	).Error; err != nil {
		t.Fatalf("seed session %q: %v", sessionID, err)
	}
}

type retentionRow struct {
	CohortDate    string
	CohortType    string
	IntervalDays  int
	CohortSize    int
	ReturnedCount int
}

// loadRetentionRows reads every stat_retention row ordered deterministically.
func loadRetentionRows(t *testing.T, db *gorm.DB) []retentionRow {
	t.Helper()
	var rows []retentionRow
	if err := db.Table("stat_retention").
		Select("cohort_date", "cohort_type", "interval_days", "cohort_size", "returned_count").
		Order("cohort_date").Order("cohort_type").Order("interval_days").
		Scan(&rows).Error; err != nil {
		t.Fatalf("load stat_retention: %v", err)
	}
	return rows
}

// countRetention returns the number of stat_retention rows.
func countRetention(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Table("stat_retention").Count(&n).Error; err != nil {
		t.Fatalf("count stat_retention: %v", err)
	}
	return n
}

// seedG03Sessions seeds the v11 G03 fixture: a cohort day (2026-12-14) of
// three distinct (ip_truncated, device_category) visitors — one duplicated on
// the same identity to prove deduplication — and a return day (2026-12-15)
// where two of them come back plus one non-cohort visitor.
// Expected cell: cohort_size=3, returned_count=2, rate=round(2/3,4)=0.6667.
func seedG03Sessions(t *testing.T, db *gorm.DB) {
	t.Helper()
	// cohort day 2026-12-14
	seedSession(t, db, "s-cohort-1", "10.0.0.1", "mobile", "2026-12-14 09:00:00")
	seedSession(t, db, "s-cohort-1b", "10.0.0.1", "mobile", "2026-12-14 15:00:00") // duplicate identity
	seedSession(t, db, "s-cohort-2", "10.0.0.2", "desktop", "2026-12-14 10:30:00")
	seedSession(t, db, "s-cohort-3", "10.0.0.3", "mobile", "2026-12-14 23:59:59")
	// return day 2026-12-15
	seedSession(t, db, "s-return-1", "10.0.0.1", "mobile", "2026-12-15 08:00:00")
	seedSession(t, db, "s-return-2", "10.0.0.2", "desktop", "2026-12-15 12:00:00")
	seedSession(t, db, "s-return-9", "10.0.0.9", "tablet", "2026-12-15 20:00:00")
}

// TestD15 is the domain-15 entry for this slice. It groups the v11 retention
// acceptance under a stable sub-test name so `go test -run '^TestD15$'` selects
// the cases instead of silently matching zero tests.
func TestD15(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("retention_rerun_idempotent", testG03RetentionRerunIdempotent)
		t.Run("delete_insert_unique_key_upsert", testG03DeleteInsertUniqueKeyUpsert)
	})
}

// testG03RetentionRerunIdempotent is the G03 acceptance (cases.tsv:103,
// 15-ops.md:105): preload first-visit/return-visit stat_session data, run
// stat:retention (ComputeBatch) twice, and assert the cohort has exactly one
// row, cohort_size/returned_count stay stable, and
// rate = round(returned/cohort, 4).
func testG03RetentionRerunIdempotent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedG03Sessions(t, db)

	svc := New(NewGormStore(db))

	first, err := svc.ComputeBatch(ctx, 1, "2026-12-15")
	if err != nil {
		t.Fatalf("first ComputeBatch: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("first cells = %d, want 1", len(first))
	}
	cell := first[0]
	if cell.CohortDate != "2026-12-14" || cell.CohortType != CohortTypeVisitor || cell.IntervalDays != 1 {
		t.Fatalf("cell key = %+v, want cohort 2026-12-14/visitor/1", cell)
	}
	if cell.CohortSize != 3 || cell.ReturnedCount != 2 {
		t.Fatalf("cell counts = (%d,%d), want (3,2)", cell.CohortSize, cell.ReturnedCount)
	}
	if cell.RetentionRate != 0.6667 {
		t.Fatalf("retention_rate = %v, want 0.6667", cell.RetentionRate)
	}
	if cell.RetentionRate != Rate(cell.ReturnedCount, cell.CohortSize) {
		t.Fatalf("retention_rate %v != Rate(%d,%d)=%v", cell.RetentionRate, cell.ReturnedCount, cell.CohortSize, Rate(cell.ReturnedCount, cell.CohortSize))
	}

	// Second run: idempotent — exactly one row, same counts and rate.
	second, err := svc.ComputeBatch(ctx, 1, "2026-12-15")
	if err != nil {
		t.Fatalf("second ComputeBatch: %v", err)
	}
	if len(second) != 1 {
		t.Fatalf("second cells = %d, want 1", len(second))
	}
	if second[0].CohortSize != cell.CohortSize || second[0].ReturnedCount != cell.ReturnedCount {
		t.Fatalf("rerun drifted: first=(%d,%d) second=(%d,%d)",
			cell.CohortSize, cell.ReturnedCount, second[0].CohortSize, second[0].ReturnedCount)
	}
	if second[0].RetentionRate != cell.RetentionRate {
		t.Fatalf("rerun rate drifted: %v vs %v", cell.RetentionRate, second[0].RetentionRate)
	}

	rows := loadRetentionRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("stat_retention rows = %d, want exactly 1", len(rows))
	}
	if rows[0].CohortDate != "2026-12-14" || rows[0].CohortType != "visitor" || rows[0].IntervalDays != 1 {
		t.Fatalf("persisted row key = %+v, want 2026-12-14/visitor/1", rows[0])
	}
	if rows[0].CohortSize != 3 || rows[0].ReturnedCount != 2 {
		t.Fatalf("persisted counts = (%d,%d), want (3,2)", rows[0].CohortSize, rows[0].ReturnedCount)
	}
}

// testG03DeleteInsertUniqueKeyUpsert pins the unique-key-backed upsert path at
// the SQL level: a pre-existing cell for (cohort_date, cohort_type,
// interval_days) is deleted and re-inserted by UpsertCell, so rerunning a
// compute can never leave a stale duplicate; and the uk_cohort_type_interval
// index rejects a second insert for the same key without a prior delete (the
// last line of defence).
func testG03DeleteInsertUniqueKeyUpsert(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedG03Sessions(t, db)

	svc := New(NewGormStore(db))

	// Seed a stale pre-existing row for the cell that ComputeBatch will recompute.
	if err := db.Exec(
		`INSERT INTO stat_retention (cohort_date, cohort_type, interval_days, cohort_size, returned_count, computed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		"2026-12-14", "visitor", 1, 999, 999, "2026-12-14 00:00:00", "2026-12-14 00:00:00", "2026-12-14 00:00:00",
	).Error; err != nil {
		t.Fatalf("seed stale row: %v", err)
	}

	_, err := svc.ComputeBatch(ctx, 1, "2026-12-15")
	if err != nil {
		t.Fatalf("ComputeBatch over stale row: %v", err)
	}
	if n := countRetention(t, db); n != 1 {
		t.Fatalf("stat_retention rows = %d, want 1 (stale row replaced)", n)
	}
	rows := loadRetentionRows(t, db)
	if rows[0].CohortSize != 3 || rows[0].ReturnedCount != 2 {
		t.Fatalf("recomputed counts = (%d,%d), want (3,2)", rows[0].CohortSize, rows[0].ReturnedCount)
	}

	// The unique key itself: inserting a second row for the same key without a
	// delete must be rejected (SQLITE_CONSTRAINT / MySQL 1062).
	err = db.Exec(
		`INSERT INTO stat_retention (cohort_date, cohort_type, interval_days, cohort_size, returned_count, computed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		"2026-12-14", "visitor", 1, 0, 0, "2026-12-15 00:00:00", "2026-12-15 00:00:00", "2026-12-15 00:00:00",
	).Error
	if err == nil {
		t.Fatal("duplicate insert into uk_cohort_type_interval must fail")
	}
	if n := countRetention(t, db); n != 1 {
		t.Fatalf("stat_retention rows after duplicate insert = %d, want 1", n)
	}
}
