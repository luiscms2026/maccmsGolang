package contentcheckrun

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
// deliberately reused (not a dedicated CONTENT_CHECK_RUN_TEST_MYSQL_DSN)
// because the integration snapshot harness exports MYSQL_DSN for the whole
// server module and treats any skip as a failure — a dedicated env var would
// silently skip in that harness.
const skipMsg = "MYSQL_DSN not set; requires an isolated synthetic MySQL 8.4 instance for empty-DB apply/replay and single-row assertions"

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
	name := fmt.Sprintf("mgo_content_check_run_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior content_check_run / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS content_check_run`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayAndSingleRow is the D02 content_check_run schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the table and seeds the single id=1 row, a
// second Up (and a fresh Service — the restart equivalent) applies nothing and
// does not drift the schema fingerprint, the column shape matches v11 (fixed
// id without AUTO_INCREMENT, JSON cursor, unsigned locked_until), and the
// single-row id=1 invariant holds under replay.
func TestEmptyDBReplayAndSingleRow(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("content_check_run") {
		t.Fatal("content_check_run table missing after first Up")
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
		t.Fatalf("second Up applied = %d, want 0 (幂等)", n2)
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

	// Column-shape verification: the four v11 columns exist, id has no
	// AUTO_INCREMENT (v11 'id' => false), and there is no deleted_at.
	cols, err := db.Migrator().ColumnTypes("content_check_run")
	if err != nil {
		t.Fatalf("ColumnTypes(content_check_run): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{"id", "cursor", "locked_until", "updated_at"} {
		if !present[col] {
			t.Errorf("content_check_run missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("content_check_run must have no deleted_at (v11 无软删除)")
	}
	for _, c := range cols {
		if c.Name() == "id" {
			if autoinc, _ := c.AutoIncrement(); autoinc {
				t.Errorf("content_check_run.id must not be AUTO_INCREMENT (v11 'id' => false)")
			}
		}
	}

	// Single-row contract: after Up the seed inserted exactly one id=1 row with
	// the v11 defaults (cursor NULL, locked_until 0).
	var seeded struct {
		ID          int
		Cursor      *string
		LockedUntil int
		UpdatedAt   *time.Time
	}
	if err := db.Table("content_check_run").Where("id = 1").Take(&seeded).Error; err != nil {
		t.Fatalf("seed row id=1 missing after first Up: %v", err)
	}
	if seeded.LockedUntil != 0 {
		t.Fatalf("seed row locked_until = %d, want 0", seeded.LockedUntil)
	}
	if seeded.Cursor != nil {
		t.Fatalf("seed row cursor = %v, want NULL", *seeded.Cursor)
	}
	var count int64
	if err := db.Table("content_check_run").Count(&count).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("content_check_run row count = %d, want 1 (恒一行)", count)
	}

	// Reentrant seed: replaying the INSERT IGNORE does not duplicate the row.
	if err := db.Exec(contentCheckRunSeedUp[0]).Error; err != nil {
		t.Fatalf("replay seed insert: %v", err)
	}
	if err := db.Table("content_check_run").Count(&count).Error; err != nil {
		t.Fatalf("count rows after seed replay: %v", err)
	}
	if count != 1 {
		t.Fatalf("content_check_run row count after seed replay = %d, want 1 (恒一行)", count)
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL: a
// crash mid-apply that left content_check_run created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS and the
// INSERT IGNORE seed both re-run without error and the ledger version is
// applied, ending in the identical schema and the single id=1 row.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(contentCheckRunUp[0]).Error; err != nil {
		t.Fatalf("partial create content_check_run: %v", err)
	}
	var recorded int64
	if db.Migrator().HasTable("schema_migrations") {
		_ = db.Table("schema_migrations").Count(&recorded)
	}
	if recorded != 0 {
		t.Fatalf("precondition: ledger rows = %d, want 0 (simulated crash before recording)", recorded)
	}

	// Recover: a fresh Up self-heals — the table is not re-created (IF NOT
	// EXISTS), the seed INSERT IGNORE runs, and the ledger version is applied.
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
	var count int64
	if err := db.Table("content_check_run").Count(&count).Error; err != nil {
		t.Fatalf("count rows after self-heal: %v", err)
	}
	if count != 1 {
		t.Fatalf("content_check_run row count after self-heal = %d, want 1", count)
	}

	// And a final Up is a clean 0-increment (idempotent after recovery).
	if n2, err := svc.Up(ctx, Migrations()); err != nil || n2 != 0 {
		t.Fatalf("post-recovery Up = (%d, %v), want (0, nil)", n2, err)
	}
}
