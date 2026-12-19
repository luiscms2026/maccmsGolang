package class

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
		t.Fatal("Up is empty: the class table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the class
// DDL against the class block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php:73: explicit
// CREATE TABLE (not AutoMigrate), the five columns with exact
// types/widths/defaults, the PK, the UNIQUE KEY uk_mid_name (mid, name), the
// absence of any updated_at / soft-delete / secondary-index, and the
// InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS class",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"name VARCHAR(60) NOT NULL DEFAULT ''",
		"mid TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"use_count INT UNSIGNED NOT NULL DEFAULT 0",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_mid_name (mid, name)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("class DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS class") {
		t.Errorf("class Down missing DROP TABLE IF EXISTS class:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("class migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// v11 facts that must NOT appear in this table:
	//   - no updated_at column (the dictionary row only tracks created_at);
	//   - no soft-delete column (no recycled_at / deleted_at);
	//   - no secondary (non-unique) index besides uk_mid_name.
	for _, forbidden := range []string{
		"updated_at",
		"recycled_at",
		"deleted_at",
		"KEY idx_",
		"UNIQUE KEY uk_name",
	} {
		if strings.Contains(ddl, forbidden) {
			t.Errorf("class DDL must not contain %q:\n%s", forbidden, ddl)
		}
	}
}
