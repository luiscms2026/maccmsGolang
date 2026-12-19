package config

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
		t.Fatal("Up is empty: the config table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the config
// DDL against the config block of v11
// database/migrations/20260910000001_create_config_tables.php:15: explicit
// CREATE TABLE (not AutoMigrate), the six columns with exact types/widths/
// defaults, the PK, the UNIQUE KEY uk_scope_name (scope, name), and the
// InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS config",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"scope VARCHAR(32) NOT NULL DEFAULT ''",
		"name VARCHAR(64) NOT NULL DEFAULT ''",
		"value JSON NULL DEFAULT NULL",
		"remark VARCHAR(255) NOT NULL DEFAULT ''",
		"updated_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_scope_name (scope, name)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("config DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS config") {
		t.Errorf("config Down missing DROP TABLE IF EXISTS config:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("config migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// v11 facts that must NOT appear in this table:
	//   - no created_at column (v11 config has only updated_at);
	//   - no soft-delete column (no deleted_at / recycled_at);
	//   - no foreign key.
	for _, forbidden := range []string{
		"created_at",
		"deleted_at",
		"recycled_at",
		"FOREIGN KEY",
		"CONSTRAINT",
	} {
		if strings.Contains(ddl, forbidden) {
			t.Errorf("config DDL must not contain %q:\n%s", forbidden, ddl)
		}
	}
}
