package typeschema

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
		t.Fatal("Up is empty: the type table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the type
// DDL against the type block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php: explicit
// CREATE TABLE (not AutoMigrate), the 22 columns with exact types/widths/
// defaults, the PK, the three KEYs (idx_mid_status_sort / idx_pid / idx_en),
// and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS type",
		"id SMALLINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"name VARCHAR(60) NOT NULL DEFAULT ''",
		"en VARCHAR(60) NOT NULL DEFAULT ''",
		"sort SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"mid TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"pid SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"tpl VARCHAR(30) NOT NULL DEFAULT ''",
		"tpl_list VARCHAR(30) NOT NULL DEFAULT ''",
		"tpl_detail VARCHAR(30) NOT NULL DEFAULT ''",
		"tpl_play VARCHAR(30) NOT NULL DEFAULT ''",
		"tpl_down VARCHAR(30) NOT NULL DEFAULT ''",
		"seo_key VARCHAR(255) NOT NULL DEFAULT ''",
		"seo_des VARCHAR(255) NOT NULL DEFAULT ''",
		"seo_title VARCHAR(255) NOT NULL DEFAULT ''",
		"union_ids JSON NULL DEFAULT NULL",
		"extend JSON NULL DEFAULT NULL",
		"logo VARCHAR(255) NOT NULL DEFAULT ''",
		"pic VARCHAR(1024) NOT NULL DEFAULT ''",
		"jump_url VARCHAR(255) NOT NULL DEFAULT ''",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_mid_status_sort (mid, status, sort)",
		"KEY idx_pid (pid)",
		"KEY idx_en (en)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("type DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS type") {
		t.Errorf("type Down missing DROP TABLE IF EXISTS type:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("type migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 type.en 只有普通索引（应用层判重），不得出现 UNIQUE KEY。
	if strings.Contains(ddl, "UNIQUE KEY") || strings.Contains(ddl, "UNIQUE INDEX") {
		t.Errorf("type DDL must not declare a UNIQUE KEY (v11 type.en is application-level unique):\n%s", ddl)
	}
}
