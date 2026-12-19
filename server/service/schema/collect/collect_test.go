package collect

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

// TestMigrationsWellFormed verifies the registration entry returns exactly three
// migrations in ascending, unique version order that pass the versionledger's
// list validation, each with non-empty Up/Down (reversible).
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 3 {
		t.Fatalf("len(Migrations()) = %d, want 3", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	wantVersions := []int{
		VersionCollectTables,
		VersionCollectRun,
		VersionResourceSiteCheck,
	}
	for i, m := range ms {
		if m.Version != wantVersions[i] {
			t.Fatalf("ms[%d].Version = %d, want %d", i, m.Version, wantVersions[i])
		}
		if m.Name == "" {
			t.Fatalf("ms[%d] name is empty", i)
		}
		if len(m.Up) == 0 {
			t.Fatalf("ms[%d] Up is empty: its tables would never be created", i)
		}
		if len(m.Down) == 0 {
			t.Fatalf("ms[%d] Down is empty: RollbackLast would report ErrNotReversible", i)
		}
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees against the collect slice specifically: a duplicate version and a
// non-ascending (out-of-order) list are rejected before any storage is touched.
func TestMigrationsRejectDuplicateAndOutOfOrder(t *testing.T) {
	ms := Migrations()

	dup := append([]versionledger.Migration{}, ms...)
	dup[1].Version = dup[0].Version
	if got := versionledger.Code(versionledger.Validate(dup)); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
		t.Fatalf("Validate(duplicate) code = %q, want %q", got, versionledger.Code(versionledger.ErrDuplicateVersion))
	}

	rev := append([]versionledger.Migration{}, ms...)
	rev[0], rev[1] = rev[1], rev[0]
	if got := versionledger.Code(versionledger.Validate(rev)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}
}

// joinDDL concatenates several DDL statement slices into one newline-joined
// string, used by the shape assertions.
func joinDDL(parts ...[]string) string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return strings.Join(out, "\n")
}

// tableNames is the authoritative list of the nine collect-domain tables the
// slice owns, in no particular order (used by the shape and replay tests).
var tableNames = []string{
	"collect", "collect_run", "resource_site_check",
	"cj_node", "cj_content", "cj_history",
	"ext_provider", "ext_sync_job", "ext_sync_log",
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the collect DDL:
// every table is created by an explicit CREATE TABLE IF NOT EXISTS (never
// AutoMigrate), the engine/charset is InnoDB/utf8mb4, and each table's primary
// key, unique keys and secondary indexes mirror v11 (see domains/10-collect.md
// §B and the v11 migrations it cites). It also locks the key v11 facts: collect
// has NO URL unique key, and the md5(url) / url_hash ascii char keys exist.
func TestDDLMatchesV11Shape(t *testing.T) {
	all := joinDDL(collectTablesUp(), collectRunTableUp, resourceSiteCheckTableUp)
	collectDDL := strings.Join(collectTableUp, "\n")

	for _, want := range []string{
		// Tables (all nine).
		"CREATE TABLE IF NOT EXISTS collect",
		"CREATE TABLE IF NOT EXISTS collect_run",
		"CREATE TABLE IF NOT EXISTS resource_site_check",
		"CREATE TABLE IF NOT EXISTS cj_node",
		"CREATE TABLE IF NOT EXISTS cj_content",
		"CREATE TABLE IF NOT EXISTS cj_history",
		"CREATE TABLE IF NOT EXISTS ext_provider",
		"CREATE TABLE IF NOT EXISTS ext_sync_job",
		"CREATE TABLE IF NOT EXISTS ext_sync_log",
		// collect final shape (merged ALTERs).
		"binding JSON NULL DEFAULT NULL",
		"filter_from JSON NULL DEFAULT NULL",
		"filter_year JSON NULL DEFAULT NULL",
		"inrule JSON NULL DEFAULT NULL",
		"uprule JSON NULL DEFAULT NULL",
		"urlrole TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"check_status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"checked_at DATETIME NULL DEFAULT NULL",
		"check_latency_ms INT UNSIGNED NULL DEFAULT NULL",
		"check_error VARCHAR(64) NOT NULL DEFAULT ''",
		"KEY idx_mid (mid)",
		"KEY idx_collect_checked_at (checked_at)",
		// collect_run.
		"param JSON NULL DEFAULT NULL",
		"last_error TEXT NULL DEFAULT NULL",
		"current_page INT UNSIGNED NOT NULL DEFAULT 0",
		"KEY idx_collect_created (collect_id, created_at)",
		"KEY idx_status (status)",
		// cj_history md5 char PK.
		"md5 CHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL",
		"PRIMARY KEY (md5)",
		// cj_content / cj_node.
		"KEY idx_node_status (node_id, status)",
		"data MEDIUMTEXT NULL DEFAULT NULL",
		// ext_provider uk_code.
		"UNIQUE KEY uk_code (code)",
		"KEY idx_enabled (enabled)",
		"code VARCHAR(32) NOT NULL DEFAULT ''",
		// ext_sync_job / ext_sync_log.
		"KEY idx_status_next (status, next_run_at)",
		"KEY idx_provider (provider_code)",
		"KEY idx_provider_time (provider_code, created_at)",
		"KEY idx_job (job_id)",
		// resource_site_check url_hash UK.
		"url_hash CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT ''",
		"UNIQUE KEY uk_url_hash (url_hash)",
		"KEY idx_checked_at (checked_at)",
		// Dialect markers.
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("collect DDL missing %q", want)
		}
	}
	if strings.Contains(all, "AutoMigrate") {
		t.Errorf("collect migration must be explicit DDL, not AutoMigrate")
	}

	// v11 fact: collect has NO URL unique key — the same URL may be registered
	// several times (resource center resolves by URL to the latest row).
	if strings.Contains(collectDDL, "UNIQUE KEY") || strings.Contains(collectDDL, "UNIQUE INDEX") {
		t.Errorf("collect table must not declare any unique key (v11 allows same-URL rows):\n%s", collectDDL)
	}
	if !strings.Contains(collectDDL, "url VARCHAR(255) NOT NULL DEFAULT ''") {
		t.Errorf("collect DDL missing the plain url column:\n%s", collectDDL)
	}

	// Every owned table must have a matching reversible DROP TABLE IF EXISTS.
	down := joinDDL(collectTablesDown, collectRunTableDown, resourceSiteCheckTableDown)
	for _, tbl := range tableNames {
		if !strings.Contains(down, "DROP TABLE IF EXISTS "+tbl) {
			t.Errorf("Down missing DROP TABLE IF EXISTS %s", tbl)
		}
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

// sqliteProbeMigrations mirrors Migrations()'s version numbering and names with
// SQLite-compatible DDL, so the slice's ordering and the versionledger
// application/replay/rejection behaviors can be exercised without a MySQL
// server (the MySQL dialect of the real DDL is proven by collect_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	probe := func(i int) ([]string, []string) {
		tbl := "collect_probe_" + string(rune('a'+i))
		return []string{`CREATE TABLE IF NOT EXISTS ` + tbl + ` (id INTEGER PRIMARY KEY)`},
			[]string{`DROP TABLE IF EXISTS ` + tbl}
	}
	ms := Migrations()
	out := make([]versionledger.Migration, len(ms))
	for i, m := range ms {
		up, down := probe(i)
		out[i] = versionledger.Migration{Version: m.Version, Name: m.Name, Up: up, Down: down}
	}
	return out
}

// TestVersionLedgerSQLiteCompatibility drives the collect slice's version
// numbering through the shared versionledger service on SQLite: the first Up
// applies all three versions, a second Up (and a fresh Service — the restart
// equivalent) applies nothing and keeps the fingerprint stable (replay/restart
// 0 increment), and duplicate / out-of-order versions are rejected before any
// write. This is the SQLite-compatibility half of the acceptance; the real
// MySQL DDL and unique-key enforcement are covered by collect_mysql_test.go.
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
		if n1 != len(probes) {
			t.Fatalf("first Up applied = %d, want %d", n1, len(probes))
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
		if len(applied) != len(probes) {
			t.Fatalf("recorded versions = %v, want %d entries", applied, len(probes))
		}
	})

	t.Run("restart_applies_zero_increment", func(t *testing.T) {
		db := openSQLite(t)
		probes := sqliteProbeMigrations()

		// First process applies everything.
		svc1 := versionledger.New(versionledger.NewGormStore(db))
		if n, err := svc1.Up(ctx, probes); err != nil || n != len(probes) {
			t.Fatalf("first Up = (%d, %v), want (%d, nil)", n, err, len(probes))
		}
		fp1, err := svc1.Fingerprint(ctx)
		if err != nil {
			t.Fatalf("fingerprint before restart: %v", err)
		}

		// A fresh Service over the same database (the restart equivalent)
		// applies nothing and does not alter the business tables.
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
		probes[1].Version = probes[0].Version
		_, err := svc.Up(ctx, probes)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
			t.Fatalf("Up(duplicate) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrDuplicateVersion), err)
		}
		// Rejected before any write: no ledger rows and no probe tables.
		var n int64
		if db.Migrator().HasTable("schema_migrations") {
			_ = db.Table("schema_migrations").Count(&n)
		}
		if n != 0 || db.Migrator().HasTable("collect_probe_a") {
			t.Fatalf("duplicate list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("collect_probe_a"))
		}
	})

	t.Run("out_of_order_version_rejected_before_write", func(t *testing.T) {
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigrations()
		probes[0], probes[1] = probes[1], probes[0]
		_, err := svc.Up(ctx, probes)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(out-of-order) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		var n int64
		_ = db.Table("schema_migrations").Count(&n)
		if n != 0 || db.Migrator().HasTable("collect_probe_a") {
			t.Fatalf("out-of-order list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("collect_probe_a"))
		}
	})

	t.Run("backward_gap_fill_rejected_after_apply", func(t *testing.T) {
		// A pending version that sorts below the already-applied head must be
		// rejected at the storage level (a backward gap-fill), even though the
		// list itself is ascending.
		db := openSQLite(t)
		svc := versionledger.New(versionledger.NewGormStore(db))
		probes := sqliteProbeMigrations()
		if _, err := svc.Up(ctx, probes); err != nil {
			t.Fatalf("Up: %v", err)
		}
		// A valid single-element list whose version sorts below the applied
		// head must be rejected as out-of-order, not silently gap-filled.
		gap := []versionledger.Migration{
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS collect_probe_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS collect_probe_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("collect_probe_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
