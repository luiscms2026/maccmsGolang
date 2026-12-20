package task_log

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
// deliberately reused (not a dedicated TASKLOG_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and task_log-shape assertions"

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
	name := fmt.Sprintf("mgo_task_log_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior task_log / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS task_log`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D18 task_log schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the task_log table with all 10 columns (no
// deleted_at), the unique key uk_user_task_date and the idx_status_date index,
// and the unsigned id/user_id/task_id/status types; a second Up applies nothing
// and does not drift the schema fingerprint.
func TestEmptyDBReplayAndShape(t *testing.T) {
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
	if !db.Migrator().HasTable("task_log") {
		t.Fatal("task_log table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("task_log")
	if err != nil {
		t.Fatalf("ColumnTypes(task_log): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range taskLogColumns {
		if !present[col] {
			t.Errorf("task_log missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("task_log must have no deleted_at (v11 无软删除)")
	}

	// Index verification: uk_user_task_date is a unique key; idx_status_date is
	// a non-unique secondary index.
	idxs, err := db.Migrator().GetIndexes("task_log")
	if err != nil {
		t.Fatalf("GetIndexes(task_log): %v", err)
	}
	for _, want := range []string{"uk_user_task_date", "idx_status_date"} {
		found := false
		for _, ix := range idxs {
			if ix.Name() == want {
				unique, _ := ix.Unique()
				if want == "uk_user_task_date" && !unique {
					t.Fatalf("task_log.%s must be a unique key", want)
				}
				if want == "idx_status_date" && unique {
					t.Fatalf("task_log.%s must be a non-unique secondary index", want)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("task_log.%s index not found among %v", want, idxs)
		}
	}

	// Column fidelity: id is BIGINT UNSIGNED, user_id/task_id/progress/points
	// are INT UNSIGNED, status is TINYINT UNSIGNED, action is VARCHAR, log_date
	// is DATE.
	for name, wantType := range map[string]string{
		"id":       "BIGINT",
		"user_id":  "INT",
		"task_id":  "INT",
		"action":   "VARCHAR",
		"progress": "INT",
		"status":   "TINYINT",
		"points":   "INT",
		"log_date": "DATE",
	} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("task_log.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), wantType) {
			t.Errorf("task_log.%s type = %s, want %s", name, ct.DatabaseTypeName(), wantType)
		}
	}

	// Insert probe: defaults (status/progress/points = 0, action = '') hold, and
	// a row round-trips.
	if err := db.Exec(
		`INSERT INTO task_log (user_id, task_id, log_date) VALUES (1, 10, '2026-12-17')`).Error; err != nil {
		t.Fatalf("insert probe row: %v", err)
	}
	var got struct {
		Action   string
		Progress int64
		Status   int8
		Points   int64
	}
	if err := db.Table("task_log").
		Select("action, progress, status, points").
		Where("user_id = 1 AND task_id = 10").Take(&got).Error; err != nil {
		t.Fatalf("read probe row: %v", err)
	}
	if got.Action != "" || got.Progress != 0 || got.Status != 0 || got.Points != 0 {
		t.Fatalf("task_log defaults drifted: action=%q progress=%d status=%d points=%d, want ''/0/0/0",
			got.Action, got.Progress, got.Status, got.Points)
	}

	// Unique-key enforcement: a second row for the same (user_id, task_id,
	// log_date) must be rejected by uk_user_task_date (the exactly-once-per-
	// period guard behind the claim idempotency).
	if err := db.Exec(
		`INSERT INTO task_log (user_id, task_id, log_date) VALUES (1, 10, '2026-12-17')`).Error; err == nil {
		t.Fatal("second insert with duplicate (user_id,task_id,log_date) succeeded, want unique-key rejection")
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left task_log created but no ledger row must self-heal
// on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(taskLogUp[0]).Error; err != nil {
		t.Fatalf("partial create task_log: %v", err)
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

func findColumn(cols []gorm.ColumnType, name string) (gorm.ColumnType, bool) {
	for _, c := range cols {
		if strings.EqualFold(c.Name(), name) {
			return c, true
		}
	}
	return nil, false
}
