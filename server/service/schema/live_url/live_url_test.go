package live_url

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
// a non-empty name and non-empty Up/Down (reversible). It also guards the
// ledger-ordering invariant: the slice version must sort strictly after the
// v11 mirror number 20260910000007 that the sibling actor slice already claims
// (a strictly-greater continuation version, not a backward gap-fill).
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
	if Version <= 20260910000007 {
		t.Fatalf("Version %d must sort strictly after the v11 mirror number 20260910000007 (claimed by actor)", Version)
	}
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the live_url DDL
// against the live_url block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (lines 282-291): explicit CREATE TABLE IF NOT EXISTS (never AutoMigrate), the
// six columns with exact types/widths/defaults, the auto-increment BIGINT
// UNSIGNED PK, the UNIQUE KEY uk_live_sort (live_id, sort), and the
// InnoDB/utf8mb4/utf8mb4_0900_ai_ci engine/charset/collation.
func TestDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		// Table + dialect markers.
		"CREATE TABLE IF NOT EXISTS live_url",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
		// Columns with exact types/widths/defaults.
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"live_id INT UNSIGNED NOT NULL",
		"sort SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"quality VARCHAR(60) NOT NULL DEFAULT ''",
		"protocol VARCHAR(10) NOT NULL DEFAULT 'hls'",
		"url VARCHAR(1024) NOT NULL DEFAULT ''",
		// PK + unique key.
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_live_sort (live_id, sort)",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("live_url DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS live_url") {
		t.Errorf("live_url Down missing DROP TABLE IF EXISTS live_url:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("live_url migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// sort must stay unsigned (v11 declared signed=>false for live_url.sort),
	// unlike link.sort which is signed; the "SMALLINT UNSIGNED" on the sort
	// column line is the fidelity lock.
	if strings.Contains(ddl, "sort SMALLINT NOT NULL") {
		t.Errorf("live_url.sort must be SMALLINT UNSIGNED (v11 declares signed=>false):\n%s", ddl)
	}
	// The only secondary key is uk_live_sort (unique); no foreign key.
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("live_url must not declare a foreign key (v11 live_id is a 弱引用 without FK):\n%s", ddl)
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
// (the MySQL dialect of the real DDL is proven by live_url_mysql_test.go).
func sqliteProbeMigration() []versionledger.Migration {
	ms := Migrations()
	return []versionledger.Migration{
		{
			Version: ms[0].Version,
			Name:    ms[0].Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS live_url_probe (id INTEGER PRIMARY KEY AUTOINCREMENT, live_id INTEGER NOT NULL, sort SMALLINT NOT NULL DEFAULT 0)`},
			Down:    []string{`DROP TABLE IF EXISTS live_url_probe`},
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
// live_url_mysql_test.go.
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
		if db.Migrator().HasTable("live_url_probe") {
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
