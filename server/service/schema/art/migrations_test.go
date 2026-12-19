package art

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger's list validation (positive, unique,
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
		t.Fatal("Up is empty: the art table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the `art`
// DDL against v11 database/migrations/20260910000005_create_art_tables.php:15:
// explicit CREATE TABLE (not AutoMigrate), the PK, the full column set and the
// index set, and the InnoDB/utf8mb4 engine/charset. Every column is checked so
// a dropped column from the v11 shape fails loudly.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS art",
		"PRIMARY KEY (id)",
		// Columns, in v11 create order (see 20260910000005_create_art_tables.php).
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
		"author VARCHAR(30) NOT NULL DEFAULT ''",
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
		"title MEDIUMTEXT NULL DEFAULT NULL",
		"note MEDIUMTEXT NULL DEFAULT NULL",
		"content MEDIUMTEXT NULL DEFAULT NULL",
		"hits_at DATETIME NULL DEFAULT NULL",
		"made_at DATETIME NULL DEFAULT NULL",
		"recycled_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		// Indexes.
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
		// Engine / charset / collation.
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("art DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS art") {
		t.Errorf("art Down missing DROP TABLE IF EXISTS art:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("art migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}

// TestMigrationExcludesArtI18nAndDeletedAt locks the two structural boundaries
// of this slice:
//
//   - it must NOT create art_i18n: that table shares the v11 migration file but
//     is owned by the separate server/service/schema/art_i18n slice (F01125);
//   - it must NOT carry a GORM deleted_at column: v11 uses recycled_at
//     (datetime NULL) as the recycle-bin soft-delete, not GORM's deleted_at.
//
// If a future change adds either, this test fails so the slice boundary is
// never silently widened.
func TestMigrationExcludesArtI18nAndDeletedAt(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")

	if strings.Contains(ddl, "art_i18n") {
		t.Errorf("art slice must not create art_i18n (owned by server/service/schema/art_i18n):\n%s", ddl)
	}
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("art DDL must use recycled_at soft-delete, not GORM deleted_at:\n%s", ddl)
	}
}
