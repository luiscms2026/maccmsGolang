package vod_play_fail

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

// TestDDLMatchesV11Shape asserts the structural fidelity of the vod_play_fail
// DDL: explicit CREATE TABLE IF NOT EXISTS (never AutoMigrate), InnoDB/utf8mb4,
// the surrogate auto-increment primary key (id), the UNIQUE KEY
// uk_vod_sid_nid (vod_id, sid, nid), the merged status column + idx_status
// (20260918001101 ALTER), the idx_fail_count / idx_last_fail indexes, and the
// absence of any foreign key.
func TestDDLMatchesV11Shape(t *testing.T) {
	all := strings.Join(vodPlayFailTableUp, "\n")

	for _, want := range []string{
		// Table + dialect markers.
		"CREATE TABLE IF NOT EXISTS vod_play_fail",
		"ENGINE=InnoDB",
		"utf8mb4",
		// Surrogate auto-increment primary key.
		"PRIMARY KEY (id)",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		// Base columns (20260910000004).
		"vod_id INT UNSIGNED NOT NULL DEFAULT 0",
		"sid TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"nid SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"flag VARCHAR(30) NOT NULL DEFAULT ''",
		"vod_name VARCHAR(255) NOT NULL DEFAULT ''",
		"fail_count INT UNSIGNED NOT NULL DEFAULT 0",
		"switch_count INT UNSIGNED NOT NULL DEFAULT 0",
		"first_fail_at DATETIME NULL DEFAULT NULL",
		"last_fail_at DATETIME NULL DEFAULT NULL",
		"last_fail_ip VARCHAR(45) NOT NULL DEFAULT ''",
		// Merged ALTER column (20260918001101).
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		// Unique key and secondary indexes.
		"UNIQUE KEY uk_vod_sid_nid (vod_id, sid, nid)",
		"KEY idx_fail_count (fail_count)",
		"KEY idx_last_fail (last_fail_at)",
		"KEY idx_status (status)",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("vod_play_fail DDL missing %q", want)
		}
	}

	if strings.Contains(all, "AutoMigrate") {
		t.Errorf("vod_play_fail migration must be explicit DDL, not AutoMigrate")
	}
	if strings.Contains(all, "FOREIGN KEY") || strings.Contains(all, "REFERENCES") {
		t.Errorf("vod_play_fail must not declare a foreign key (v11 has none):\n%s", all)
	}

	// The table must have a matching reversible DROP TABLE IF EXISTS.
	down := strings.Join(vodPlayFailTableDown, "\n")
	if !strings.Contains(down, "DROP TABLE IF EXISTS vod_play_fail") {
		t.Errorf("Down missing DROP TABLE IF EXISTS vod_play_fail:\n%s", down)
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
// (the MySQL dialect of the real DDL is proven by vod_play_fail_mysql_test.go).
func sqliteProbeMigration() []versionledger.Migration {
	ms := Migrations()
	return []versionledger.Migration{
		{
			Version: ms[0].Version,
			Name:    ms[0].Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS vod_play_fail_probe (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL, nid INTEGER NOT NULL, UNIQUE (vod_id, sid, nid))`},
			Down:    []string{`DROP TABLE IF EXISTS vod_play_fail_probe`},
		},
	}
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// migration, a second Up (and a fresh Service — the restart equivalent)
// applies nothing and keeps the fingerprint stable (replay/restart 0
// increment), and RollbackLast removes the table then a subsequent Up replays
// it to the identical fingerprint. This is the SQLite-compatibility half; the
// real MySQL DDL and unique-key enforcement are covered by
// vod_play_fail_mysql_test.go.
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
		if db.Migrator().HasTable("vod_play_fail_probe") {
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
