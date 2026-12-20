package vod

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
// migration that passes the versionledger's list validation (positive, unique,
// strictly ascending versions) and carries non-empty Up/Down (reversible).
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("len(Migrations()) = %d, want 1 (single-table vod slice)", len(ms))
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
		t.Fatal("Up is empty: the vod table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
	// The single-table slice must not carry any of the sibling tables the
	// wave-13 split moved into their own packages.
	ddl := strings.Join(m.Up, "\n")
	for _, sibling := range []string{
		"vod_i18n", "vod_person", "vod_play_source", "vod_play_url",
		"vod_down_source", "vod_down_url", "vod_plot", "vod_audit_rule",
		"vod_play_fail", "vod_search", "content_quality_score",
		"player", "play_server", "downloader",
	} {
		if strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS "+sibling) {
			t.Errorf("vod single-table slice must not create sibling table %q:\n%s", sibling, ddl)
		}
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the vod
// main-table DDL against v11 database/migrations/20260910000004_create_vod_tables.php
// (the vod block, lines 15–103): explicit CREATE TABLE (not AutoMigrate), the
// PK, all 69 columns, the 16 non-unique indexes, the JSON-NULL pic_screenshot,
// the recycled_at soft-delete marker, and the InnoDB/utf8mb4 engine/charset. It
// also locks that the main table has NO unique key (uniqueness lives on the
// split tables) and NO foreign key.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		// Table and dialect markers.
		"CREATE TABLE IF NOT EXISTS vod",
		"ENGINE=InnoDB",
		"utf8mb4",
		// Columns (all 69, in v11 order).
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"group_id SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"name VARCHAR(255) NOT NULL DEFAULT ''",
		"sub VARCHAR(255) NOT NULL DEFAULT ''",
		"en VARCHAR(255) NOT NULL DEFAULT ''",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"audit_remark VARCHAR(255) NOT NULL DEFAULT ''",
		"letter CHAR(1) NOT NULL DEFAULT ''",
		"color VARCHAR(6) NOT NULL DEFAULT ''",
		"pic VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_thumb VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_slide VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_original VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_screenshot JSON NULL DEFAULT NULL",
		"blurb VARCHAR(255) NOT NULL DEFAULT ''",
		"remarks VARCHAR(100) NOT NULL DEFAULT ''",
		"pubdate VARCHAR(100) NOT NULL DEFAULT ''",
		"published_at DATETIME NULL DEFAULT NULL",
		"total MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"serial VARCHAR(20) NOT NULL DEFAULT '0'",
		"tv VARCHAR(30) NOT NULL DEFAULT ''",
		"weekday VARCHAR(30) NOT NULL DEFAULT ''",
		"area VARCHAR(20) NOT NULL DEFAULT ''",
		"lang VARCHAR(20) NOT NULL DEFAULT ''",
		"year SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"version VARCHAR(30) NOT NULL DEFAULT ''",
		"state VARCHAR(30) NOT NULL DEFAULT ''",
		"author VARCHAR(60) NOT NULL DEFAULT ''",
		"jump_url VARCHAR(150) NOT NULL DEFAULT ''",
		"tpl VARCHAR(30) NOT NULL DEFAULT ''",
		"tpl_play VARCHAR(30) NOT NULL DEFAULT ''",
		"tpl_down VARCHAR(30) NOT NULL DEFAULT ''",
		"is_end TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"level TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"copyright TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"points SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"points_play SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"points_down SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"hits INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_day INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_week INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_month INT UNSIGNED NOT NULL DEFAULT 0",
		"duration VARCHAR(10) NOT NULL DEFAULT ''",
		"up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0",
		"score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"try_see SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"douban_id INT UNSIGNED NOT NULL DEFAULT 0",
		"douban_score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0",
		"reurl VARCHAR(255) NOT NULL DEFAULT ''",
		"pwd VARCHAR(10) NOT NULL DEFAULT ''",
		"pwd_url VARCHAR(255) NOT NULL DEFAULT ''",
		"pwd_play VARCHAR(10) NOT NULL DEFAULT ''",
		"pwd_play_url VARCHAR(255) NOT NULL DEFAULT ''",
		"pwd_down VARCHAR(10) NOT NULL DEFAULT ''",
		"pwd_down_url VARCHAR(255) NOT NULL DEFAULT ''",
		"content MEDIUMTEXT NULL DEFAULT NULL",
		"has_plot TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"share_count INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_at DATETIME NULL DEFAULT NULL",
		"made_at DATETIME NULL DEFAULT NULL",
		"recycled_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		// PK and the 16 non-unique indexes.
		"PRIMARY KEY (id)",
		"KEY idx_list (type_id, status, updated_at)",
		"KEY idx_type1 (type_id_1, status, updated_at)",
		"KEY idx_level (level, status, updated_at)",
		"KEY idx_hits (status, hits)",
		"KEY idx_hits_day (status, hits_day)",
		"KEY idx_hits_week (status, hits_week)",
		"KEY idx_hits_month (status, hits_month)",
		"KEY idx_score (status, score)",
		"KEY idx_created (created_at)",
		"KEY idx_published (status, published_at)",
		"KEY idx_name (name(64))",
		"KEY idx_en (en(64))",
		"KEY idx_letter (letter)",
		"KEY idx_filter (type_id, year, area, lang)",
		"KEY idx_recycle (recycled_at)",
		"KEY idx_group (group_id)",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("vod DDL missing %q", want)
		}
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS vod") {
		t.Errorf("vod Down missing DROP TABLE IF EXISTS vod:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("vod migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// The main table must NOT declare a UNIQUE KEY (per-vod uniqueness lives on
	// the split tables) and must NOT declare a FOREIGN KEY (v11 declares none).
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("vod main table must not declare a UNIQUE KEY (uniqueness lives on split tables):\n%s", ddl)
	}
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("vod main table must not declare a FOREIGN KEY (v11 declares none):\n%s", ddl)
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

// sqliteProbeMigrations mirrors Migrations()'s version numbering and name with a
// SQLite-compatible DDL, so the slice's ordering and the versionledger
// application/replay/rejection behaviors can be exercised without a MySQL
// server (the MySQL dialect of the real DDL is proven by vod_mysql_test.go).
func sqliteProbeMigrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      []string{`CREATE TABLE IF NOT EXISTS vod_probe (id INTEGER PRIMARY KEY)`},
			Down:    []string{`DROP TABLE IF EXISTS vod_probe`},
		},
	}
}

// TestVersionLedgerSQLiteCompatibility drives the vod slice's version numbering
// through the shared versionledger service on SQLite: the first Up applies the
// single version, a second Up applies nothing and keeps the fingerprint stable
// (replay 0), and a duplicate version is rejected before any write. This is the
// SQLite-compatibility half of the acceptance; the real MySQL DDL, column/index
// metadata and reentrancy are covered by vod_mysql_test.go.
func TestVersionLedgerSQLiteCompatibility(t *testing.T) {
	ctx := context.Background()

	t.Run("apply_then_replay_zero_increment", func(t *testing.T) {
		svc := versionledger.New(versionledger.NewGormStore(openSQLite(t)))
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
	})

	t.Run("duplicate_version_rejected_before_write", func(t *testing.T) {
		svc := versionledger.New(versionledger.NewGormStore(openSQLite(t)))
		probes := sqliteProbeMigrations()
		probes = append(probes, probes[0]) // same version twice
		_, err := svc.Up(ctx, probes)
		if got := versionledger.Code(err); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
			t.Fatalf("Up(duplicate) code = %q, want %q (err=%v)", got, versionledger.Code(versionledger.ErrDuplicateVersion), err)
		}
	})
}
