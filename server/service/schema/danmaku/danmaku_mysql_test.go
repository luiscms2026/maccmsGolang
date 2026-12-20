package danmaku

import (
	"context"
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

// mysqlSkipMsg is the reason recorded when the isolated synthetic MySQL
// instance is not configured; the gate keeps the unit run green without a
// MySQL while the container run (MYSQL_DSN set) executes every assertion for
// real. MYSQL_DSN is deliberately reused (not a dedicated
// DANMAKU_TEST_MYSQL_DSN) because the integration snapshot harness exports
// MYSQL_DSN for the whole server module and treats any skip as a failure — a
// dedicated env var would silently skip in that harness.
const mysqlSkipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/themedisplay and service/schema/collect).
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip(mysqlSkipMsg)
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
	name := fmt.Sprintf("mgo_danmaku_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior danmaku / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS danmaku`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndShape is the D11 schema acceptance: on an isolated empty
// MySQL 8.4 database, applying Migrations() through the versionledger service
// creates the danmaku table with the v11 shape (14 columns, idx_episode /
// idx_user_time indexes, no deleted_at), a second Up applies nothing and does
// not drift the schema fingerprint, and the table accepts the exact row shape
// the D11 danmaku service writes (status=1 approved row and status=0 hidden
// row, FLOAT play_time, VARCHAR(200) text, VARCHAR(45) ip).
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
	if !db.Migrator().HasTable("danmaku") {
		t.Fatal("danmaku table missing after first Up")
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
	// not (v11 two-state status column, no soft delete).
	cols, err := db.Migrator().ColumnTypes("danmaku")
	if err != nil {
		t.Fatalf("ColumnTypes(danmaku): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range danmakuColumns {
		if !present[col] {
			t.Errorf("danmaku missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("danmaku must have no deleted_at (v11 无软删除)")
	}

	// Index-shape verification: idx_episode (vod_id, sid, nid, status) and
	// idx_user_time (user_id, created_at) both exist.
	idxs, err := db.Migrator().GetIndexes("danmaku")
	if err != nil {
		t.Fatalf("GetIndexes(danmaku): %v", err)
	}
	indexNames := make(map[string]bool, len(idxs))
	for _, ix := range idxs {
		indexNames[ix.Name()] = true
	}
	for _, name := range []string{"idx_episode", "idx_user_time"} {
		if !indexNames[name] {
			t.Errorf("danmaku missing index %q", name)
		}
	}

	// Round-trip: the table accepts the exact row shape the D11 service writes.
	// A status=1 approved row and a status=0 hidden row, then a public-list
	// SELECT (status=1 only) returns exactly the approved row.
	if err := db.Exec(`
		INSERT INTO danmaku
		  (vod_id, sid, nid, user_id, user_name, play_time, type, color, text, ip, status, report, created_at)
		VALUES
		  (1, 0, 1, 42, 'member', 12.5, 0, '#FFFFFF', 'hello', '127.0.0.1', 1, 0, '2026-12-20 00:00:00'),
		  (1, 0, 1, 0, '游客', 30.0, 1, '#00FF00', 'pending', '127.0.0.1', 0, 0, '2026-12-20 00:00:01')`).Error; err != nil {
		t.Fatalf("insert danmaku rows: %v", err)
	}
	var visible []struct {
		ID       int64
		PlayTime float64 `gorm:"column:play_time"`
		Text     string  `gorm:"column:text"`
	}
	if err := db.Table("danmaku").
		Where("vod_id = ? AND sid = ? AND nid = ? AND status = ?", 1, 0, 1, 1).
		Order("play_time ASC, id ASC").
		Find(&visible).Error; err != nil {
		t.Fatalf("public list select: %v", err)
	}
	if len(visible) != 1 || visible[0].Text != "hello" || visible[0].PlayTime != 12.5 {
		t.Fatalf("public list select returned %+v, want exactly the approved row {hello 12.5}", visible)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left danmaku created but no ledger row must self-heal
// on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(danmakuUp[0]).Error; err != nil {
		t.Fatalf("partial create danmaku: %v", err)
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
