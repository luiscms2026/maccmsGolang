package ext_source_item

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

// TestDDLMatchesV11Shape asserts the structural fidelity of the ext_source_item
// DDL: explicit CREATE TABLE IF NOT EXISTS (never AutoMigrate), InnoDB/utf8mb4,
// the auto-increment id PK, the composite UNIQUE KEY uk_provider_item
// (provider_code, item_key), the DECIMAL(8,4) score, the nullable JSON payload,
// the title(64) prefix index and the other secondary indexes — and the absence
// of any foreign key / soft delete.
func TestDDLMatchesV11Shape(t *testing.T) {
	all := strings.Join(extSourceItemTableUp, "\n")

	for _, want := range []string{
		// Table + dialect markers.
		"CREATE TABLE IF NOT EXISTS ext_source_item",
		"ENGINE=InnoDB",
		"utf8mb4",
		// Proxy PK.
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"PRIMARY KEY (id)",
		// Columns (20260910000012 ext_source_item block).
		"provider_code VARCHAR(32) NOT NULL DEFAULT ''",
		"item_key VARCHAR(128) NOT NULL DEFAULT ''",
		"mid TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"title VARCHAR(255) NOT NULL DEFAULT ''",
		"subtitle VARCHAR(255) NOT NULL DEFAULT ''",
		"snippet VARCHAR(500) NOT NULL DEFAULT ''",
		"url VARCHAR(500) NOT NULL DEFAULT ''",
		"cover VARCHAR(500) NOT NULL DEFAULT ''",
		"score DECIMAL(8,4) NOT NULL DEFAULT 0.0000",
		"release_date VARCHAR(20) NOT NULL DEFAULT ''",
		"payload JSON NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		// Unique key + secondary indexes.
		"UNIQUE KEY uk_provider_item (provider_code, item_key)",
		"KEY idx_mid_score (mid, score)",
		"KEY idx_title (title(64))",
		"KEY idx_updated (updated_at)",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("ext_source_item DDL missing %q", want)
		}
	}

	if strings.Contains(all, "AutoMigrate") {
		t.Errorf("ext_source_item migration must be explicit DDL, not AutoMigrate")
	}
	if strings.Contains(all, "FOREIGN KEY") || strings.Contains(all, "REFERENCES") {
		t.Errorf("ext_source_item must not declare a foreign key (v11 has none):\n%s", all)
	}
	if strings.Contains(all, "deleted_at") {
		t.Errorf("ext_source_item must not declare a soft-delete column (v11 has none):\n%s", all)
	}

	// The table must have a matching reversible DROP TABLE IF EXISTS.
	down := strings.Join(extSourceItemTableDown, "\n")
	if !strings.Contains(down, "DROP TABLE IF EXISTS ext_source_item") {
		t.Errorf("Down missing DROP TABLE IF EXISTS ext_source_item:\n%s", down)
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
// (the MySQL dialect of the real DDL is proven by ext_source_item_mysql_test.go).
func sqliteProbeMigration() []versionledger.Migration {
	ms := Migrations()
	return []versionledger.Migration{
		{
			Version: ms[0].Version,
			Name:    ms[0].Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS ext_source_item_probe (id INTEGER PRIMARY KEY AUTOINCREMENT, provider_code VARCHAR(32) NOT NULL DEFAULT '', item_key VARCHAR(128) NOT NULL DEFAULT '', UNIQUE (provider_code, item_key))`},
			Down:    []string{`DROP TABLE IF EXISTS ext_source_item_probe`},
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
// ext_source_item_mysql_test.go.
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
		if db.Migrator().HasTable("ext_source_item_probe") {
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
