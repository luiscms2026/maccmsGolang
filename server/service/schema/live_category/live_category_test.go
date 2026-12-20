package live_category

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
// migration with a positive version that passes versionledger list validation,
// a non-empty name and non-empty Up/Down (reversible).
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("len(Migrations()) = %d, want 1", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	if ms[0].Version != Version {
		t.Fatalf("ms[0].Version = %d, want %d", ms[0].Version, Version)
	}
	if ms[0].Name == "" {
		t.Fatal("ms[0] name is empty")
	}
	if len(ms[0].Up) == 0 {
		t.Fatal("ms[0] Up is empty: the table would never be created")
	}
	if len(ms[0].Down) == 0 {
		t.Fatal("ms[0] Down is empty: RollbackLast would report ErrNotReversible")
	}
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the live_category
// DDL: explicit CREATE TABLE IF NOT EXISTS (never AutoMigrate),
// InnoDB/utf8mb4, the auto-increment primary key (id), the eight v11 columns
// with exact types/widths/defaults, the single ordinary secondary index
// idx_status_sort (status, sort), and the absence of any unique key / foreign
// key / soft-delete column.
func TestDDLMatchesV11Shape(t *testing.T) {
	all := strings.Join(liveCategoryTableUp, "\n")

	for _, want := range []string{
		// Table + dialect markers.
		"CREATE TABLE IF NOT EXISTS live_category",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
		// Auto-increment primary key.
		"PRIMARY KEY (id)",
		// Secondary index.
		"KEY idx_status_sort (status, sort)",
		// Columns (20260910000007, no later ALTER for live_category).
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"name VARCHAR(100) NOT NULL DEFAULT ''",
		"en VARCHAR(100) NOT NULL DEFAULT ''",
		"pic VARCHAR(1024) NOT NULL DEFAULT ''",
		"sort SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("live_category DDL missing %q", want)
		}
	}

	if strings.Contains(all, "AutoMigrate") {
		t.Errorf("live_category migration must be explicit DDL, not AutoMigrate")
	}
	// No unique key / foreign key. live_category has exactly one ordinary
	// secondary index (idx_status_sort) and no UNIQUE clause at all.
	if strings.Contains(all, "UNIQUE") {
		t.Errorf("live_category must not declare any unique key (v11 has none):\n%s", all)
	}
	// The KEY clauses are the PRIMARY KEY plus the single secondary index:
	// "PRIMARY KEY (id)" contributes one "KEY " occurrence, "KEY idx_status_sort
	// (status, sort)" the second; any extra secondary index would raise the
	// count above 2.
	if n := strings.Count(all, "KEY "); n != 2 {
		t.Errorf("live_category must have exactly one secondary index (plus the primary key); found %d KEY clauses:\n%s", n, all)
	}
	if strings.Contains(all, "FOREIGN KEY") || strings.Contains(all, "REFERENCES") {
		t.Errorf("live_category must not declare a foreign key (v11 has none):\n%s", all)
	}
	if strings.Contains(all, "deleted_at") || strings.Contains(all, "recycled_at") {
		t.Errorf("live_category must not have a soft-delete column (13-live.md: physical delete only):\n%s", all)
	}

	// The table must have a matching reversible DROP TABLE IF EXISTS.
	down := strings.Join(liveCategoryTableDown, "\n")
	if !strings.Contains(down, "DROP TABLE IF EXISTS live_category") {
		t.Errorf("Down missing DROP TABLE IF EXISTS live_category:\n%s", down)
	}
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

// sqliteProbeMigration mirrors Migrations()'s version/name with a
// SQLite-compatible DDL, so the slice's ordering and the versionledger
// apply/replay/rejection behaviors can be exercised without a MySQL server
// (the MySQL dialect of the real DDL is proven by
// live_category_mysql_test.go).
func sqliteProbeMigration() []versionledger.Migration {
	ms := Migrations()
	return []versionledger.Migration{
		{
			Version: ms[0].Version,
			Name:    ms[0].Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS live_category_probe (id INTEGER NOT NULL PRIMARY KEY, name VARCHAR(100) NOT NULL DEFAULT '')`},
			Down:    []string{`DROP TABLE IF EXISTS live_category_probe`},
		},
	}
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// migration, a second Up (and a fresh Service — the restart equivalent)
// applies nothing and keeps the fingerprint stable (replay/restart 0
// increment), and RollbackLast removes the table then a subsequent Up replays
// it to the identical fingerprint. This is the SQLite-compatibility half; the
// real MySQL DDL and auto-increment/index enforcement are covered by
// live_category_mysql_test.go.
func TestVersionLedgerSQLiteCompatibility(t *testing.T) {
	ctx := context.Background()

	t.Run("apply_replay_restart_zero_increment", func(t *testing.T) {
		db := openSQLite(t)
		probes := sqliteProbeMigration()

		n1, err := versionledger.New(versionledger.NewGormStore(db)).Up(ctx, probes)
		if err != nil {
			t.Fatalf("first Up: %v", err)
		}
		if n1 != 1 {
			t.Fatalf("first Up applied = %d, want 1", n1)
		}
		fp1, err := versionledger.New(versionledger.NewGormStore(db)).Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint after first Up: %v", err)
		}

		n2, err := versionledger.New(versionledger.NewGormStore(db)).Up(ctx, probes)
		if err != nil {
			t.Fatalf("second Up: %v", err)
		}
		if n2 != 0 {
			t.Fatalf("second Up applied = %d, want 0 (幂等)", n2)
		}
		fp2, err := versionledger.New(versionledger.NewGormStore(db)).Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint after second Up: %v", err)
		}
		if fp1 != fp2 {
			t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
		}
	})

	t.Run("rollback_then_replay_identical_fingerprint", func(t *testing.T) {
		db := openSQLite(t)
		probes := sqliteProbeMigration()
		svc := versionledger.New(versionledger.NewGormStore(db))

		if n, err := svc.Up(ctx, probes); err != nil || n != 1 {
			t.Fatalf("first Up = (%d, %v), want (1, nil)", n, err)
		}
		fpBefore, err := svc.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint before rollback: %v", err)
		}

		if _, err := svc.RollbackLast(ctx, probes); err != nil {
			t.Fatalf("RollbackLast: %v", err)
		}
		if db.Migrator().HasTable("live_category_probe") {
			t.Fatal("probe table still exists after RollbackLast")
		}

		if n, err := svc.Up(ctx, probes); err != nil || n != 1 {
			t.Fatalf("replay Up = (%d, %v), want (1, nil)", n, err)
		}
		fpAfter, err := svc.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint after replay: %v", err)
		}
		if fpBefore != fpAfter {
			t.Fatalf("replay after rollback drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fpBefore, fpAfter)
		}
	})
}
