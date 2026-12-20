package aiplaylist

import (
	"context"
	"errors"
	"fmt"
	"os"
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
// deliberately reused (not a dedicated AIPLAYLIST_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness (same convention as themedisplay/collect/vod/aimemberimage).
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay, primary-key and default-value assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/themedisplay's themedisplay_mysql_test.go).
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
	name := fmt.Sprintf("mgo_aiplaylist_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior ai_playlist / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ai_playlist`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D14 ai_playlist schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the ai_playlist table with the v11 shape
// (task_id PK, user_id, ledger_id DEFAULT 0, mode DEFAULT 'text', theme
// DEFAULT '', annex_id DEFAULT 0, type_ids DEFAULT '[]', item_count DEFAULT 12,
// stage/canceled_at/created_at NULL, KEY idx_user_task, no deleted_at, no
// foreign keys, no auto-increment), a second Up applies nothing and does not
// drift the schema fingerprint, the task_id primary key is enforced (duplicate
// task_id → MySQL 1062), and the default-value insert shape holds.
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
	if !db.Migrator().HasTable("ai_playlist") {
		t.Fatal("ai_playlist table missing after first Up")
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

	// Column-shape verification: every owned column exists, deleted_at / id do
	// not, and there is no auto-increment column (PK is task_id, a plain
	// BIGINT). 14-ai.md:36 硬删除 + 条件更新幂等, no soft delete, task_id PK has
	// no surrogate id.
	cols, err := db.Migrator().ColumnTypes("ai_playlist")
	if err != nil {
		t.Fatalf("ColumnTypes(ai_playlist): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range ownedColumns {
		if !present[col] {
			t.Errorf("ai_playlist missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("ai_playlist must have no deleted_at (v11 硬删除)")
	}
	if present["id"] {
		t.Errorf("ai_playlist must have no surrogate id column (PK is task_id)")
	}
	for _, c := range cols {
		if c.Name() == "task_id" {
			if inc, _ := c.AutoIncrement(); inc {
				t.Errorf("task_id must not be auto-increment (PK is ai_task.id)")
			}
		}
	}

	// v11 fact: task_id is the PRIMARY KEY (no separate id column); idx_user_task
	// is the (user_id, task_id) secondary index.
	idxs, err := db.Migrator().GetIndexes("ai_playlist")
	if err != nil {
		t.Fatalf("GetIndexes(ai_playlist): %v", err)
	}
	taskPK := false
	idxUserTask := false
	for _, ix := range idxs {
		if primary, _ := ix.PrimaryKey(); primary && len(ix.Columns()) == 1 && ix.Columns()[0] == "task_id" {
			taskPK = true
		}
		if ix.Name() == "idx_user_task" {
			if cols := ix.Columns(); len(cols) == 2 && cols[0] == "user_id" && cols[1] == "task_id" {
				idxUserTask = true
			}
		}
	}
	if !taskPK {
		t.Fatalf("ai_playlist primary key is not task_id: %v", idxs)
	}
	if !idxUserTask {
		t.Fatalf("ai_playlist missing idx_user_task (user_id, task_id): %v", idxs)
	}

	// Default-value insert shape: a minimal insert (task_id, user_id only) must
	// land the v11 defaults — ledger_id 0, mode 'text', theme '', annex_id 0,
	// type_ids '[]', item_count 12 — and leave stage/canceled_at/created_at NULL.
	if err := db.Exec(
		`INSERT INTO ai_playlist (task_id, user_id) VALUES (1, 7)`).Error; err != nil {
		t.Fatalf("insert minimal playlist row: %v", err)
	}
	var got struct {
		TaskID     int64
		UserID     int64
		LedgerID   int64
		Mode       string
		Theme      string
		AnnexID    int64
		TypeIDs    string
		ItemCount  int
		Stage      *string
		CanceledAt *string
		CreatedAt  *string
	}
	if err := db.Raw(
		`SELECT task_id, user_id, ledger_id, mode, theme, annex_id, type_ids, item_count, stage, canceled_at, created_at FROM ai_playlist WHERE task_id = 1`).Scan(&got).Error; err != nil {
		t.Fatalf("read minimal playlist row: %v", err)
	}
	if got.TaskID != 1 || got.UserID != 7 || got.LedgerID != 0 || got.Mode != "text" || got.Theme != "" ||
		got.AnnexID != 0 || got.TypeIDs != "[]" || got.ItemCount != 12 ||
		got.Stage != nil || got.CanceledAt != nil || got.CreatedAt != nil {
		t.Fatalf("minimal row defaults mismatch: %+v (want task_id=1 user_id=7 ledger_id=0 mode=text theme='' annex_id=0 type_ids='[]' item_count=12 stage/canceled_at/created_at=nil)", got)
	}

	// task_id PK enforcement: a second row with the same task_id is MySQL 1062.
	dupErr := db.Exec(
		`INSERT INTO ai_playlist (task_id, user_id) VALUES (1, 8)`).Error
	if dupErr == nil {
		t.Fatalf("duplicate task_id insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate task_id insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left ai_playlist created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(aiPlaylistUp[0]).Error; err != nil {
		t.Fatalf("partial create ai_playlist: %v", err)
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
