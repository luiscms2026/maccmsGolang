package integrity_scan_result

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
// deliberately reused (not a dedicated INTEGRITY_SCAN_RESULT_TEST_MYSQL_DSN)
// because the integration snapshot harness exports MYSQL_DSN for the whole
// server module and treats any skip as a failure — a dedicated env var would
// silently skip in that harness (same convention as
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
	name := fmt.Sprintf("mgo_integrity_scan_result_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior integrity_scan_result / schema_migrations so the
// test starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS integrity_scan_result`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBApplyReplayAndShape is the D15 integrity_scan_result schema
// acceptance: on an isolated empty MySQL 8.4 database, applying Migrations()
// through the versionledger service creates the table with the v11 column set
// and the two non-unique secondary indexes, a second Up (and a fresh Service —
// the restart equivalent) applies nothing and does not drift the schema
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
	if !db.Migrator().HasTable("integrity_scan_result") {
		t.Fatal("integrity_scan_result table missing after first Up")
	}
	// Isolation: this slice creates only integrity_scan_result, never the
	// parent integrity_scan (sibling F01167 owns it).
	if db.Migrator().HasTable("integrity_scan") {
		t.Fatal("integrity_scan table must NOT be created by the integrity_scan_result slice (sibling F01167 owns it)")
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
	cols, err := db.Migrator().ColumnTypes("integrity_scan_result")
	if err != nil {
		t.Fatalf("ColumnTypes(integrity_scan_result): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{"id", "scan_id", "category", "path", "expected_sha256", "actual_sha256", "created_at"} {
		if !present[col] {
			t.Errorf("integrity_scan_result missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("integrity_scan_result must have no deleted_at (v11 无软删除)")
	}

	// Secondary index verification: idx_scan (scan_id) and idx_scan_category
	// (scan_id, category) exist, and neither is UNIQUE (difference rows are
	// append-only; the same path may differ across scans).
	idxs, err := db.Migrator().GetIndexes("integrity_scan_result")
	if err != nil {
		t.Fatalf("GetIndexes(integrity_scan_result): %v", err)
	}
	indexColumns := map[string][]string{}
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		indexColumns[ix.Name()] = ix.Columns()
		if unique && !primary {
			t.Fatalf("integrity_scan_result has an unexpected unique index %s (v11 差异行无唯一索引): %+v", ix.Name(), ix)
		}
	}
	if got := strings.Join(indexColumns["idx_scan"], ","); got != "scan_id" {
		t.Fatalf("idx_scan columns = %q, want %q", got, "scan_id")
	}
	if got := strings.Join(indexColumns["idx_scan_category"], ","); got != "scan_id,category" {
		t.Fatalf("idx_scan_category columns = %q, want %q", got, "scan_id,category")
	}
}

// TestMySQLPositiveAndNegativeRows exercises the real column contract: the
// three v11 category shapes insert cleanly (modified carries both hashes,
// missing has expected_sha256 only, extra has actual_sha256 only), while rows
// omitting the NOT NULL scan_id / category are rejected by MySQL strict mode
// (error 1364) rather than silently writing a zero/empty value.
func TestMySQLPositiveAndNegativeRows(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))
	if _, err := svc.Up(ctx, Migrations()); err != nil {
		t.Fatalf("Up: %v", err)
	}

	// Positive: modified (0) — both hashes present.
	if err := db.Exec(`INSERT INTO integrity_scan_result
  (scan_id, category, path, expected_sha256, actual_sha256, created_at)
  VALUES (?, ?, ?, ?, ?, ?)`,
		1, 0, "app/BaseController.php",
		strings.Repeat("a", 64), strings.Repeat("b", 64), "2026-12-19 00:00:00",
	).Error; err != nil {
		t.Fatalf("modified insert: %v", err)
	}
	// Positive: missing (1) — expected_sha256 present, actual_sha256 NULL.
	if err := db.Exec(`INSERT INTO integrity_scan_result
  (scan_id, category, path, expected_sha256, actual_sha256, created_at)
  VALUES (?, ?, ?, ?, NULL, ?)`,
		1, 1, "app/Missing.php", strings.Repeat("c", 64), "2026-12-19 00:00:01",
	).Error; err != nil {
		t.Fatalf("missing insert: %v", err)
	}
	// Positive: extra (2) — expected_sha256 NULL, actual_sha256 present.
	if err := db.Exec(`INSERT INTO integrity_scan_result
  (scan_id, category, path, expected_sha256, actual_sha256, created_at)
  VALUES (?, ?, ?, NULL, ?, ?)`,
		1, 2, "app/Extra.php", strings.Repeat("d", 64), "2026-12-19 00:00:02",
	).Error; err != nil {
		t.Fatalf("extra insert: %v", err)
	}
	var n int64
	if err := db.Table("integrity_scan_result").Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if n != 3 {
		t.Fatalf("integrity_scan_result row count = %d, want 3", n)
	}

	// Negative: scan_id is NOT NULL with no default; omitting it must be
	// rejected by MySQL strict mode (1364) mentioning scan_id.
	omitScanID := `INSERT INTO integrity_scan_result (category, path) VALUES (?, ?)`
	omitErr := db.Exec(omitScanID, 0, "app/X.php").Error
	if omitErr == nil || !strings.Contains(omitErr.Error(), "scan_id") {
		t.Fatalf("omit scan_id insert error = %v, want MySQL 1364 mentioning scan_id", omitErr)
	}

	// Negative: category is NOT NULL with no default; omitting it must be
	// rejected by MySQL strict mode (1364) mentioning category.
	omitCategory := `INSERT INTO integrity_scan_result (scan_id, path) VALUES (?, ?)`
	omitErr2 := db.Exec(omitCategory, 1, "app/Y.php").Error
	if omitErr2 == nil || !strings.Contains(omitErr2.Error(), "category") {
		t.Fatalf("omit category insert error = %v, want MySQL 1364 mentioning category", omitErr2)
	}

	// The rejected rows must not have been written: count stays 3.
	var after int64
	if err := db.Table("integrity_scan_result").Count(&after).Error; err != nil {
		t.Fatalf("count rows after negatives: %v", err)
	}
	if after != 3 {
		t.Fatalf("row count after rejected inserts = %d, want 3 (no partial write)", after)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left integrity_scan_result created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// statement re-runs without error and the ledger version is applied, ending in
// the identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(integrityScanResultUp[0]).Error; err != nil {
		t.Fatalf("partial create integrity_scan_result: %v", err)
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
// applying the migration, RollbackLast removes the integrity_scan_result table
// and its version record, and a subsequent Up re-creates it to the identical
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
	if db.Migrator().HasTable("integrity_scan_result") {
		t.Fatal("integrity_scan_result still exists after RollbackLast")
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
