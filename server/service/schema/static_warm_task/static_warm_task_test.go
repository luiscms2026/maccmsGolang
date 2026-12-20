package static_warm_task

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

// ownedColumns is the authoritative final v11 column list of static_warm_task in
// final v11 column order: the 13 base columns of
// database/migrations/20260923000401_create_static_warm_task_tables.php:32-45
// with the eleven columns of the five later ALTER migrations merged in
// (20260924001501 devices/wap_skip_reason, 20260924001901 site_ids,
// 20261001036001 today, 20261009077001 category_ids/labels/rss_variants,
// 20261009083601 unmade/vod_pages/progress_at/then_types). No soft-delete
// column (预热任务硬删除语义).
var ownedColumns = []string{
	"id", "status", "requested_by", "page_types", "type_ids",
	"category_ids", "labels", "rss_variants", "vod_pages", "then_types",
	"devices", "site_ids", "force_refresh", "today", "unmade",
	"total_planned", "success_count", "failed_count", "error_message",
	"wap_skip_reason", "created_at", "started_at", "progress_at", "finished_at",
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
		t.Fatal("Up is empty: the static_warm_task table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees: a duplicate version is rejected, and the slice's version is
// asserted to sort strictly after the already-wired businessMigrations head
// (ai_response_feedback 20261016118102), so a backward-gap-filled concatenation
// is out-of-order by construction.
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

	// The slice must sort strictly after the wired head (ai_response_feedback
	// 20261016118102): a list that places it at or below that head is
	// out-of-order.
	if Version <= 20261016118102 {
		t.Fatalf("Version %d must sort strictly after the wired head ai_response_feedback 20261016118102", Version)
	}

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
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// static_warm_task DDL against the final v11 shape (base CREATE
// 20260923000401:32-47 plus the five merged ALTERs): explicit CREATE TABLE (not
// AutoMigrate), all 24 columns with exact types/widths/defaults in final v11
// column order (including the v11 quirks that force_refresh is a *signed*
// TINYINT while status is TINYINT UNSIGNED, and that the boolean ALTER columns
// today/unmade/then_types are TINYINT(1) UNSIGNED), the PK, the single plain
// KEY idx_status, and the InnoDB/utf8mb4 engine/charset. It also asserts the v11
// constraints: no foreign key and no soft-delete column.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS static_warm_task",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"requested_by INT UNSIGNED NULL DEFAULT NULL",
		"page_types JSON NOT NULL",
		"type_ids JSON NULL DEFAULT NULL",
		"category_ids JSON NULL DEFAULT NULL",
		"labels JSON NULL DEFAULT NULL",
		"rss_variants JSON NULL DEFAULT NULL",
		"vod_pages JSON NULL DEFAULT NULL",
		"then_types TINYINT(1) UNSIGNED NOT NULL DEFAULT 0",
		"devices JSON NULL DEFAULT NULL",
		"site_ids JSON NULL DEFAULT NULL",
		"force_refresh TINYINT NOT NULL DEFAULT 0", // signed, NOT unsigned (v11 signed => true)
		"today TINYINT(1) UNSIGNED NOT NULL DEFAULT 0",
		"unmade TINYINT(1) UNSIGNED NOT NULL DEFAULT 0",
		"total_planned INT UNSIGNED NULL DEFAULT NULL",
		"success_count INT UNSIGNED NOT NULL DEFAULT 0",
		"failed_count INT UNSIGNED NOT NULL DEFAULT 0",
		"error_message TEXT NULL DEFAULT NULL",
		"wap_skip_reason TEXT NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"started_at DATETIME NULL DEFAULT NULL",
		"progress_at DATETIME NULL DEFAULT NULL",
		"finished_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_status (status)",
		"COMMENT='静态生成（page_cache 预热）任务状态机'",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("static_warm_task DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS static_warm_task") {
		t.Errorf("static_warm_task Down missing DROP TABLE IF EXISTS static_warm_task:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("static_warm_task migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 明示不加外键：DDL 不得出现 FOREIGN KEY。
	if strings.Contains(ddl, "FOREIGN KEY") {
		t.Errorf("static_warm_task DDL must not declare a foreign key (v11 不加外键):\n%s", ddl)
	}
	// 预热任务台账表无软删除列（硬删除语义）。
	if strings.Contains(ddl, "deleted_at") || strings.Contains(ddl, "recycled_at") {
		t.Errorf("static_warm_task DDL must not carry a soft-delete column:\n%s", ddl)
	}
	// force_refresh must NOT be UNSIGNED (v11 显式 signed => true).
	if strings.Contains(ddl, "force_refresh TINYINT UNSIGNED") {
		t.Errorf("force_refresh must be signed TINYINT (v11 signed => true), not UNSIGNED:\n%s", ddl)
	}
	// The v11 boolean ALTER columns are `boolean` + signed=false → TINYINT(1)
	// UNSIGNED; a bare `TINYINT UNSIGNED` (no (1)) would drift away from the
	// v11 shape (same care as stat_session.is_bounce).
	for _, col := range []string{"today", "unmade", "then_types"} {
		if strings.Contains(ddl, col+" TINYINT UNSIGNED") {
			t.Errorf("%s must be TINYINT(1) UNSIGNED (v11 boolean), not bare TINYINT UNSIGNED:\n%s", col, ddl)
		}
	}

	// Final v11 column order: the merged ALTER columns must sit in their v11
	// `after` positions (category_ids/labels/rss_variants right after type_ids,
	// vod_pages/then_types right after rss_variants, devices/site_ids after the
	// target columns and before force_refresh, today/unmade after force_refresh,
	// wap_skip_reason after error_message, progress_at after started_at).
	colLine := func(name string) int {
		i := strings.Index(ddl, "\n  "+name+" ")
		if i < 0 {
			t.Fatalf("column %q not found in DDL:\n%s", name, ddl)
		}
		return i
	}
	for _, pair := range [][2]string{
		{"type_ids", "category_ids"},
		{"category_ids", "labels"},
		{"labels", "rss_variants"},
		{"rss_variants", "vod_pages"},
		{"vod_pages", "then_types"},
		{"then_types", "devices"},
		{"devices", "site_ids"},
		{"site_ids", "force_refresh"},
		{"force_refresh", "today"},
		{"today", "unmade"},
		{"unmade", "total_planned"},
		{"total_planned", "success_count"},
		{"success_count", "failed_count"},
		{"failed_count", "error_message"},
		{"error_message", "wap_skip_reason"},
		{"wap_skip_reason", "created_at"},
		{"created_at", "started_at"},
		{"started_at", "progress_at"},
		{"progress_at", "finished_at"},
	} {
		if colLine(pair[0]) > colLine(pair[1]) {
			t.Errorf("%s must come before %s (final v11 column order):\n%s", pair[0], pair[1], ddl)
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

// sqliteProbeMigrations mirrors Migrations()'s version numbering and name with
// SQLite-compatible DDL, so the slice's ordering and the versionledger
// application/replay/rejection behaviors can be exercised without a MySQL
// server (the MySQL dialect of the real DDL is proven by
// static_warm_task_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	ms := Migrations()
	out := make([]versionledger.Migration, len(ms))
	for i, m := range ms {
		out[i] = versionledger.Migration{
			Version: m.Version,
			Name:    m.Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS static_warm_task_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS static_warm_task_probe`},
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
// MySQL DDL is covered by static_warm_task_mysql_test.go.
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
			t.Fatalf("Up(duplicate) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrDuplicateVersion), err)
		}
		var n int64
		if db.Migrator().HasTable("schema_migrations") {
			_ = db.Table("schema_migrations").Count(&n)
		}
		if n != 0 || db.Migrator().HasTable("static_warm_task_probe") {
			t.Fatalf("duplicate list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("static_warm_task_probe"))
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
		if n != 0 || db.Migrator().HasTable("static_warm_task_probe") {
			t.Fatalf("out-of-order list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("static_warm_task_probe"))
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
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS static_warm_task_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS static_warm_task_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("static_warm_task_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
