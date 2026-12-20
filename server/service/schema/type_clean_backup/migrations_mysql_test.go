package type_clean_backup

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
// deliberately reused (not a dedicated TYPE_CLEAN_BACKUP_TEST_MYSQL_DSN)
// because the integration snapshot harness exports MYSQL_DSN for the whole
// server module and treats any skip as a failure — a dedicated env var would
// silently skip in that harness (same convention as
// service/schema/ai_response_feedback and service/schema/collect).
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
	name := fmt.Sprintf("mgo_type_clean_backup_schema_%d", time.Now().UnixNano())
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

// resetEmpty drops any prior type_clean_backup / schema_migrations so the test
// starts from a genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS type_clean_backup`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBApplyReplayAndShape is the D03 type_clean_backup schema acceptance:
// on an isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the table with the v11 column set and no unique
// key / no secondary index, a second Up (and a fresh Service — the restart
// equivalent) applies nothing and does not drift the schema fingerprint, a
// representative clean-backup row inserts with the JSON payload and NULL
// created_at default, and the ledger records exactly one version row.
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
	if !db.Migrator().HasTable("type_clean_backup") {
		t.Fatal("type_clean_backup table missing after first Up")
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
	cols, err := db.Migrator().ColumnTypes("type_clean_backup")
	if err != nil {
		t.Fatalf("ColumnTypes(type_clean_backup): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{"id", "admin_id", "deleted_count", "payload", "created_at"} {
		if !present[col] {
			t.Errorf("type_clean_backup missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("type_clean_backup must have no deleted_at (v11 无软删除)")
	}

	// Index verification: only the PRIMARY KEY — no unique key, no secondary
	// index (append-only audit table).
	idxs, err := db.Migrator().GetIndexes("type_clean_backup")
	if err != nil {
		t.Fatalf("GetIndexes(type_clean_backup): %v", err)
	}
	for _, ix := range idxs {
		unique, _ := ix.Unique()
		primary, _ := ix.PrimaryKey()
		if !primary {
			t.Fatalf("type_clean_backup has an unexpected non-primary index %s (v11 无二级索引): %+v", ix.Name(), ix)
		}
		if unique && !primary {
			t.Fatalf("type_clean_backup has an unexpected unique index %s (v11 无唯一键): %+v", ix.Name(), ix)
		}
	}

	// Representative write: a clean-backup row with the v11 payload shape and
	// the NULL created_at default. The payload mirrors typedupe.BackupPayload.
	seed := `INSERT INTO type_clean_backup (admin_id, deleted_count, payload) VALUES (7, 2, '{"types":[],"i18n":[],"actions":[{"keep_id":1,"delete_ids":[2,3]}],"repointed":{"content":4,"children":0,"union_ids":1}}')`
	if err := db.Exec(seed).Error; err != nil {
		t.Fatalf("seed insert: %v", err)
	}
	var n int64
	if err := db.Table("type_clean_backup").Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if n != 1 {
		t.Fatalf("type_clean_backup row count = %d, want 1", n)
	}
	// created_at is NULL when not supplied (v11 default NULL), and the payload
	// JSON round-trips the expected keys.
	var gotAdmin int64
	var gotPayload string
	var gotCreatedAt *time.Time
	if err := db.Table("type_clean_backup").
		Select("admin_id", "payload", "created_at").
		Row().Scan(&gotAdmin, &gotPayload, &gotCreatedAt); err != nil {
		t.Fatalf("scan seeded row: %v", err)
	}
	if gotAdmin != 7 {
		t.Fatalf("admin_id = %d, want 7", gotAdmin)
	}
	if gotCreatedAt != nil {
		t.Fatalf("created_at = %v, want NULL default", gotCreatedAt)
	}
	for _, key := range []string{"\"types\"", "\"i18n\"", "\"actions\"", "\"repointed\"", "\"content\"", "\"children\"", "\"union_ids\""} {
		if !strings.Contains(gotPayload, key) {
			t.Errorf("payload missing %s: %s", key, gotPayload)
		}
	}
}

// TestMySQLPartialApplySelfHeals is a fault injection on the real MySQL DDL:
// a crash mid-apply that left type_clean_backup created but no ledger row must
// self-heal on the next Up — the reentrant CREATE TABLE IF NOT EXISTS statement
// re-runs without error and the ledger version is applied, ending in the
// identical schema.
func TestMySQLPartialApplySelfHeals(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	// Simulate a crash after the CREATE succeeded but before the version row
	// was recorded (MySQL DDL is not transactional).
	if err := db.Exec(typeCleanBackupUp[0]).Error; err != nil {
		t.Fatalf("partial create type_clean_backup: %v", err)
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
// applying the migration, RollbackLast removes the type_clean_backup table and
// its version record, and a subsequent Up re-creates it to the identical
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
	if db.Migrator().HasTable("type_clean_backup") {
		t.Fatal("type_clean_backup still exists after RollbackLast")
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
