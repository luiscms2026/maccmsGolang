package app_secret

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
// deliberately reused (not a dedicated APP_SECRET_TEST_MYSQL_DSN) because the
// integration snapshot harness (docs/reference/logs/continuous/*/verify.sh)
// exports MYSQL_DSN for the whole server module and treats any skip as a
// failure — a dedicated env var would silently skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and primary-key assertions"

// openMySQL connects to the isolated synthetic MySQL 8.4 instance named by the
// MYSQL_DSN environment variable (a server-level DSN without a database name,
// e.g. root:pw@tcp(mysql:3306)/), creates a dedicated throwaway database, and
// returns a *gorm.DB over it. The test is skipped when MYSQL_DSN is unset (so
// the unit run stays green without a MySQL) but fails — not skips — when it is
// set and unreachable, per the anti-empty-run convention (same as
// service/schema/collect's collect_mysql_test.go and service/schema/vod's
// vod_mysql_test.go).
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
	name := fmt.Sprintf("mgo_app_secret_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior app_secret / schema_migrations so the test starts
// from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS app_secret`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayPrimaryKeyAndRollback is the D01 schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the app_secret table with exactly name / value
// / created_at (no auto-increment id, no updated_at, no deleted_at), a second
// Up (and a fresh Service — the restart equivalent) applies nothing and does
// not drift the schema fingerprint, the PRIMARY KEY (name) is both present and
// enforced (a duplicate name insert is rejected as MySQL 1062), the v11
// INSERT IGNORE first-touch keeps a single winning row under a duplicate race,
// and RollbackLast drops the table so a subsequent Up replays it to the
// identical fingerprint.
func TestEmptyDBReplayPrimaryKeyAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single app_secret migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("app_secret") {
		t.Fatal("app_secret table missing after first Up")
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

	// Column-shape verification: exactly the v11 three columns, and no
	// auto-increment id / updated_at / deleted_at.
	cols, err := db.Migrator().ColumnTypes("app_secret")
	if err != nil {
		t.Fatalf("ColumnTypes(app_secret): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{"name", "value", "created_at"} {
		if !present[col] {
			t.Errorf("app_secret missing column %q", col)
		}
	}
	for _, absent := range []string{"id", "updated_at", "deleted_at"} {
		if present[absent] {
			t.Errorf("app_secret must have no %q column (v11 has none)", absent)
		}
	}

	// PRIMARY KEY (name) exists in the live metadata (single-column PK on name,
	// no surrogate id).
	idxs, err := db.Migrator().GetIndexes("app_secret")
	if err != nil {
		t.Fatalf("GetIndexes(app_secret): %v", err)
	}
	primaryOnName := false
	for _, ix := range idxs {
		primary, _ := ix.PrimaryKey()
		if primary && len(ix.Columns()) == 1 && ix.Columns()[0] == "name" {
			primaryOnName = true
		}
	}
	if !primaryOnName {
		t.Fatalf("app_secret primary key is not (name): %v", idxs)
	}

	// PRIMARY KEY enforcement: a duplicate name insert is rejected as MySQL
	// 1062 (surfaced as gorm.ErrDuplicatedKey under TranslateError).
	if err := db.Exec(
		`INSERT INTO app_secret (name, value, created_at) VALUES ('card', REPEAT('a', 64), NOW())`,
	).Error; err != nil {
		t.Fatalf("seed insert: %v", err)
	}
	dupErr := db.Exec(
		`INSERT INTO app_secret (name, value, created_at) VALUES ('card', REPEAT('b', 64), NOW())`,
	).Error
	if dupErr == nil {
		t.Fatal("duplicate name insert succeeded, want MySQL 1062 (primary key not enforced)")
	}
	if !errors.Is(dupErr, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate name insert error = %v, want gorm.ErrDuplicatedKey (MySQL 1062)", dupErr)
	}

	// v11 first-touch semantics: INSERT IGNORE of a duplicate name silently
	// keeps the single winning row (multi-node concurrent first-generation must
	// converge on one key), rather than erroring or duplicating.
	if err := db.Exec(
		`INSERT IGNORE INTO app_secret (name, value, created_at) VALUES ('card', REPEAT('c', 64), NOW())`,
	).Error; err != nil {
		t.Fatalf("INSERT IGNORE duplicate name: %v", err)
	}
	var n int64
	if err := db.Table("app_secret").Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if n != 1 {
		t.Fatalf("app_secret row count after INSERT IGNORE race = %d, want 1", n)
	}
	var kept string
	if err := db.Table("app_secret").Where("name = ?", "card").Select("value").Scan(&kept).Error; err != nil {
		t.Fatalf("read kept value: %v", err)
	}
	if kept != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("INSERT IGNORE overwrote the winning row: value = %q, want the seeded 'a'*64", kept)
	}

	// RollbackLast drops the table; a subsequent Up replays it to the identical
	// fingerprint (reversible + idempotent).
	rolled, err := svc.RollbackLast(ctx, Migrations())
	if err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if rolled.Version != Version {
		t.Fatalf("RollbackLast version = %d, want %d", rolled.Version, Version)
	}
	if db.Migrator().HasTable("app_secret") {
		t.Fatal("app_secret table still exists after RollbackLast")
	}
	svc3 := versionledger.New(versionledger.NewGormStore(db))
	if n4, err := svc3.Up(ctx, Migrations()); err != nil || n4 != 1 {
		t.Fatalf("replay after rollback = (%d, %v), want (1, nil)", n4, err)
	}
	fp3, err := svc3.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after replay: %v", err)
	}
	if fp1 != fp3 {
		t.Fatalf("rollback+replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left app_secret created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(appSecretUp[0]).Error; err != nil {
		t.Fatalf("partial create app_secret: %v", err)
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
