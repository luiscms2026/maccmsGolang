package task_i18n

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

// TestVersionSortsAfterWiredHead asserts the slice's ledger version sorts
// strictly after the current initialize.businessMigrations() head
// (ai_response_feedback 20261016118102), so the integrator can append it
// without an out-of-order gap-fill rejection. The v11 timestamp 20261001000301
// is deliberately NOT reused (it sorts below the head).
func TestVersionSortsAfterWiredHead(t *testing.T) {
	const wiredHead = 20261016118102 // ai_response_feedback, current businessMigrations head
	if Version <= wiredHead {
		t.Fatalf("Version = %d must sort strictly after the wired head %d", Version, wiredHead)
	}
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the task_i18n DDL:
// explicit CREATE TABLE IF NOT EXISTS (never AutoMigrate), InnoDB/utf8mb4, the
// composite primary key (task_id, lang), the exact v11 columns and widths
// (name 100 / description 255 / status tinyint default 0 / source 10 default
// 'manual' / nullable updated_at), and the absence of any secondary unique
// key / foreign key / auto-increment.
func TestDDLMatchesV11Shape(t *testing.T) {
	all := strings.Join(taskI18nTableUp, "\n")

	for _, want := range []string{
		// Table + dialect markers.
		"CREATE TABLE IF NOT EXISTS task_i18n",
		"ENGINE=InnoDB",
		"utf8mb4",
		// Composite primary key.
		"PRIMARY KEY (task_id, lang)",
		// Exact v11 columns and widths (20261001000301).
		"task_id INT UNSIGNED NOT NULL",
		"lang VARCHAR(12) NOT NULL",
		"name VARCHAR(100) NOT NULL DEFAULT ''",
		"description VARCHAR(255) NOT NULL DEFAULT ''",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"source VARCHAR(10) NOT NULL DEFAULT 'manual'",
		"updated_at DATETIME NULL DEFAULT NULL",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("task_i18n DDL missing %q", want)
		}
	}

	if strings.Contains(all, "AutoMigrate") {
		t.Errorf("task_i18n migration must be explicit DDL, not AutoMigrate")
	}
	// No secondary unique key / foreign key / auto-increment proxy key.
	if strings.Contains(all, "UNIQUE") {
		t.Errorf("task_i18n must not declare any unique key (only the composite PRIMARY KEY):\n%s", all)
	}
	if strings.Contains(all, "FOREIGN KEY") || strings.Contains(all, "REFERENCES") {
		t.Errorf("task_i18n must not declare a foreign key (v11 has none):\n%s", all)
	}
	if strings.Contains(all, "AUTO_INCREMENT") {
		t.Errorf("task_i18n must not have an auto-increment proxy key (PK is (task_id, lang)):\n%s", all)
	}

	// The table must have a matching reversible DROP TABLE IF EXISTS.
	down := strings.Join(taskI18nTableDown, "\n")
	if !strings.Contains(down, "DROP TABLE IF EXISTS task_i18n") {
		t.Errorf("Down missing DROP TABLE IF EXISTS task_i18n:\n%s", down)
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
// (the MySQL dialect of the real DDL is proven by task_i18n_mysql_test.go).
func sqliteProbeMigration() []versionledger.Migration {
	ms := Migrations()
	return []versionledger.Migration{
		{
			Version: ms[0].Version,
			Name:    ms[0].Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS task_i18n_probe (task_id INTEGER NOT NULL, lang VARCHAR(12) NOT NULL, PRIMARY KEY (task_id, lang))`},
			Down:    []string{`DROP TABLE IF EXISTS task_i18n_probe`},
		},
	}
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// migration, a second Up (and a fresh Service — the restart equivalent)
// applies nothing and keeps the fingerprint stable (replay/restart 0
// increment), and RollbackLast removes the table then a subsequent Up replays
// it to the identical fingerprint. This is the SQLite-compatibility half; the
// real MySQL DDL and composite-PK enforcement are covered by
// task_i18n_mysql_test.go.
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
		if db.Migrator().HasTable("task_i18n_probe") {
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
