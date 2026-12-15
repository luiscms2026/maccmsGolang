package openapp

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
		t.Fatal("Up is empty: the open_app table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the open_app
// DDL against v11 database/migrations/20260920000101_create_open_app_table.php:
// explicit CREATE TABLE (not AutoMigrate), the PK, the UNIQUE KEY idx_app_key,
// the KEY idx_status, and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS open_app",
		"PRIMARY KEY (id)",
		"UNIQUE KEY idx_app_key (app_key)",
		"KEY idx_status (status)",
		"name VARCHAR(80) NOT NULL",
		"app_key VARCHAR(64) NOT NULL",
		"app_secret VARCHAR(128) NOT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"scope TEXT NOT NULL",
		"daily_quota INT UNSIGNED NOT NULL DEFAULT 10000",
		"remark VARCHAR(255) NOT NULL DEFAULT ''",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("open_app DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS open_app") {
		t.Errorf("open_app Down missing DROP TABLE IF EXISTS open_app:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("open_app migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}
