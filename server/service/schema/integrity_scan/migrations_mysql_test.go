package integrity_scan

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// skipMsg is the reason recorded when the isolated synthetic MySQL instance is
// not configured; the gate keeps the unit run green without a MySQL while the
// container run (MYSQL_DSN set) executes every assertion for real. MYSQL_DSN is
// deliberately reused (not a dedicated INTEGRITY_SCAN_TEST_MYSQL_DSN) because
// the integration snapshot harness exports MYSQL_DSN for the whole server
// module and treats any skip as a failure — a dedicated env var would silently
// skip in that harness (same convention as
// service/schema/ai_response_feedback and service/schema/themedisplay).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip(skipMsg)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse MYSQL_DSN: %v", err)
	}
	if cfg.DBName != "" {
		t.Fatalf("MYSQL_DSN must be a server-level DSN without a database name (ending in '/'), got %q", cfg.DBName)
	}

	adminCfg := *cfg
	admin, err := gorm.Open(gormmysql.Open(adminCfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql server: %v", err)
	}
	name := fmt.Sprintf("mgo_integrity_scan_schema_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci").Error; err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	if s, err := admin.DB(); err == nil {
		_ = s.Close()
	}

	cfg.DBName = name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"

	db, err := gorm.Open(gormmysql.Open(cfg.FormatDSN()), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open mysql db %s: %v", name, err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP DATABASE IF EXISTS `" + name + "`").Error; err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	return db
}

