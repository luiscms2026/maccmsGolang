package collect_run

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
// deliberately reused (not a dedicated COLLECT_RUN_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and collect_run-shape assertions"

// collectRunColumns is the authoritative collect_run column list (v11 final
// shape; no structural ALTER touches collect_run, so the CREATE already carries
// every column).
var collectRunColumns = []string{
	"id", "collect_id", "status", "param", "current_page", "total_pages",
	"success_count", "skipped_count", "failed_count", "last_error",
	"created_at", "updated_at",
}

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/collect's collect_mysql_test.go).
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
	name := fmt.Sprintf("mgo_collect_run_schema_%d", time.Now().UnixNano())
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

// columnType returns the MySQL COLUMN_TYPE (e.g. "int unsigned", "json",
// "bigint unsigned") of the given column, queried from information_schema so
// the exact materialized type is verified on the real dialect.
func columnType(t *testing.T, db *gorm.DB, table, column string) string {
	t.Helper()
	var ct string
	if err := db.Raw(`SELECT COLUMN_TYPE FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?`, table, column).Scan(&ct).Error; err != nil {
		t.Fatalf("query %s.%s COLUMN_TYPE: %v", table, column, err)
	}
	return strings.ToLower(strings.TrimSpace(ct))
}

// TestEmptyDBApplyReplayAndShape is the D10 collect_run schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the collect_run table, a second Up (and a fresh
// Service — the restart equivalent) applies nothing and does not drift the
// schema fingerprint, all twelve columns and the two non-unique KEYs are
// present with the exact v11 materialized types, the JSON column is genuinely a
// MySQL JSON type (invalid JSON is rejected), and the v11 state-machine /
// no-FK / no-UK facts hold: a NULL collect_id and an out-of-range status are
// rejected while two identical rows insert freely (no unique key dedupes them).
func TestEmptyDBApplyReplayAndShape(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("collect_run") {
		t.Fatal("collect_run table missing after first Up")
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

	// Restart: a fresh Service over the same database applies nothing.
	svc2 := versionledger.New(versionledger.NewGormStore(db))
	if n3, err := svc2.Up(ctx, Migrations()); err != nil || n3 != 0 {
		t.Fatalf("restart Up = (%d, %v), want (0, nil)", n3, err)
	}

	// Ledger consistency: exactly one version row, the right version/name.
	applied, err := svc.AppliedVersions(ctx)
	if err != nil {
		t.Fatalf("AppliedVersions: %v", err)
	}
	if len(applied) != 1 || applied[0] != Version {
		t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
	}

	// Column presence + exact materialized types (information_schema).
	cols, err := db.Migrator().ColumnTypes("collect_run")
	if err != nil {
		t.Fatalf("ColumnTypes(collect_run): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range collectRunColumns {
		if !present[col] {
			t.Errorf("collect_run missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("collect_run must have no deleted_at (v11 无软删除)")
	}

	wantTypes := map[string]string{
		"id":            "bigint unsigned",
		"collect_id":    "int unsigned",
		"status":        "tinyint unsigned",
		"param":         "json",
		"current_page":  "int unsigned",
		"total_pages":   "int unsigned",
		"success_count": "int unsigned",
		"skipped_count": "int unsigned",
		"failed_count":  "int unsigned",
		"last_error":    "text",
		"created_at":    "datetime",
		"updated_at":    "datetime",
	}
	for col, want := range wantTypes {
		if got := columnType(t, db, "collect_run", col); got != want {
			t.Errorf("collect_run.%s COLUMN_TYPE = %q, want %q", col, got, want)
		}
	}

	// Index verification: idx_collect_created and idx_status exist as plain
	// (non-unique) KEYs; the only unique constraint is the PK (id).
	idxs, err := db.Migrator().GetIndexes("collect_run")
	if err != nil {
		t.Fatalf("GetIndexes(collect_run): %v", err)
	}
	seen := make(map[string]bool, len(idxs))
	for _, ix := range idxs {
		seen[ix.Name()] = true
		if ix.Name() != "PRIMARY" {
			if unique, _ := ix.Unique(); unique {
				t.Fatalf("non-primary index %q must not be unique (v11 KEY, not UNIQUE): %+v", ix.Name(), ix)
			}
		}
	}
	for _, want := range []string{"idx_collect_created", "idx_status"} {
		if !seen[want] {
			t.Fatalf("index %q not found among %v", want, idxs)
		}
	}

	// Positive 1: a full run row (param snapshot, counters, last_error) inserts
	// cleanly and lands with exactly the written values.
	if err := db.Exec(
		`INSERT INTO collect_run (collect_id, status, param, current_page, total_pages, success_count, skipped_count, failed_count, last_error, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		7, 1, `{"ac":"all"}`, 3, 10, 40, 2, 1, "timeout", "2026-12-20 00:00:00", "2026-12-20 00:01:00",
	).Error; err != nil {
		t.Fatalf("full row insert: %v", err)
	}
	var id int64
	var collectID, status, currentPage, totalPages, success, skipped, failed int
	var paramAC, lastError string
	if err := db.Raw(
		`SELECT id, collect_id, status, JSON_UNQUOTE(JSON_EXTRACT(param, '$.ac')), current_page, total_pages, success_count, skipped_count, failed_count, COALESCE(last_error, '') FROM collect_run WHERE collect_id = 7`,
	).Row().Scan(&id, &collectID, &status, &paramAC, &currentPage, &totalPages, &success, &skipped, &failed, &lastError); err != nil {
		t.Fatalf("read full row: %v", err)
	}
	if id <= 0 {
		t.Fatalf("full row id = %d, want a positive auto-increment id", id)
	}
	if collectID != 7 || status != 1 || paramAC != "all" || currentPage != 3 || totalPages != 10 || success != 40 || skipped != 2 || failed != 1 || lastError != "timeout" {
		t.Fatalf("full row = (collect_id=%d status=%d param.ac=%q page=%d/%d s=%d sk=%d f=%d err=%q), want written values", collectID, status, paramAC, currentPage, totalPages, success, skipped, failed, lastError)
	}

	// Positive 2: a minimal row (only collect_id) lands with v11 defaults —
	// status=0 (queued), counters 0, nullable columns NULL — and two identical
	// minimal rows coexist (collect_run has no unique key).
	for i := 0; i < 2; i++ {
		if err := db.Exec(`INSERT INTO collect_run (collect_id) VALUES (8)`).Error; err != nil {
			t.Fatalf("minimal insert: %v", err)
		}
	}
	var minStatus, minPage, minSuccess int
	var minParam, minLastError, minCreatedAt, minUpdatedAt *string
	if err := db.Raw(
		`SELECT status, param, current_page, success_count, last_error, created_at, updated_at FROM collect_run WHERE collect_id = 8 LIMIT 1`,
	).Row().Scan(&minStatus, &minParam, &minPage, &minSuccess, &minLastError, &minCreatedAt, &minUpdatedAt); err != nil {
		t.Fatalf("read minimal row: %v", err)
	}
	if minStatus != 0 || minPage != 0 || minSuccess != 0 {
		t.Fatalf("minimal row defaults = (status=%d page=%d success=%d), want (0,0,0)", minStatus, minPage, minSuccess)
	}
	if minParam != nil || minLastError != nil || minCreatedAt != nil || minUpdatedAt != nil {
		t.Fatalf("omitted nullable columns must be NULL, got param=%v last_error=%v created_at=%v updated_at=%v", minParam, minLastError, minCreatedAt, minUpdatedAt)
	}

	// Negative 1: collect_id is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO collect_run (collect_id) VALUES (NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL collect_id insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: status is TINYINT UNSIGNED — a value above 255 is out of
	// range and must be rejected (state machine has no such status).
	if err := db.Exec(`INSERT INTO collect_run (collect_id, status) VALUES (9, 256)`).Error; err == nil || !strings.Contains(strings.ToLower(err.Error()), "out of range") {
		t.Fatalf("out-of-range status insert error = %v, want MySQL 1264 out of range", err)
	}

	// Negative 3: param is a real JSON column — malformed JSON must be rejected.
	if err := db.Exec(`INSERT INTO collect_run (collect_id, param) VALUES (10, 'not-json')`).Error; err == nil || !strings.Contains(strings.ToLower(err.Error()), "json") {
		t.Fatalf("invalid JSON param insert error = %v, want MySQL 3140 invalid JSON text", err)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the collect_run table created but no ledger row
// must self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS
// re-runs without error and the ledger version is recorded, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the single statement ran but before the ledger row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(collectRunTableUp[0]).Error; err != nil {
		t.Fatalf("partial create collect_run: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — the table is not re-created (IF NOT
	// EXISTS) and the ledger row is applied.
	svc := versionledger.New(versionledger.NewGormStore(db))
	n, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("recovery Up: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovery Up applied = %d, want 1", n)
	}
	if !db.Migrator().HasTable("collect_run") {
		t.Fatal("collect_run table missing after self-heal")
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

// TestRollbackLastThenUpRestoresFingerprint proves the collect_run migration is
// truly reversible through the versionledger: after a successful apply,
// RollbackLast drops the table and removes the version record, and a subsequent
// Up replays the DDL to the identical schema fingerprint (the DROP TABLE IF
// EXISTS Down is exercised for real, not just asserted as a string).
func TestRollbackLastThenUpRestoresFingerprint(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	svc := versionledger.New(versionledger.NewGormStore(db))

	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("apply = (%d, %v), want (1, nil)", n, err)
	}
	fpBefore, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint before rollback: %v", err)
	}

	// Roll back the head: table dropped, version record removed.
	m, err := svc.RollbackLast(ctx, Migrations())
	if err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if m.Version != Version {
		t.Fatalf("RollbackLast version = %d, want %d", m.Version, Version)
	}
	if db.Migrator().HasTable("collect_run") {
		t.Fatal("collect_run table still present after RollbackLast (Down must drop it)")
	}
	if applied, err := svc.AppliedVersions(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("applied versions after rollback = (%v, %v), want (0, nil)", applied, err)
	}

	// Re-apply: the reentrant Up recreates the table and restores the exact
	// fingerprint.
	if n, err := svc.Up(ctx, Migrations()); err != nil || n != 1 {
		t.Fatalf("re-apply = (%d, %v), want (1, nil)", n, err)
	}
	if !db.Migrator().HasTable("collect_run") {
		t.Fatal("collect_run table missing after re-apply")
	}
	fpAfter, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after re-apply: %v", err)
	}
	if fpBefore != fpAfter {
		t.Fatalf("rollback + re-apply drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fpBefore, fpAfter)
	}
}
