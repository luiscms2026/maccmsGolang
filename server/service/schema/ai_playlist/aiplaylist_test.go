package aiplaylist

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

// ownedColumns is the authoritative column list of ai_playlist (v11
// 20261016118001_create_ai_playlist_table.php): task_id PK, user_id, ledger_id,
// mode, theme, annex_id, type_ids, item_count, stage, canceled_at, created_at.
// No soft-delete column (v11 hard-deletes).
var ownedColumns = []string{"task_id", "user_id", "ledger_id", "mode", "theme", "annex_id", "type_ids", "item_count", "stage", "canceled_at", "created_at"}

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger's list validation and carries
// non-empty Up/Down (reversible).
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
		t.Fatal("Up is empty: the ai_playlist table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees: a duplicate version is rejected, and the slice's version is
// asserted to sort strictly after every version the integrator already wired
// into businessMigrations() (update 20260925000104) and after the sibling
// wave-13 slices reserved in-tree (ai_member_quota_usage 20260925000108), so a
// backward-gap-filled concatenation is out-of-order by construction.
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

	// A list that sorts the slice below the currently-registered business head
	// (update 20260925000104) is out-of-order at the list level.
	rev := append([]versionledger.Migration{}, ms...)
	rev = append(rev, versionledger.Migration{
		Version: 20260925000104, // below the slice's Version
		Name:    "out-of-order",
		Up:      []string{`CREATE TABLE IF NOT EXISTS ooo_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS ooo_probe`},
	})
	if got := versionledger.Code(versionledger.Validate(rev)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}
}

// TestDDLMatchesV11Shape asserts the structural fidelity of the DDL against v11
// database/migrations/20261016118001_create_ai_playlist_table.php: explicit
// CREATE TABLE (not AutoMigrate), the task_id PK (not an auto-increment id),
// the eleven columns with their v11 types/defaults/nullability, the idx_user_task
// (user_id, task_id) secondary index, no foreign keys, no deleted_at, and the
// InnoDB/utf8mb4_0900_ai_ci engine/charset.
func TestDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS ai_playlist",
		// task_id is the primary key (no AUTO_INCREMENT id column).
		"task_id BIGINT UNSIGNED NOT NULL COMMENT 'ai_task.id'",
		"PRIMARY KEY (task_id)",
		// The eleven columns with v11 types/defaults/nullability.
		"user_id INT UNSIGNED NOT NULL COMMENT '会员 ID'",
		"ledger_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT 'ai_member_quota_ledger.id，额度关闭时 0'",
		"mode VARCHAR(10) NOT NULL DEFAULT 'text' COMMENT 'text / image'",
		"theme VARCHAR(200) NOT NULL DEFAULT '' COMMENT '主题'",
		"annex_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '图片模式的上传图 annex.id'",
		"type_ids VARCHAR(255) NOT NULL DEFAULT '[]' COMMENT '分类范围（JSON 数组）'",
		"item_count INT UNSIGNED NOT NULL DEFAULT 12 COMMENT '片单条数'",
		"stage VARCHAR(20) NULL DEFAULT NULL COMMENT 'understand / recall / rank / write'",
		"canceled_at DATETIME NULL DEFAULT NULL COMMENT '取消时间'",
		"created_at DATETIME NULL DEFAULT NULL COMMENT '创建时间'",
		// The per-member ownership index.
		"KEY idx_user_task (user_id, task_id)",
		// Table comment.
		"COMMENT='AI 片单生成任务'",
		// Dialect markers.
		"ENGINE=InnoDB",
		"COLLATE=utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("ai_playlist DDL missing %q", want)
		}
	}

	// No foreign keys (v11 不加外键) and no soft delete (v11 硬删除).
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("ai_playlist must have no foreign keys (v11 不加外键):\n%s", ddl)
	}
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("ai_playlist must have no deleted_at (v11 硬删除):\n%s", ddl)
	}
	if strings.Contains(ddl, "AUTO_INCREMENT") {
		t.Errorf("ai_playlist must have no auto-increment column (PK is task_id):\n%s", ddl)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("ai_playlist migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS ai_playlist") {
		t.Errorf("Down missing DROP TABLE IF EXISTS ai_playlist:\n%s", down)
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
// aiplaylist_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	ms := Migrations()
	out := make([]versionledger.Migration, len(ms))
	for i, m := range ms {
		out[i] = versionledger.Migration{
			Version: m.Version,
			Name:    m.Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS ai_playlist_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS ai_playlist_probe`},
		}
	}
	return out
}

// TestVersionLedgerSQLiteCompatibility drives the slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// version, a second Up (and a fresh Service — the restart equivalent) applies
// nothing and keeps the fingerprint stable (replay/restart 0 increment), and
// duplicate / out-of-order versions are rejected before any write. This is the
// SQLite-compatibility half of the acceptance; the real MySQL DDL is covered by
// aiplaylist_mysql_test.go.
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
		if n != 0 || db.Migrator().HasTable("ai_playlist_probe") {
			t.Fatalf("duplicate list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("ai_playlist_probe"))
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
		if n != 0 || db.Migrator().HasTable("ai_playlist_probe") {
			t.Fatalf("out-of-order list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("ai_playlist_probe"))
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
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS ai_playlist_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS ai_playlist_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("ai_playlist_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
