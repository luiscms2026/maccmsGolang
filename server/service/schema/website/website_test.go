package website

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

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
		t.Fatal("Up is empty: the website table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestVersionUniqueWithinWiredOrder asserts the website slice's continuing
// version is strictly greater than the already-wired head (ai_response_feedback
// 20261016118102) and greater than the sibling topic / topic_i18n provisional
// versions (20261016118103 / 20261016118104) so the integrator can append it
// without renumbering, and that it does not reuse the v11 timestamp already
// claimed by the sibling actor slice (20260910000007).
func TestVersionUniqueWithinWiredOrder(t *testing.T) {
	if Version <= 20260910000007 {
		t.Fatalf("Version %d must be greater than actor's claimed 20260910000007", Version)
	}
	if Version <= 20261016118102 {
		t.Fatalf("Version %d must sort after the wired head ai_response_feedback 20261016118102", Version)
	}
	if Version <= 20261016118104 {
		t.Fatalf("Version %d must sort after the sibling topic_i18n 20261016118104", Version)
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// website DDL against the website block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (lines 183-230, with the 20260912000002 recycled_at ALTER merged): explicit
// CREATE TABLE (not AutoMigrate), the 41 columns with exact types/widths/
// defaults, the PK, the seven KEYs (idx_list / idx_level / idx_hits /
// idx_referer / idx_name / idx_letter / idx_recycle), and the
// InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS website",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"name VARCHAR(60) NOT NULL DEFAULT ''",
		"sub VARCHAR(255) NOT NULL DEFAULT ''",
		"en VARCHAR(255) NOT NULL DEFAULT ''",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"letter CHAR(1) NOT NULL DEFAULT ''",
		"color VARCHAR(6) NOT NULL DEFAULT ''",
		"is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"sort INT NOT NULL DEFAULT 0",
		"jump_url VARCHAR(255) NOT NULL DEFAULT ''",
		"pic VARCHAR(1024) NOT NULL DEFAULT ''",
		"pic_screenshot JSON NULL DEFAULT NULL",
		"logo VARCHAR(255) NOT NULL DEFAULT ''",
		"area VARCHAR(20) NOT NULL DEFAULT ''",
		"lang VARCHAR(20) NOT NULL DEFAULT ''",
		"level TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"hits INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_day INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_week INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_month INT UNSIGNED NOT NULL DEFAULT 0",
		"referer INT UNSIGNED NOT NULL DEFAULT 0",
		"referer_day INT UNSIGNED NOT NULL DEFAULT 0",
		"referer_week INT UNSIGNED NOT NULL DEFAULT 0",
		"referer_month INT UNSIGNED NOT NULL DEFAULT 0",
		"score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0",
		"score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"remarks VARCHAR(100) NOT NULL DEFAULT ''",
		"tpl VARCHAR(30) NOT NULL DEFAULT ''",
		"blurb VARCHAR(255) NOT NULL DEFAULT ''",
		"content MEDIUMTEXT NULL DEFAULT NULL",
		"hits_at DATETIME NULL DEFAULT NULL",
		"made_at DATETIME NULL DEFAULT NULL",
		"referer_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"recycled_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_list (type_id, status, sort)",
		"KEY idx_level (level, status)",
		"KEY idx_hits (status, hits)",
		"KEY idx_referer (status, referer)",
		"KEY idx_name (name)",
		"KEY idx_letter (letter)",
		"KEY idx_recycle (recycled_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("website DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS website") {
		t.Errorf("website Down missing DROP TABLE IF EXISTS website:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("website migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// website.name is only 60 wide (not actor.name's 255) and idx_name has no
	// prefix limit (unlike actor/topic's name(64)); alias is actor-only.
	for _, absent := range []string{"alias ", "idx_name (name(64))"} {
		if strings.Contains(ddl, absent) {
			t.Errorf("website DDL must not contain %q (not part of the v11 website block):\n%s", absent, ddl)
		}
	}
}
