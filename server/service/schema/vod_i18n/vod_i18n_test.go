package vod_i18n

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

// ownedColumns is the authoritative column list of vod_i18n: the ten base
// columns from the v11 vod_i18n block of
// 20260910000004_create_vod_tables.php:103-115 plus the six
// 20261010110001_add_v10_fields_to_content_i18n.php ALTER columns (tag / class
// / area / language / version / state) merged into the CREATE. No soft-delete
// column (拆表物理删除 — domains/02-vod.md §B), no created_at (v11 does not
// declare it on this table; updated_at IS declared).
var ownedColumns = []string{
	"vod_id", "lang", "name", "sub", "blurb", "remarks", "content", "status", "source", "updated_at",
	"tag", "class", "area", "language", "version", "state",
}

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger list validation (positive, unique,
// strictly ascending versions) and carries non-empty Up/Down.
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
		t.Fatal("Up is empty: the vod_i18n table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees: a duplicate version is rejected, and the slice's version is
// asserted to sort strictly after the already-wired businessMigrations head
// (ai_response_feedback 20261016118102) and after the same-family continuing
// versions already committed in this tree (vod_play_fail 20261220000004,
// vod_play_source 20261220000005, vod_audit_rule 20261220000005, vod_plot
// 20261220000006, vod_play_url 20261220000007) plus the not-yet-integrated
// vod_down_source / vod_audit_rule_hit (20261220000008) and vod_down_url
// (20261220000009) siblings.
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

	// A list that sorts the slice below the already-wired head is out-of-order
	// at the list level.
	rev := append([]versionledger.Migration{}, ms...)
	rev = append(rev, versionledger.Migration{
		Version: 20261016118102, // below the slice's Version (wired head)
		Name:    "out-of-order",
		Up:      []string{`CREATE TABLE IF NOT EXISTS ooo_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS ooo_probe`},
	})
	if got := versionledger.Code(versionledger.Validate(rev)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}

	// The vod_i18n table must sort strictly after the already-wired head and
	// after every same-family continuing version (committed and
	// not-yet-integrated).
	if Version <= 20261016118102 {
		t.Fatalf("Version %d must sort after the wired head ai_response_feedback 20261016118102", Version)
	}
	for _, sibling := range []int{
		20261220000004, // vod_play_fail (F01272)
		20261220000005, // vod_play_source (F01273) / vod_audit_rule
		20261220000006, // vod_plot
		20261220000007, // vod_play_url
		20261220000008, // vod_down_source / vod_audit_rule_hit
		20261220000009, // vod_down_url
	} {
		if Version <= sibling {
			t.Fatalf("Version %d must sort after same-family sibling continuing version %d", Version, sibling)
		}
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// vod_i18n DDL against the final v11 shape — the vod_i18n block
// (20260910000004_create_vod_tables.php:103) plus the six
// 20261010110001 ALTER columns merged in: explicit CREATE TABLE (not
// AutoMigrate), the 16 columns with exact types/widths/defaults, the composite
// PK, the secondary non-unique index idx_lang_name (lang, name(64)), and the
// InnoDB/utf8mb4 engine/charset. It also asserts the v11-documented
// constraints: no foreign key (不加外键), no soft-delete column
// (拆表物理删除), no surrogate auto-increment id (PK is (vod_id, lang)) and no
// created_at (v11 未声明; updated_at IS declared).
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS vod_i18n",
		"vod_id INT UNSIGNED NOT NULL",
		"lang VARCHAR(12) NOT NULL",
		"name VARCHAR(255) NOT NULL DEFAULT ''",
		"sub VARCHAR(255) NOT NULL DEFAULT ''",
		"blurb VARCHAR(255) NOT NULL DEFAULT ''",
		"remarks VARCHAR(100) NOT NULL DEFAULT ''",
		"content MEDIUMTEXT NULL DEFAULT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"source VARCHAR(10) NOT NULL DEFAULT 'manual'",
		"updated_at DATETIME NULL DEFAULT NULL",
		"tag VARCHAR(255) NOT NULL DEFAULT ''",
		"class VARCHAR(255) NOT NULL DEFAULT ''",
		"area VARCHAR(255) NOT NULL DEFAULT ''",
		"language VARCHAR(255) NOT NULL DEFAULT ''",
		"version VARCHAR(255) NOT NULL DEFAULT ''",
		"state VARCHAR(255) NOT NULL DEFAULT ''",
		"PRIMARY KEY (vod_id, lang)",
		"KEY idx_lang_name (lang, name(64))",
		"COMMENT='影片译文",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("vod_i18n DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS vod_i18n") {
		t.Errorf("vod_i18n Down missing DROP TABLE IF EXISTS vod_i18n:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("vod_i18n migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 明示不加外键：DDL 不得出现 FOREIGN KEY。
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("vod_i18n DDL must not declare a foreign key (v11 不加外键):\n%s", ddl)
	}
	// 拆表物理删除：无软删列（recycled_at 仅在 vod 主表）。
	if strings.Contains(ddl, "deleted_at") || strings.Contains(ddl, "recycled_at") {
		t.Errorf("vod_i18n DDL must not carry a soft-delete column (domains/02-vod.md 拆表物理删除):\n%s", ddl)
	}
	// PK 是 (vod_id, lang)：无代理自增主键。
	if strings.Contains(ddl, "AUTO_INCREMENT") {
		t.Errorf("vod_i18n DDL must not have a surrogate auto-increment id (PK is (vod_id, lang)):\n%s", ddl)
	}
	// 该表 v11 无 created_at（updated_at 存在，属译文更新时间）。
	if strings.Contains(ddl, "created_at") {
		t.Errorf("vod_i18n DDL must not carry created_at (v11 未声明):\n%s", ddl)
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
// vod_i18n_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	ms := Migrations()
	out := make([]versionledger.Migration, len(ms))
	for i, m := range ms {
		out[i] = versionledger.Migration{
			Version: m.Version,
			Name:    m.Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS vod_i18n_probe (vod_id INTEGER NOT NULL, lang VARCHAR(12) NOT NULL, PRIMARY KEY (vod_id, lang))`},
			Down:    []string{`DROP TABLE IF EXISTS vod_i18n_probe`},
		}
	}
	return out
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// version, a second Up (and a fresh Service — the restart equivalent) applies
// nothing and keeps the fingerprint stable (replay/restart 0 increment), and
// duplicate / out-of-order / backward-gap-fill versions are rejected before any
// write. This is the SQLite-compatibility half of the acceptance; the real
// MySQL DDL is covered by vod_i18n_mysql_test.go.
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
		if n != 0 || db.Migrator().HasTable("vod_i18n_probe") {
			t.Fatalf("duplicate list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("vod_i18n_probe"))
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
		if n != 0 || db.Migrator().HasTable("vod_i18n_probe") {
			t.Fatalf("out-of-order list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("vod_i18n_probe"))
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
		gap := []versionledger.Migration{
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS vod_i18n_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS vod_i18n_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("vod_i18n_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
