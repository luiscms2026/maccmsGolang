package custom_schedule_task

import (
	"context"
	"errors"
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
// deliberately reused (not a dedicated CUSTOM_SCHEDULE_TASK_TEST_MYSQL_DSN)
// because the integration snapshot harness exports MYSQL_DSN for the whole
// server module and treats any skip as a failure — a dedicated env var would
// silently skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and custom_schedule_task-shape assertions"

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
	name := fmt.Sprintf("mgo_custom_schedule_task_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior custom_schedule_task / schema_migrations so the
// test starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS custom_schedule_task`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D16 custom_schedule_task schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the custom_schedule_task table with all 18
// columns (no deleted_at), the uk_name unique key and the idx_due /
// idx_action_type secondary indexes; a second Up applies nothing and does not
// drift the schema fingerprint; and the unique key is actually enforced
// (duplicate name → MySQL 1062) while a distinct name inserts cleanly.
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
	if !db.Migrator().HasTable("custom_schedule_task") {
		t.Fatal("custom_schedule_task table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("custom_schedule_task")
	if err != nil {
		t.Fatalf("ColumnTypes(custom_schedule_task): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range customScheduleTaskColumns {
		if !present[col] {
			t.Errorf("custom_schedule_task missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("custom_schedule_task must have no deleted_at (v11 无软删除)")
	}

	// Column fidelity: id/claim_seq are BIGINT UNSIGNED, name VARCHAR(64),
	// action_type VARCHAR(32), schedule_type VARCHAR(16), interval_sec INT,
	// status TINYINT, created_by INT.
	for name, wantType := range map[string]string{
		"id":            "BIGINT",
		"name":          "VARCHAR",
		"action_type":   "VARCHAR",
		"param":         "JSON",
		"schedule_type": "VARCHAR",
		"interval_sec":  "INT",
		"weeks":         "VARCHAR",
		"hours":         "VARCHAR",
		"status":        "TINYINT",
		"last_status":   "VARCHAR",
		"last_error":    "VARCHAR",
		"claim_seq":     "BIGINT",
		"created_by":    "INT",
	} {
		ct, ok := findColumn(cols, name)
		if !ok {
			t.Fatalf("custom_schedule_task.%s column missing", name)
		}
		if !strings.Contains(strings.ToUpper(ct.DatabaseTypeName()), wantType) {
			t.Errorf("custom_schedule_task.%s type = %s, want %s", name, ct.DatabaseTypeName(), wantType)
		}
	}

	// Index verification: uk_name is the unique key; idx_due and idx_action_type
	// are non-unique secondary indexes.
	idxs, err := db.Migrator().GetIndexes("custom_schedule_task")
	if err != nil {
		t.Fatalf("GetIndexes(custom_schedule_task): %v", err)
	}
	ukOK := false
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		switch ix.Name() {
		case "uk_name":
			if unique {
				ukOK = true
			} else {
				t.Fatalf("uk_name must be UNIQUE: %+v", ix)
			}
		case "idx_due", "idx_action_type":
			if unique {
				t.Fatalf("custom_schedule_task.%s must be a non-unique secondary index", ix.Name())
			}
		}
	}
	if !ukOK {
		t.Fatalf("uk_name unique index not found among %v", idxs)
	}

	// Unique-key enforcement: a row with name='probe_dup' inserts (status=1,
	// claim_seq=0 defaults); a second row with the same name is rejected as
	// MySQL 1062; a distinct name inserts cleanly.
	ins := `INSERT INTO custom_schedule_task
  (name, action_type, param, schedule_type, next_run_at, created_by, created_at, updated_at)
  VALUES (?, 'dummy', '{}', 'interval', '2026-01-01 00:00:00', 1, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`
	if err := db.Exec(ins, "probe_dup").Error; err != nil {
		t.Fatalf("insert probe_dup row: %v", err)
	}
	if err := db.Exec(ins, "probe_other").Error; err != nil {
		t.Fatalf("insert probe_other row: %v", err)
	}
	dupErr := db.Exec(ins, "probe_dup").Error
	if dupErr == nil {
		t.Fatal("duplicate name insert succeeded, want MySQL 1062")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// Defaults: a fresh row has status=1 and claim_seq=0 (v11 defaults).
	var got struct {
		Status   int8
		ClaimSeq int64
	}
	if err := db.Table("custom_schedule_task").
		Select("status, claim_seq").
		Where("name = 'probe_dup'").Take(&got).Error; err != nil {
		t.Fatalf("read probe row: %v", err)
	}
	if got.Status != 1 || got.ClaimSeq != 0 {
		t.Fatalf("custom_schedule_task defaults drifted: status=%d claim_seq=%d, want 1/0", got.Status, got.ClaimSeq)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left custom_schedule_task created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(customScheduleTaskUp[0]).Error; err != nil {
		t.Fatalf("partial create custom_schedule_task: %v", err)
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
