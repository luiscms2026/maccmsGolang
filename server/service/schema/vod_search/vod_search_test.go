package vod_search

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
	if ms[0].Name != migrationName {
		t.Fatalf("ms[0].Name = %q, want %q", ms[0].Name, migrationName)
	}
	if len(ms[0].Up) == 0 {
		t.Fatal("ms[0] Up is empty: the vod_search table would never be created")
	}
	if len(ms[0].Down) == 0 {
		t.Fatal("ms[0] Down is empty: RollbackLast would report ErrNotReversible")
	}
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the vod_search DDL
// against v11 database/migrations/20260910000004_create_vod_tables.php:217-228:
// explicit CREATE TABLE IF NOT EXISTS (never AutoMigrate), InnoDB/utf8mb4, the
// char(32) ascii_bin primary key (no surrogate auto-increment id), word/field
// NOT NULL with no default, hit_count BIGINT UNSIGNED, result_count INT
// UNSIGNED, result_ids JSON NULL, the two datetime NULL columns, the two
// non-unique indexes idx_updated / idx_hit_count, and the absence of any
// secondary unique key / foreign key / soft delete / auto-increment.
func TestDDLMatchesV11Shape(t *testing.T) {
	all := strings.Join(vodSearchTableUp, "\n")

	for _, want := range []string{
		// Table + dialect markers.
		"CREATE TABLE IF NOT EXISTS vod_search",
		"ENGINE=InnoDB",
		"utf8mb4",
		// Primary key (char(32) ascii_bin).
		"search_key CHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL",
		"PRIMARY KEY (search_key)",
		// word/field NOT NULL with no default (v11 declares none).
		"word VARCHAR(128) NOT NULL",
		"field VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL",
		// Counters.
		"hit_count BIGINT UNSIGNED NOT NULL DEFAULT 0",
		"result_count INT UNSIGNED NOT NULL DEFAULT 0",
		// Payload + timestamps.
		"result_ids JSON NULL DEFAULT NULL",
		"last_hit_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		// The two non-unique indexes.
		"KEY idx_updated (updated_at)",
		"KEY idx_hit_count (hit_count)",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("vod_search DDL missing %q", want)
		}
	}

	if strings.Contains(all, "AutoMigrate") {
		t.Errorf("vod_search migration must be explicit DDL, not AutoMigrate:\n%s", all)
	}
	// No surrogate auto-increment id (PK is the char(32) search_key).
	if strings.Contains(all, "AUTO_INCREMENT") {
		t.Errorf("vod_search must not have an auto-increment surrogate id (PK is search_key):\n%s", all)
	}
	// No secondary unique key (the primary key is the only uniqueness; the
	// l2cache upsert relies on ON DUPLICATE KEY against search_key).
	if strings.Contains(all, "UNIQUE KEY") || strings.Contains(all, "UNIQUE INDEX") {
		t.Errorf("vod_search must not declare a secondary unique key:\n%s", all)
	}
	// No foreign key.
	if strings.Contains(all, "FOREIGN KEY") || strings.Contains(all, "REFERENCES") {
		t.Errorf("vod_search must not declare a foreign key (v11 has none):\n%s", all)
	}
	// No soft delete (expired rows are physically deleted by clearExpiredCache).
	if strings.Contains(all, "deleted_at") {
		t.Errorf("vod_search must have no deleted_at (v11 无软删除):\n%s", all)
	}
	// word/field must NOT carry a DEFAULT clause (v11 declares none, and MySQL
	// strict mode must reject an INSERT that omits them — the l2cache write path
	// always supplies both).
	for _, bad := range []string{
		"word VARCHAR(128) NOT NULL DEFAULT",
		"field VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT",
	} {
		if strings.Contains(all, bad) {
			t.Errorf("vod_search DDL must not declare a default on %q (v11 has none):\n%s", bad, all)
		}
	}

	// The table must have a matching reversible DROP TABLE IF EXISTS.
	down := strings.Join(vodSearchTableDown, "\n")
	if !strings.Contains(down, "DROP TABLE IF EXISTS vod_search") {
		t.Errorf("Down missing DROP TABLE IF EXISTS vod_search:\n%s", down)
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
// (the MySQL dialect of the real DDL is proven by vod_search_mysql_test.go).
func sqliteProbeMigration() []versionledger.Migration {
	ms := Migrations()
	return []versionledger.Migration{
		{
			Version: ms[0].Version,
			Name:    ms[0].Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS vod_search_probe (search_key CHAR(32) PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS vod_search_probe`},
		},
	}
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// migration, a second Up (and a fresh Service — the restart equivalent)
// applies nothing and keeps the fingerprint stable (replay/restart 0
// increment), and RollbackLast removes the table then a subsequent Up replays
// it to the identical fingerprint. This is the SQLite-compatibility half; the
// real MySQL DDL and PK enforcement are covered by vod_search_mysql_test.go.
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
		if db.Migrator().HasTable("vod_search_probe") {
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
