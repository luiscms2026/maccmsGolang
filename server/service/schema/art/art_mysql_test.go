package art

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

// skipMsg is the reason recorded when the isolated synthetic MySQL instance is
// not configured; the gate keeps the unit run green without a MySQL while the
// container run (MYSQL_DSN set) executes every assertion for real. MYSQL_DSN is
// deliberately reused (not a dedicated ART_TEST_MYSQL_DSN) because the
// integration snapshot harness exports MYSQL_DSN for the whole server module
// and treats any skip as a failure — a dedicated env var would silently skip in
// that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and art table shape assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/themedisplay, service/schema/vod and service/schema/collect).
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
	name := fmt.Sprintf("mgo_art_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior art / schema_migrations so the test starts from a
// genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS art`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBApplyReplayAndShape is the D03 schema acceptance for the `art`
// table: on an isolated empty MySQL 8.4 database, applying Migrations() through
// the versionledger service creates the table with the full v11 column set and
// no deleted_at, a second Up (and a restart-equivalent fresh Service) applies
// nothing without drifting the schema fingerprint, the ledger records exactly
// one version, the PK and all v11 indexes exist in the live metadata, and the
// recycled_at soft-delete contract holds (a visible row has NULL recycled_at; a
// recycle-bin row carries a non-NULL timestamp).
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
	if !db.Migrator().HasTable("art") {
		t.Fatal("art table missing after first Up")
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
	if n3, err := versionledger.New(versionledger.NewGormStore(db)).Up(ctx, Migrations()); err != nil || n3 != 0 {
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
	// not (v11 uses recycled_at, not GORM deleted_at).
	cols, err := db.Migrator().ColumnTypes("art")
	if err != nil {
		t.Fatalf("ColumnTypes(art): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{
		"id", "type_id", "type_id_1", "group_id", "name", "sub", "en",
		"status", "letter", "color", "source_name", "author", "pic",
		"pic_thumb", "pic_slide", "pic_screenshot", "blurb", "remarks",
		"jump_url", "tpl", "level", "is_locked", "points", "points_detail",
		"up", "down", "hits", "hits_day", "hits_week", "hits_month",
		"score", "score_all", "score_num", "pwd", "pwd_url", "title", "note",
		"content", "hits_at", "made_at", "recycled_at", "created_at", "updated_at",
	} {
		if !present[col] {
			t.Errorf("art missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("art must have no deleted_at (v11 用 recycled_at 软删)")
	}

	// Index-shape verification: the PK and all v11 KEY indexes exist.
	idxs, err := db.Migrator().GetIndexes("art")
	if err != nil {
		t.Fatalf("GetIndexes(art): %v", err)
	}
	have := make(map[string]bool, len(idxs))
	for _, ix := range idxs {
		have[ix.Name()] = true
	}
	for _, ix := range []string{
		"PRIMARY", "idx_list", "idx_type1", "idx_level", "idx_hits",
		"idx_hits_day", "idx_hits_week", "idx_hits_month", "idx_created",
		"idx_name", "idx_letter", "idx_recycle",
	} {
		if !have[ix] {
			t.Errorf("art missing index %q (have %v)", ix, idxs)
		}
	}

	// Soft-delete contract: a visible row has recycled_at NULL (default); a
	// recycle-bin row carries a non-NULL timestamp, and both remain the same
	// single row (soft delete, not physical delete).
	if err := db.Exec(`INSERT INTO art (type_id, name, en, status) VALUES (1, 'synthetic-art', 'synthetic-art', 1)`).Error; err != nil {
		t.Fatalf("insert visible art row: %v", err)
	}
	var visible struct {
		RecycledAt *time.Time `gorm:"column:recycled_at"`
	}
	if err := db.Table("art").Where("en = ?", "synthetic-art").Take(&visible).Error; err != nil {
		t.Fatalf("read visible art row: %v", err)
	}
	if visible.RecycledAt != nil {
		t.Fatalf("visible row recycled_at = %v, want NULL", visible.RecycledAt)
	}

	if err := db.Exec(`UPDATE art SET recycled_at = NOW() WHERE en = 'synthetic-art'`).Error; err != nil {
		t.Fatalf("set recycled_at: %v", err)
	}
	var recycled struct {
		RecycledAt *time.Time `gorm:"column:recycled_at"`
	}
	if err := db.Table("art").Where("en = ?", "synthetic-art").Take(&recycled).Error; err != nil {
		t.Fatalf("read recycled art row: %v", err)
	}
	if recycled.RecycledAt == nil {
		t.Fatal("recycled row recycled_at = NULL, want non-NULL timestamp")
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left art created but no ledger row must self-heal on
// the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement re-runs
// without error and the ledger version is applied, ending in the identical
// schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(artUp[0]).Error; err != nil {
		t.Fatalf("partial create art: %v", err)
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
