package content_unlock

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger's list validation (positive, unique,
// strictly ascending versions) and carries non-empty Up/Down (reversible).
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("len(Migrations()) = %d, want 1", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	m := ms[0]
	if m.Version != Version {
		t.Fatalf("Version = %d, want %d", m.Version, Version)
	}
	if m.Name == "" {
		t.Fatal("migration name is empty")
	}
	if len(m.Up) == 0 {
		t.Fatal("Up is empty: the content_unlock table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// content_unlock DDL against the merged v11 shape (20260918000101 base +
// 20261001010001 episode coordinates): explicit CREATE TABLE (not AutoMigrate),
// the PK id, the 6-column UNIQUE KEY uk_user_content, the merged sid/nid
// columns, and the InnoDB/utf8mb4 engine/charset. It also locks the v11 facts:
// no deleted_at soft-delete column, no foreign keys, no updated_at.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS content_unlock",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"user_id INT UNSIGNED NOT NULL DEFAULT 0",
		"mid VARCHAR(10) NOT NULL DEFAULT ''",
		"dimension VARCHAR(10) NOT NULL DEFAULT ''",
		"target_id INT UNSIGNED NOT NULL DEFAULT 0",
		"sid TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"nid SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"points INT UNSIGNED NOT NULL DEFAULT 0",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_user_content (user_id, mid, dimension, target_id, sid, nid)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("content_unlock DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS content_unlock") {
		t.Errorf("content_unlock Down missing DROP TABLE IF EXISTS content_unlock:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("content_unlock migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 facts: no soft-delete column, no foreign keys, no updated_at.
	for _, absent := range []string{"deleted_at", "updated_at", "FOREIGN KEY", "CONSTRAINT"} {
		if strings.Contains(ddl, absent) {
			t.Errorf("content_unlock DDL must not contain %q (v11 has none):\n%s", absent, ddl)
		}
	}
}

// sqliteProbeMigration mirrors Migrations()'s version numbering and name with
// SQLite-compatible DDL, so the slice's ordering and the versionledger
// application/replay/restart behaviors can be exercised without a MySQL server
// (the MySQL dialect of the real DDL is proven by content_unlock_mysql_test.go).
func sqliteProbeMigration() []versionledger.Migration {
	m := Migrations()[0]
	return []versionledger.Migration{{
		Version: m.Version,
		Name:    m.Name,
		Up:      []string{`CREATE TABLE IF NOT EXISTS content_unlock_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS content_unlock_probe`},
	}}
}

// openSQLite opens a temp-file SQLite database for the slice's SQLite
// compatibility checks.
func openSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "schema.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// TestVersionLedgerSQLiteCompatibility drives the content_unlock slice's
// version numbering through the shared versionledger service on SQLite: the
// first Up applies the version, a second Up (and a fresh Service — the restart
// equivalent) applies nothing and keeps the fingerprint stable, and a
// duplicate / out-of-order / backward gap-fill list is rejected before any
// write. The real MySQL DDL and unique-key enforcement are covered by
// content_unlock_mysql_test.go.
func TestVersionLedgerSQLiteCompatibility(t *testing.T) {
	ctx := context.Background()

	t.Run("apply_then_replay_zero_increment", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigration()

		n1, err := svc.Up(ctx, probes)
		if err != nil {
			t.Fatalf("first Up: %v", err)
		}
		if n1 != 1 {
			t.Fatalf("first Up applied = %d, want 1", n1)
		}
		fp1, err := svc.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint after first Up: %v", err)
		}

		n2, err := svc.Up(ctx, probes)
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
	})

	t.Run("restart_applies_zero_increment", func(t *testing.T) {
		db := openSQLite(t)
		probes := sqliteProbeMigration()

		svc1 := versionledger.New(versionledger.NewGormStore(db))
		if n, err := svc1.Up(ctx, probes); err != nil || n != 1 {
			t.Fatalf("first Up = (%d, %v), want (1, nil)", n, err)
		}
		fp1, err := svc1.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint before restart: %v", err)
		}

		svc2 := versionledger.New(versionledger.NewGormStore(db))
		n2, err := svc2.Up(ctx, probes)
		if err != nil {
			t.Fatalf("restart Up: %v", err)
		}
		if n2 != 0 {
			t.Fatalf("restart Up applied = %d, want 0", n2)
		}
		fp2, err := svc2.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint after restart: %v", err)
		}
		if fp1 != fp2 {
			t.Fatalf("restart drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
		}
	})

	t.Run("duplicate_version_rejected_before_write", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigration()
		probes = append(probes, probes[0]) // duplicate version
		_, err := svc.Up(ctx, probes)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
			t.Fatalf("Up(duplicate) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrDuplicateVersion), err)
		}
		var n int64
		if db.Migrator().HasTable("schema_migrations") {
			_ = db.Table("schema_migrations").Count(&n)
		}
		if n != 0 || db.Migrator().HasTable("content_unlock_probe") {
			t.Fatalf("duplicate list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("content_unlock_probe"))
		}
	})

	t.Run("backward_gap_fill_rejected_after_apply", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigration()
		if _, err := svc.Up(ctx, probes); err != nil {
			t.Fatalf("Up: %v", err)
		}
		gap := []versionledger.Migration{
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS content_unlock_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS content_unlock_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("content_unlock_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
