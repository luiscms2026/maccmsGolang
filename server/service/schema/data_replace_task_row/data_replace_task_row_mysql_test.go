package data_replace_task_row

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
// container run (MYSQL_DSN set) executes every assertion for real.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and shape assertions"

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
	name := fmt.Sprintf("mgo_drtr_schema_%d", time.Now().UnixNano())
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

// TestEmptyDBApplyReplayAndShape is the D16 schema acceptance for the
// data_replace_task_row table: on an isolated empty MySQL 8.4 database,
// applying Migrations() through the versionledger service creates the table, a
// second Up (and a fresh Service — the restart equivalent) applies nothing and
// does not drift the schema fingerprint, the final v11 shape (merged
// MEDIUMTEXT old_value/current_value, KEY idx_task, no foreign key, no
// soft-delete) holds against the live schema, and the NOT NULL / NULL-ability /
// auto-increment semantics match the service layer's writes
// (service/jobs/datareplace).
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
	if !db.Migrator().HasTable("data_replace_task_row") {
		t.Fatal("data_replace_task_row table missing after first Up")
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
	n3, err := svc2.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("restart Up: %v", err)
	}
	if n3 != 0 {
		t.Fatalf("restart Up applied = %d, want 0", n3)
	}
	fp3, err := svc2.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after restart: %v", err)
	}
	if fp1 != fp3 {
		t.Fatalf("restart drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}

	// Column shape: all seven columns exist, with the merged MEDIUMTEXT type and
	// the v11 nullable / default semantics.
	cols, err := db.Migrator().ColumnTypes("data_replace_task_row")
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	byName := make(map[string]gorm.ColumnType, len(cols))
	for _, c := range cols {
		byName[c.Name()] = c
	}
	for _, want := range []string{"id", "task_id", "row_id", "status", "old_value", "current_value", "created_at"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("data_replace_task_row.%s column missing: %v", want, colNamesDRTR(cols))
		}
	}
	// The merged widen ALTER (issue #253): old_value/current_value are MEDIUMTEXT,
	// wide enough to snapshot vod.content / art.content (TEXT would be 64KB).
	for _, col := range []string{"old_value", "current_value"} {
		dt := strings.ToUpper(byName[col].DatabaseTypeName())
		if dt != "MEDIUMTEXT" && dt != "LONGTEXT" {
			t.Fatalf("data_replace_task_row.%s type = %s, want MEDIUMTEXT (final v11 shape after widen)", col, byName[col].DatabaseTypeName())
		}
		nullable, _ := byName[col].Nullable()
		if !nullable {
			t.Fatalf("data_replace_task_row.%s must be NULL-able (v11 null default): %+v", col, byName[col])
		}
	}
	// status default 0, id auto-increment.
	if def, _ := byName["status"].DefaultValue(); def != "0" {
		t.Fatalf("data_replace_task_row.status default = %q, want 0", def)
	}
	autoinc, _ := byName["id"].AutoIncrement()
	if !autoinc {
		t.Fatalf("data_replace_task_row.id must be AUTO_INCREMENT")
	}

	// KEY idx_task exists and is a plain (non-unique) index; the only unique
	// index is the primary key.
	idxs, err := db.Migrator().GetIndexes("data_replace_task_row")
	if err != nil {
		t.Fatalf("GetIndexes: %v", err)
	}
	foundTask := false
	for _, ix := range idxs {
		if ix.Name() == "idx_task" {
			unique, _ := ix.Unique()
			primary, _ := ix.PrimaryKey()
			if unique || primary {
				t.Fatalf("idx_task must be a plain secondary index, got unique=%t pk=%t", unique, primary)
			}
			foundTask = true
		}
	}
	if !foundTask {
		t.Fatalf("idx_task index not found among %v", idxs)
	}

	// No foreign key and no soft-delete column (v11 facts).
	hasFK := db.Raw(`SELECT COUNT(*) FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'data_replace_task_row' AND REFERENCED_TABLE_NAME IS NOT NULL`).Row()
	var fkCount int64
	if err := hasFK.Scan(&fkCount); err != nil {
		t.Fatalf("query FK: %v", err)
	}
	if fkCount != 0 {
		t.Fatalf("data_replace_task_row has %d foreign keys, want 0 (v11 soft reference)", fkCount)
	}
	if _, ok := byName["deleted_at"]; ok {
		t.Fatal("data_replace_task_row must not have a deleted_at column")
	}

	// Write-path semantics: a replaced row (status=0, current_value NULL) and a
	// skipped row (status=1, current_value set) both insert; id auto-increments;
	// a long (>64KB) old_value proves the MEDIUMTEXT widen holds a long content
	// column that TEXT could not.
	longVal := strings.Repeat("a", 70000)
	if err := db.Exec(
		`INSERT INTO data_replace_task_row (task_id, row_id, status, old_value, current_value, created_at) VALUES (?, ?, 0, ?, NULL, ?)`,
		1, 100, longVal, "2026-12-16 00:00:00",
	).Error; err != nil {
		t.Fatalf("insert replaced row with 70KB old_value: %v (MEDIUMTEXT widen not merged?)", err)
	}
	if err := db.Exec(
		`INSERT INTO data_replace_task_row (task_id, row_id, status, old_value, current_value, created_at) VALUES (?, ?, 1, ?, ?, ?)`,
		1, 101, "phase1-value", "phase2-current", "2026-12-16 00:00:01",
	).Error; err != nil {
		t.Fatalf("insert skipped row: %v", err)
	}

	type got struct {
		ID           uint64
		Status       uint8
		OldValue     string
		CurrentValue *string
	}
	var rows []got
	if err := db.Raw(`SELECT id, status, old_value, current_value FROM data_replace_task_row ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows read = %d, want 2", len(rows))
	}
	if rows[0].Status != 0 || rows[0].OldValue != longVal || rows[0].CurrentValue != nil {
		t.Fatalf("replaced row = %+v, want status=0 old=70KB current=NULL", rows[0])
	}
	if rows[1].Status != 1 || rows[1].OldValue != "phase1-value" || rows[1].CurrentValue == nil || *rows[1].CurrentValue != "phase2-current" {
		t.Fatalf("skipped row = %+v, want status=1 old=phase1-value current=phase2-current", rows[1])
	}
	if rows[0].ID >= rows[1].ID {
		t.Fatalf("id not auto-incrementing: %d then %d", rows[0].ID, rows[1].ID)
	}

	// Negative: task_id / row_id are NOT NULL — omitting them is rejected.
	if err := db.Exec(`INSERT INTO data_replace_task_row (row_id, status) VALUES (1, 0)`).Error; err == nil {
		t.Fatal("insert without task_id succeeded, want NOT NULL rejection")
	}
	if err := db.Exec(`INSERT INTO data_replace_task_row (task_id, status) VALUES (1, 0)`).Error; err == nil {
		t.Fatal("insert without row_id succeeded, want NOT NULL rejection")
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left the table created but no ledger row must self-heal
// on the next Up — the reentrant CREATE TABLE IF NOT EXISTS re-runs without
// error and the version is recorded, ending in the identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()

	// Simulate a crash after the CREATE statement but before the ledger row.
	if err := db.Exec(dataReplaceTaskRowUp[0]).Error; err != nil {
		t.Fatalf("partial create data_replace_task_row: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	svc := versionledger.New(versionledger.NewGormStore(db))
	n, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("recovery Up: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovery Up applied = %d, want 1", n)
	}
	if !db.Migrator().HasTable("data_replace_task_row") {
		t.Fatal("data_replace_task_row missing after self-heal")
	}
	var after int64
	_ = db.Table("schema_migrations").Count(&after)
	if after != 1 {
		t.Fatalf("ledger rows after self-heal = %d, want 1", after)
	}

	if n2, err := svc.Up(ctx, Migrations()); err != nil || n2 != 0 {
		t.Fatalf("post-recovery Up = (%d, %v), want (0, nil)", n2, err)
	}
}

func colNamesDRTR(cols []gorm.ColumnType) []string {
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Name())
	}
	return out
}
