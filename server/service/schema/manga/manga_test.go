package manga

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

// ownedColumns is the authoritative column list of manga (the v11 manga block
// of 20260910000006_create_manga_tables.php): 49 columns from id through
// updated_at. recycled_at is the v11 soft-delete marker (NULL=正常), not a GORM
// deleted_at. There is no seo_title/seo_des (20260920000802 ALTER, out of
// scope) and no check_state/check_reason/check_time (20261023142301 ALTER, out
// of scope), matching the integrated service/schema/vod main table.
var ownedColumns = []string{
	"id", "type_id", "type_id_1", "group_id", "name", "sub", "en", "status",
	"letter", "color", "source_name", "author", "pic", "pic_thumb", "pic_slide",
	"pic_screenshot", "blurb", "remarks", "jump_url", "tpl", "level", "is_locked",
	"points", "points_detail", "up", "down", "hits", "hits_day", "hits_week",
	"hits_month", "score", "score_all", "score_num", "pwd", "pwd_url", "content",
	"serial", "total", "chapter_from", "age_rating", "orientation", "is_vip",
	"copyright_info", "hits_at", "made_at", "last_chapter_at", "recycled_at",
	"created_at", "updated_at",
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
		t.Fatal("Up is empty: the manga table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees: a duplicate version is rejected, and the slice's version is
// asserted to sort strictly after the already-wired businessMigrations head
// (update 20260925000104) so a backward-gap-filled concatenation is out-of-order
// by construction.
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

	// A list that sorts the slice below the already-wired update version
	// (20260925000104) is out-of-order at the list level.
	rev := append([]versionledger.Migration{}, ms...)
	rev = append(rev, versionledger.Migration{
		Version: 20260925000104, // below the slice's Version (wired update head)
		Name:    "out-of-order",
		Up:      []string{`CREATE TABLE IF NOT EXISTS ooo_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS ooo_probe`},
	})
	if got := versionledger.Code(versionledger.Validate(rev)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}

	// The slice's continuation version must sort strictly after the wired head.
	if Version <= 20260925000104 {
		t.Fatalf("Version %d must sort strictly after the wired businessMigrations head update 20260925000104", Version)
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the manga
// DDL against the manga block of v11
// database/migrations/20260910000006_create_manga_tables.php: explicit CREATE
// TABLE (not AutoMigrate), the 49 columns with exact types/widths/defaults, the
// PK, the eleven ordinary KEYs, and the InnoDB/utf8mb4 engine/charset. It also
// asserts the constraints v11 documents explicitly: no foreign key (type_id /
// type_id_1 / group_id are soft references), no unique key on name/en/sub
// (同名漫画可并存), and recycled_at (not deleted_at) as the soft-delete marker.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS manga",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"group_id SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"name VARCHAR(255) NOT NULL DEFAULT ''",
		"sub VARCHAR(255) NOT NULL DEFAULT ''",
		"en VARCHAR(255) NOT NULL DEFAULT ''",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"letter CHAR(1) NOT NULL DEFAULT ''",
		"color VARCHAR(6) NOT NULL DEFAULT ''",
		"source_name VARCHAR(30) NOT NULL DEFAULT ''",
		"author VARCHAR(255) NOT NULL DEFAULT ''",
		"pic VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_thumb VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_slide VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_screenshot JSON NULL DEFAULT NULL",
		"blurb VARCHAR(255) NOT NULL DEFAULT ''",
		"remarks VARCHAR(100) NOT NULL DEFAULT ''",
		"jump_url VARCHAR(150) NOT NULL DEFAULT ''",
		"tpl VARCHAR(30) NOT NULL DEFAULT ''",
		"level TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"points SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"points_detail SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"hits INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_day INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_week INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_month INT UNSIGNED NOT NULL DEFAULT 0",
		"score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0",
		"score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"pwd VARCHAR(10) NOT NULL DEFAULT ''",
		"pwd_url VARCHAR(255) NOT NULL DEFAULT ''",
		"content MEDIUMTEXT NULL DEFAULT NULL",
		"serial VARCHAR(20) NOT NULL DEFAULT '0'",
		"total MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"chapter_from VARCHAR(255) NOT NULL DEFAULT ''",
		"age_rating TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"orientation TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"is_vip TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"copyright_info VARCHAR(255) NOT NULL DEFAULT ''",
		"hits_at DATETIME NULL DEFAULT NULL",
		"made_at DATETIME NULL DEFAULT NULL",
		"last_chapter_at DATETIME NULL DEFAULT NULL",
		"recycled_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_list (type_id, status, updated_at)",
		"KEY idx_type1 (type_id_1, status, updated_at)",
		"KEY idx_level (level, status, updated_at)",
		"KEY idx_hits (status, hits)",
		"KEY idx_hits_day (status, hits_day)",
		"KEY idx_hits_week (status, hits_week)",
		"KEY idx_hits_month (status, hits_month)",
		"KEY idx_created (created_at)",
		"KEY idx_name (name(64))",
		"KEY idx_letter (letter)",
		"KEY idx_recycle (recycled_at)",
		"COMMENT='漫画主表'",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("manga DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS manga") {
		t.Errorf("manga Down missing DROP TABLE IF EXISTS manga:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("manga migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 明示不加外键：DDL 不得出现 FOREIGN KEY。
	if strings.Contains(ddl, "FOREIGN KEY") {
		t.Errorf("manga DDL must not declare a foreign key (v11 type_id/type_id_1/group_id 软引用，不加外键):\n%s", ddl)
	}
	// v11 manga 无 UNIQUE 键（name/en/sub 同名可并存）；仅 PRIMARY + 11 个普通 KEY。
	if strings.Contains(ddl, "UNIQUE KEY") {
		t.Errorf("manga DDL must not declare a UNIQUE KEY (v11 同名漫画可并存):\n%s", ddl)
	}
	// 软删用 recycled_at，不得出现 GORM 默认 deleted_at。
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("manga DDL must not carry deleted_at (v11 用 recycled_at 软删):\n%s", ddl)
	}
	// 未接线列不得混入（无 Go 消费者，与 vod 主表同口径保留在外）。
	if strings.Contains(ddl, "seo_title") || strings.Contains(ddl, "seo_des") {
		t.Errorf("manga DDL must not merge the seo_title/seo_des ALTER (20260920000802 无 Go 消费者):\n%s", ddl)
	}
	if strings.Contains(ddl, "check_state") || strings.Contains(ddl, "check_reason") || strings.Contains(ddl, "check_time") {
		t.Errorf("manga DDL must not merge the content-check ALTER (20261023142301 无 Go 消费者):\n%s", ddl)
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
// server (the MySQL dialect of the real DDL is proven by manga_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	ms := Migrations()
	out := make([]versionledger.Migration, len(ms))
	for i, m := range ms {
		out[i] = versionledger.Migration{
			Version: m.Version,
			Name:    m.Name,
			Up:      []string{`CREATE TABLE IF NOT EXISTS manga_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS manga_probe`},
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
// MySQL DDL is covered by manga_mysql_test.go.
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
		if n != 0 || db.Migrator().HasTable("manga_probe") {
			t.Fatalf("duplicate list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("manga_probe"))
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
		if n != 0 || db.Migrator().HasTable("manga_probe") {
			t.Fatalf("out-of-order list wrote before rejection: schema_migrations rows=%d, probe table exists=%t", n, db.Migrator().HasTable("manga_probe"))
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
			{Version: probes[0].Version - 1, Name: "gap", Up: []string{`CREATE TABLE IF NOT EXISTS manga_gap (id INTEGER PRIMARY KEY)`}, Down: []string{`DROP TABLE IF EXISTS manga_gap`}},
		}
		_, err := svc.Up(ctx, gap)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrOutOfOrder) {
			t.Fatalf("Up(backward gap-fill) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrOutOfOrder), err)
		}
		if db.Migrator().HasTable("manga_gap") {
			t.Fatal("backward gap-fill created a table, want rejection before write")
		}
	})
}
