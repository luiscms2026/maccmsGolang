package data_replace_task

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

// dataReplaceTaskColumns is the authoritative data_replace_task column list
// (v11 final shape after the create + filters ALTER merge). The sibling
// data_replace_task_row table is a separate slice and must not appear here.
var dataReplaceTaskColumns = []string{
	"id", "kind", "status", "table_name", "field_name", "match_mode",
	"search_value", "replace_value", "filters", "fingerprint",
	"matched_count", "replaced_count", "skipped_count", "error_message",
	"created_by", "created_at", "updated_at", "started_at", "finished_at",
}

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger's list validation (positive, unique,
// strictly ascending) and carries non-empty Up/Down (reversible).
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
		t.Fatal("Up is empty: the data_replace_task table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees: a duplicate version is rejected, and a version appended below the
// slice's Version is out-of-order by construction.
func TestMigrationsRejectDuplicateAndOutOfOrder(t *testing.T) {
	ms := Migrations()

	dup := append([]versionledger.Migration{}, ms...)
	dup = append(dup, versionledger.Migration{
		Version: ms[0].Version,
		Name:    "dup",
		Up:      []string{`CREATE TABLE IF NOT EXISTS dup_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS dup_probe`},
	})
	if got := versionledger.Code(versionledger.Validate(dup)); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
		t.Fatalf("Validate(duplicate) code = %q, want %q", got, versionledger.Code(versionledger.ErrDuplicateVersion))
	}

	rev := append([]versionledger.Migration{}, ms...)
	rev = append(rev, versionledger.Migration{
		Version: Version - 1, // below the slice's Version
		Name:    "out-of-order",
		Up:      []string{`CREATE TABLE IF NOT EXISTS ooo_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS ooo_probe`},
	})
	if got := versionledger.Code(versionledger.Validate(rev)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the DDL against v11
// database/migrations/20260918001501_create_data_replace_task_tables.php:67-88
// (plus the merged 20261010083502 filters ALTER): explicit CREATE TABLE (not
// AutoMigrate), the id BIGINT UNSIGNED PK, all 19 columns with their v11
// types/defaults, the filters column merged AFTER replace_value, the idx_status
// and idx_kind_created secondary indexes, no deleted_at (no soft delete), no
// foreign keys, and the InnoDB/utf8mb4 engine/charset.
func TestDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS data_replace_task",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"kind TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"table_name VARCHAR(64) NOT NULL DEFAULT ''",
		"field_name VARCHAR(64) NOT NULL DEFAULT ''",
		"match_mode TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"search_value TEXT NOT NULL",
		"replace_value TEXT NOT NULL",
		"filters TEXT NULL DEFAULT NULL",
		"fingerprint VARCHAR(64) NOT NULL DEFAULT ''",
		"matched_count INT UNSIGNED NOT NULL DEFAULT 0",
		"replaced_count INT UNSIGNED NULL DEFAULT NULL",
		"skipped_count INT UNSIGNED NULL DEFAULT NULL",
		"error_message TEXT NULL DEFAULT NULL",
		"created_by INT UNSIGNED NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"started_at DATETIME NULL DEFAULT NULL",
		"finished_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_status (status)",
		"KEY idx_kind_created (kind, created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("data_replace_task DDL missing %q", want)
		}
	}

	// The filters column must sit AFTER replace_value (the v11 ALTER's AFTER
	// position), not before fingerprint or elsewhere.
	ri := strings.Index(ddl, "replace_value")
	fi := strings.Index(ddl, "filters")
	pi := strings.Index(ddl, "fingerprint")
	if !(ri < fi && fi < pi) {
		t.Errorf("data_replace_task column order drifted: replace_value=%d filters=%d fingerprint=%d, want replace_value < filters < fingerprint", ri, fi, pi)
	}

	// No soft delete, no foreign keys, and the sibling data_replace_task_row
	// table must not be created by this slice.
	for _, banned := range []string{"deleted_at", "recycled_at", "FOREIGN KEY", "data_replace_task_row", "AutoMigrate"} {
		if strings.Contains(ddl, banned) {
			t.Errorf("data_replace_task DDL must not contain %q", banned)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS data_replace_task") {
		t.Errorf("Down missing DROP TABLE IF EXISTS data_replace_task:\n%s", down)
	}
}

// openSQLite opens a temp-file SQLite database (the dialect the versionledger
// unit tests run on) for the slice's SQLite compatibility checks.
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
// application/replay/rejection behaviors can be exercised without a MySQL
// server (the MySQL dialect of the real DDL is proven by
// data_replace_task_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	ms := Migrations()
	return []versionledger.Migration{
		{
			Version: ms[0].Version,
			Name:    ms[0].Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS data_replace_task_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS data_replace_task_probe`},
		},
	}
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// version, a second Up (and a fresh Service — the restart equivalent) applies
// nothing and keeps the fingerprint stable (replay/restart 0 increment), and
// duplicate / out-of-order / backward-gap-fill versions are rejected before any
// write. This is the SQLite-compatibility half of the acceptance; the real
// MySQL DDL is covered by data_replace_task_mysql_test.go.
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

		applied, err := svc.AppliedVersions(ctx)
		if err != nil {
			t.Fatalf("AppliedVersions: %v", err)
		}
		if len(applied) != 1 || applied[0] != Version {
			t.Fatalf("recorded versions = %v, want [%d]", applied, Version)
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

	t.Run("duplicate_version_rejected_before_write", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigrations()
		dup := append([]versionledger.Migration{}, probes...)
		dup = append(dup, versionledger.Migration{
			Version: probes[0].Version, // duplicate
			Name:    "dup",
			Up:      []string{`CREATE TABLE IF NOT EXISTS dup_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS dup_probe`},
		})
		_, err := svc.Up(ctx, dup)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
			t.Fatalf("Up(duplicate) code = %q, want %q", got, versionledger.Code(versionledger.ErrDuplicateVersion))
		}
		var n int64
		if db.Migrator().HasTable("schema_migrations") {
			_ = db.Table("schema_migrations").Count(&n)
		}
		if n != 0 || db.Migrator().HasTable("data_replace_task_probe") {
			t.Fatalf("duplicate list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("data_replace_task_probe"))
		}
	})

	t.Run("out_of_order_version_rejected_before_write", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigrations()
		ooo := append([]versionledger.Migration{}, probes...)
		ooo = append(ooo, versionledger.Migration{
			Version: probes[0].Version - 1, // below the slice's version
			Name:    "out-of-order",
			Up:      []string{`CREATE TABLE IF NOT EXISTS ooo_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS ooo_probe`},
		})
		_, err := svc.Up(ctx, ooo)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(out-of-order) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		var n int64
		_ = db.Table("schema_migrations").Count(&n)
		if n != 0 || db.Migrator().HasTable("data_replace_task_probe") {
			t.Fatalf("out-of-order list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("data_replace_task_probe"))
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
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS data_replace_task_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS data_replace_task_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("data_replace_task_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
