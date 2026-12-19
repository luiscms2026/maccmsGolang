package actor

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
		t.Fatal("Up is empty: the actor table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the actor
// DDL against the actor block of v11
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (with the 20260912000001 recycled_at ALTER merged): explicit CREATE TABLE
// (not AutoMigrate), the 41 columns with exact types/widths/defaults, the PK,
// the eight KEYs (idx_list / idx_level / idx_name / idx_en / idx_letter /
// idx_area_sex / idx_hits / idx_recycle), and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS actor",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"type_id SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"type_id_1 SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"name VARCHAR(255) NOT NULL DEFAULT ''",
		"en VARCHAR(255) NOT NULL DEFAULT ''",
		"alias VARCHAR(255) NOT NULL DEFAULT ''",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"letter CHAR(1) NOT NULL DEFAULT ''",
		"sex CHAR(1) NOT NULL DEFAULT ''",
		"color VARCHAR(6) NOT NULL DEFAULT ''",
		"pic VARCHAR(1024) NOT NULL DEFAULT ''",
		"blurb VARCHAR(255) NOT NULL DEFAULT ''",
		"remarks VARCHAR(100) NOT NULL DEFAULT ''",
		"area VARCHAR(20) NOT NULL DEFAULT ''",
		"height VARCHAR(10) NOT NULL DEFAULT ''",
		"weight VARCHAR(10) NOT NULL DEFAULT ''",
		"birthday VARCHAR(10) NOT NULL DEFAULT ''",
		"birth_area VARCHAR(20) NOT NULL DEFAULT ''",
		"blood VARCHAR(10) NOT NULL DEFAULT ''",
		"starsign VARCHAR(10) NOT NULL DEFAULT ''",
		"school VARCHAR(20) NOT NULL DEFAULT ''",
		"works VARCHAR(255) NOT NULL DEFAULT ''",
		"level TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"hits INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_day INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_week INT UNSIGNED NOT NULL DEFAULT 0",
		"hits_month INT UNSIGNED NOT NULL DEFAULT 0",
		"score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0",
		"score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0",
		"tpl VARCHAR(30) NOT NULL DEFAULT ''",
		"jump_url VARCHAR(150) NOT NULL DEFAULT ''",
		"content TEXT NULL DEFAULT NULL",
		"hits_at DATETIME NULL DEFAULT NULL",
		"made_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"recycled_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_list (type_id, status, updated_at)",
		"KEY idx_level (level, status, updated_at)",
		"KEY idx_name (name(64))",
		"KEY idx_en (en(64))",
		"KEY idx_letter (letter)",
		"KEY idx_area_sex (area, sex)",
		"KEY idx_hits (status, hits)",
		"KEY idx_recycle (recycled_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("actor DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS actor") {
		t.Errorf("actor Down missing DROP TABLE IF EXISTS actor:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("actor migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}
