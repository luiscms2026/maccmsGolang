package securityprune

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 `access_anomaly`, `monitor_abnormal_access` and `ip_block`
// shapes the three DELETEs rely on: access_anomaly carries a string created_at;
// monitor_abnormal_access carries an integer stat_min (epoch seconds); ip_block
// carries string created_at/expires_at and a nullable revoked_at so the
// "revoked_at IS NOT NULL OR expires_at < now" predicate is exercised.
var schemaDDL = []string{
	`CREATE TABLE access_anomaly (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE monitor_abnormal_access (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		stat_min INTEGER NOT NULL
	)`,
	`CREATE TABLE ip_block (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at TEXT NOT NULL,
		expires_at TEXT NOT NULL,
		revoked_at TEXT,
		revoked_by TEXT
	)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "securityprune.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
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
			t.Fatalf("exec schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func seedSQL(t *testing.T, db *gorm.DB, stmts ...string) {
	t.Helper()
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed %q: %v", s, err)
		}
	}
}

func TestGormStorePruneCounts(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	ctx := context.Background()

	seedSQL(t, db,
		`INSERT INTO access_anomaly (created_at) VALUES ('2025-01-01 00:00:00')`,                                                               // old → deleted
		`INSERT INTO access_anomaly (created_at) VALUES ('2026-01-01 00:00:00')`,                                                               // new → kept
		`INSERT INTO monitor_abnormal_access (stat_min) VALUES (1)`,                                                                            // old → deleted
		`INSERT INTO monitor_abnormal_access (stat_min) VALUES (2000000000)`,                                                                   // new → kept
		`INSERT INTO ip_block (created_at, expires_at, revoked_at) VALUES ('2025-01-01 00:00:00','2025-01-02 00:00:00','2025-01-03 00:00:00')`, // old+revoked → deleted
		`INSERT INTO ip_block (created_at, expires_at, revoked_at) VALUES ('2025-01-01 00:00:00','2025-01-02 00:00:00',NULL)`,                  // old+expired → deleted
		`INSERT INTO ip_block (created_at, expires_at, revoked_at) VALUES ('2025-01-01 00:00:00','9999-12-31 23:59:59',NULL)`,                  // old+active → kept
		`INSERT INTO ip_block (created_at, expires_at, revoked_at) VALUES ('2026-01-01 00:00:00','2025-01-02 00:00:00','2025-01-03 00:00:00')`, // new+revoked → kept
	)

	n, err := store.DeleteAccessAnomalyBefore(ctx, "2025-06-01 00:00:00")
	if err != nil {
		t.Fatalf("DeleteAccessAnomalyBefore: %v", err)
	}
	if n != 1 {
		t.Fatalf("access_anomaly deleted = %d, want 1", n)
	}

	n, err = store.DeleteMonitorAbnormalAccessBefore(ctx, 1000000000)
	if err != nil {
		t.Fatalf("DeleteMonitorAbnormalAccessBefore: %v", err)
	}
	if n != 1 {
		t.Fatalf("monitor_abnormal_access deleted = %d, want 1", n)
	}

	n, err = store.DeleteExpiredIPBlocksBefore(ctx, "2025-06-01 00:00:00", "2026-01-01 00:00:00")
	if err != nil {
		t.Fatalf("DeleteExpiredIPBlocksBefore: %v", err)
	}
	if n != 2 {
		t.Fatalf("ip_block deleted = %d, want 2", n)
	}

	var remaining int64
	if err := db.Table("ip_block").Count(&remaining).Error; err != nil {
		t.Fatalf("count ip_block: %v", err)
	}
	if remaining != 2 {
		t.Fatalf("ip_block remaining = %d, want 2 (active old + recent revoked)", remaining)
	}
}