// resetEmpty drops any prior integrity_scan / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS integrity_scan`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBApplyReplayAndShape is the D15 integrity_scan schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the table with the v11 column set and the
// single non-unique secondary index, a second Up (and a fresh Service — the
// restart equivalent) applies nothing and does not drift the schema
// fingerprint, and the ledger records exactly one version row.
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("integrity_scan") {
		t.Fatal("integrity_scan table missing after first Up")
	}
	// Isolation: this slice creates only integrity_scan, never the child
	// integrity_scan_result (sibling F01168 owns it).
	if db.Migrator().HasTable("integrity_scan_result") {
		t.Fatal("integrity_scan_result table must NOT be created by the integrity_scan slice (sibling F01168 owns it)")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: the second Up applies nothing and the schema does not drift.
	n2, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second Up applied = %d, want 0", n2)
	}
	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after second Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}

	// Restart equivalent: a fresh Service over the same database applies nothing.
	svc2 := versionledger.New(versionledger.NewGormStore(db))
	if n3, err := svc2.Up(ctx, Migrations()); err != nil || n3 != 0 {
		t.Fatalf("restart Up = (%d, %v), want (0, nil)", n3, err)
	}

	// Ledger consistency: exactly one version row, with the right version/name.
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != Version {
		t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
	}

	// Column-shape verification: every owned column exists, and deleted_at does
	// not (v11 无软删除).
	cols, err := db.Migrator().ColumnTypes("integrity_scan")
	if err != nil {
		t.Fatalf("ColumnTypes(integrity_scan): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{"id", "status", "requested_by", "manifest_generated_at", "include_vendor", "manifest_file_count", "scanned_file_count", "modified_count", "missing_count", "extra_count", "error_message", "created_at", "started_at", "finished_at"} {
		if !present[col] {
			t.Errorf("integrity_scan missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("integrity_scan must have no deleted_at (v11 无软删除)")
	}

	// Secondary index verification: idx_status (status) exists and is not
	// UNIQUE (a task state machine appends rows by id; many rows share a
	// status).
	idxs, err := db.Migrator().GetIndexes("integrity_scan")
	if err != nil {
		t.Fatalf("GetIndexes(integrity_scan): %v", err)
	}
	indexColumns := map[string][]string{}
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		indexColumns[ix.Name()] = ix.Columns()
		if unique && !primary {
			t.Fatalf("integrity_scan has an unexpected unique index %s (v11 任务表无唯一索引): %+v", ix.Name(), ix)
		}
	}
	if got := strings.Join(indexColumns["idx_status"], ","); got != "status" {
		t.Fatalf("idx_status columns = %q, want %q", got, "status")
	}
}

// TestMySQLPositiveAndNegativeRows exercises the real column contract: the
// queued / done / failed state-machine shapes insert cleanly (queued leaves the
// count columns NULL; done fills them; failed fills error_message), while the
// two v11 type-fidelity boundaries are enforced by MySQL strict mode — a
// negative status is out of range for TINYINT UNSIGNED (error 1264), and
// include_vendor=128 is out of range for the SIGNED TINYINT (proving the column
// is signed, not unsigned, per v11 signed => true).
func TestMySQLPositiveAndNegativeRows(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))
	if _, err := svc.Up(ctx, Migrations()); err != nil {
		t.Fatalf("Up: %v", err)
	}

	// Positive: queued (status omitted → default 0; count columns NULL).
	if err := db.Exec(`INSERT INTO integrity_scan
  (requested_by, created_at)
  VALUES (?, ?)`,
		1, "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("queued insert: %v", err)
	}

	// Positive: done (status=2, full manifest/count metadata, finished_at).
	if err := db.Exec(`INSERT INTO integrity_scan
  (status, requested_by, manifest_generated_at, include_vendor, manifest_file_count, scanned_file_count, modified_count, missing_count, extra_count, created_at, started_at, finished_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		2, 1, "2026-12-19 00:00:00", 1, 1200, 1200, 3, 1, 2, "2026-12-19 00:00:00", "2026-12-19 00:00:01", "2026-12-19 00:00:05",
	).Error; err != nil {
		t.Fatalf("done insert: %v", err)
	}

	// Positive: failed (status=3, error_message, finished_at).
	if err := db.Exec(`INSERT INTO integrity_scan
  (status, requested_by, error_message, created_at, started_at, finished_at)
  VALUES (?, ?, ?, ?, ?, ?)`,
		3, 1, "清单解析失败", "2026-12-19 00:00:00", "2026-12-19 00:00:01", "2026-12-19 00:00:02",
	).Error; err != nil {
		t.Fatalf("failed insert: %v", err)
	}

	var n int64
	if err := db.Table("integrity_scan").Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if n != 3 {
		t.Fatalf("integrity_scan row count = %d, want 3", n)
	}

	// Negative: status is TINYINT UNSIGNED (v11 signed => false); a negative
	// value is out of range and must be rejected by MySQL strict mode (1264)
	// mentioning status — not silently coerced.
	negStatus := `INSERT INTO integrity_scan (status) VALUES (?)`
	negErr := db.Exec(negStatus, -1).Error
	if negErr == nil || !strings.Contains(negErr.Error(), "status") {
		t.Fatalf("negative status insert error = %v, want MySQL 1264 out-of-range mentioning status", negErr)
	}

	// Negative: include_vendor is SIGNED TINYINT (v11 signed => true); 128
	// exceeds the signed tinyint maximum (127) and must be rejected — proving
	// the column was not wrongly declared UNSIGNED.
	negVendor := `INSERT INTO integrity_scan (include_vendor) VALUES (?)`
	negErr2 := db.Exec(negVendor, 128).Error
	if negErr2 == nil || !strings.Contains(negErr2.Error(), "include_vendor") {
		t.Fatalf("include_vendor=128 insert error = %v, want MySQL 1264 out-of-range mentioning include_vendor (signed TINYINT)", negErr2)
	}

	// The rejected rows must not have been written: count stays 3.
	var after int64
	if err := db.Table("integrity_scan").Count(&after).Error; err != nil {
		t.Fatalf("count rows after negatives: %v", err)
	}
	if after != 3 {
		t.Fatalf("row count after rejected inserts = %d, want 3 (no partial write)", after)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left integrity_scan created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(integrityScanUp[0]).Error; err != nil {
		t.Fatalf("partial create integrity_scan: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — the table is not re-created (IF NOT
	// EXISTS) and the ledger version is applied.
	svc := versionledger.New(versionledger.NewGormStore(db))
	n, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("recovery Up: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovery Up applied = %d, want 1", n)
	}
	var after int64
	_ = db.Table("schema_migrations").Count(&after)
	if after != 1 {
		t.Fatalf("ledger rows after self-heal = %d, want 1", after)
	}

	// And a final Up is a clean 0-increment (idempotent after recovery).
	if n2, err := svc.Up(ctx, Migrations()); err != nil || n2 != 0 {
		t.Fatalf("post-recovery Up = (%d, %v), want (0, nil)", n2, err)
	}
}

// TestMySQLRollbackDropsTable is a fault/recovery check on reversibility: after
// applying the migration, RollbackLast removes the integrity_scan table and its
// version record, and a subsequent Up re-creates it to the identical
// fingerprint (the versionledger's rollback-then-replay guarantee).
func TestMySQLRollbackDropsTable(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))
	if _, err := svc.Up(ctx, Migrations()); err != nil {
		t.Fatalf("Up: %v", err)
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint before rollback: %v", err)
	}

	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("integrity_scan") {
		t.Fatal("integrity_scan still exists after RollbackLast")
	}
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions after rollback: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("recorded versions after rollback = %v, want empty", applied)
	}

	// Replay after rollback reproduces the identical schema.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-Up after rollback = (%d, %v), want (1, nil)", n, err)
	}
	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after re-Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("rollback+replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}
}
