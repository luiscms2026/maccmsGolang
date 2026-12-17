package annex

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestMigrationsWellFormed locks the registration entry: a single migration
// that passes versionledger's list validation (positive, unique, strictly
// ascending), carries the correct version/name, and is reversible.
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("len(Migrations()) = %d, want 1", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	m := ms[0]
	if m.Version != AnnexTableVersion {
		t.Fatalf("Version = %d, want %d", m.Version, AnnexTableVersion)
	}
	if m.Name != annexTableName {
		t.Fatalf("Name = %q, want %q", m.Name, annexTableName)
	}
	if len(m.Up) == 0 {
		t.Fatal("Up is empty: the annex table would never be created")
	}
	if len(m.Down) == 0 || !strings.Contains(strings.Join(m.Down, "\n"), "DROP TABLE IF EXISTS annex") {
		t.Fatal("Down does not undo the annex table (not reversible)")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the annex
// DDL against v11 20260910000002_create_admin_tables.php +
// 20260919000101_add_hash_and_reference_to_annex.php: explicit reentrant
// CREATE TABLE (never AutoMigrate), the v11 field set, the NULL semantics for
// hash/mid/rid (mid=0 → unreferenced → SQL NULL), and the indexes.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS annex",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"disk VARCHAR(20) NOT NULL DEFAULT 'oss'",
		"path VARCHAR(512) NOT NULL DEFAULT ''",
		"hash CHAR(64) NULL DEFAULT NULL",
		"size BIGINT UNSIGNED NOT NULL DEFAULT 0",
		"mime VARCHAR(64) NOT NULL DEFAULT ''",
		"ext VARCHAR(8) NOT NULL DEFAULT ''",
		"original_name VARCHAR(255) NOT NULL DEFAULT ''",
		"mid TINYINT UNSIGNED NULL DEFAULT NULL",
		"rid BIGINT UNSIGNED NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_hash (hash)",
		"KEY idx_path (path(191))",
		"KEY idx_created (created_at)",
		"KEY idx_mid_rid (mid, rid)",
		"KEY idx_mid_created (mid, created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("annex DDL missing %q:\n%s", want, ddl)
		}
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("annex migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}

// TestMigrationVersionAscendsAfterBufferFlush locks the ledger ordering: annex
// is the next strictly-ascending version after the D16 buffer flush ledger,
// without reusing any existing number.
func TestMigrationVersionAscendsAfterBufferFlush(t *testing.T) {
	if AnnexTableVersion <= bufferflush.BufferFlushLogVersion {
		t.Fatalf("AnnexTableVersion %d must be strictly greater than bufferflush %d",
			AnnexTableVersion, bufferflush.BufferFlushLogVersion)
	}
}

// TestMigrationDDLReplayIdempotent is the acceptance "DDL 重放幂等（CREATE TABLE
// IF NOT EXISTS）": the annex migration applied through the versionledger on an
// empty database creates the table, a second Up applies nothing, and the schema
// fingerprint does not drift. The production DDL is MySQL dialect (asserted
// reentrant above via CREATE TABLE IF NOT EXISTS); this test drives the
// versionledger replay mechanism with the SQLite-compatible rendering of the
// same schema (the established initialize/schema_migration_test.go pattern).
func TestMigrationDDLReplayIdempotent(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "annex_replay.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	// The SQLite-compatible rendering of Migrations()'s single version.
	sqliteMigrations := []versionledger.Migration{
		{
			Version: AnnexTableVersion,
			Name:    annexTableName,
			Up:      annexSchemaDDL,
			Down:    []string{`DROP TABLE IF EXISTS annex`},
		},
	}

	svc := versionledger.New(versionledger.NewGormStore(db))
	ctx := context.Background()

	n1, err := svc.Up(ctx, sqliteMigrations)
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("annex") {
		t.Fatal("annex table missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	n2, err := svc.Up(ctx, sqliteMigrations)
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
		t.Fatalf("schema drifted on replay:\n--- first ---\n%s\n--- second ---\n%s", fp1, fp2)
	}
}
