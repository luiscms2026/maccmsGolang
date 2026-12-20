package data_replace_task_row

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
		t.Fatal("Up is empty: the data_replace_task_row table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the DDL against v11
// database/migrations/20260918001501_create_data_replace_task_tables.php (the
// row-table block) with the later widen ALTER
// (20261005000101_widen_data_replace_task_row_values.php) merged in: explicit
// CREATE TABLE (not AutoMigrate), the PK, the KEY idx_task, the merged
// MEDIUMTEXT columns, the nullable columns, and the InnoDB/utf8mb4 markers.
func TestDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS data_replace_task_row",
		"PRIMARY KEY (id)",
		"KEY idx_task (task_id)",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"task_id BIGINT UNSIGNED NOT NULL",
		"row_id BIGINT UNSIGNED NOT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		// Final shape after merging the widen ALTER (issue #253).
		"old_value MEDIUMTEXT NULL DEFAULT NULL",
		"current_value MEDIUMTEXT NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("data_replace_task_row DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS data_replace_task_row") {
		t.Errorf("data_replace_task_row Down missing DROP TABLE IF EXISTS data_replace_task_row:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("data_replace_task_row migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 fact: no foreign key (task_id is a soft reference enforced by the
	// service layer), and no soft-delete column.
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "CONSTRAINT") {
		t.Errorf("data_replace_task_row must not declare a foreign key (v11 soft reference):\n%s", ddl)
	}
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("data_replace_task_row must not have a soft-delete column:\n%s", ddl)
	}
}

// openSQLite opens a temp-file SQLite database for the versionledger
// compatibility checks (the MySQL dialect of the real DDL is proven by
// data_replace_task_row_mysql_test.go).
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

// sqliteProbeMigrations mirrors Migrations()'s version numbering and name with
// SQLite-compatible DDL, so the slice's ordering and the versionledger
// application/replay/restart/rejection behaviors can be exercised without a
// MySQL server.
func sqliteProbeMigrations() []versionledger.Migration {
	ms := Migrations()
	out := make([]versionledger.Migration, len(ms))
	for i, m := range ms {
		out[i] = versionledger.Migration{
			Version: m.Version,
			Name:    m.Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS drtr_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS drtr_probe`},
		}
	}
	return out
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: first Up applies, second
// Up and a fresh Service (restart) apply nothing and keep the fingerprint
// stable, and a pending version that sorts below the applied head (backward
// gap-fill) is rejected before any write.
func TestVersionLedgerSQLiteCompatibility(t *testing.T) {
	ctx := context.Background()

	t.Run("apply_then_replay_zero_increment", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigrations()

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
		probes := sqliteProbeMigrations()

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

	t.Run("backward_gap_fill_rejected_after_apply", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigrations()
		if _, err := svc.Up(ctx, probes); err != nil {
			t.Fatalf("Up: %v", err)
		}
		gap := []versionledger.Migration{
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS drtr_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS drtr_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("drtr_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
