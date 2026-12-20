package tag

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
		t.Fatal("Up is empty: the tag table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the tag
// DDL against the tag block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php plus the
// merged 20260911000001 uk_slug ALTER: explicit CREATE TABLE (not AutoMigrate),
// the 5 columns with exact types/widths/defaults, the PK, UNIQUE KEY uk_name,
// UNIQUE KEY uk_slug (merged), the ordinary KEY idx_use_count, no updated_at,
// and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS tag",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"name VARCHAR(60) NOT NULL DEFAULT ''",
		"slug VARCHAR(60) NOT NULL DEFAULT ''",
		"use_count INT UNSIGNED NOT NULL DEFAULT 0",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_name (name)",
		"UNIQUE KEY uk_slug (slug)",
		"KEY idx_use_count (use_count)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("tag DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS tag") {
		t.Errorf("tag Down missing DROP TABLE IF EXISTS tag:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("tag migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 tag has no updated_at column (only created_at). Lock that absence.
	if strings.Contains(ddl, "updated_at") {
		t.Errorf("tag DDL must not declare an updated_at column (v11 tag only has created_at):\n%s", ddl)
	}
	// id is INT UNSIGNED, not SMALLINT (unlike the sibling type table).
	if strings.Contains(ddl, "id SMALLINT") {
		t.Errorf("tag id must be INT UNSIGNED, not SMALLINT (v11 tag id is integer):\n%s", ddl)
	}
}
