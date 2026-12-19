package contentcheckrun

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
		t.Fatal("Up is empty: the content_check_run table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// content_check_run DDL against v11
// database/migrations/20261025130001_create_content_check_run_table.php:
// explicit CREATE TABLE (not AutoMigrate), the fixed PK id (NOT auto-increment),
// the JSON cursor, the unsigned locked_until default 0, the nullable updated_at,
// the reentrant seed INSERT IGNORE, and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS content_check_run",
		"PRIMARY KEY (id)",
		"id INT UNSIGNED NOT NULL",
		"`cursor` JSON NULL DEFAULT NULL",
		"locked_until INT UNSIGNED NOT NULL DEFAULT 0",
		"updated_at DATETIME NULL DEFAULT NULL",
		"ENGINE=InnoDB",
		"utf8mb4",
		// The single-row seed is reentrant via the id primary key.
		"INSERT IGNORE INTO content_check_run (id, `cursor`, locked_until, updated_at) VALUES (1, NULL, 0, NOW())",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("content_check_run DDL missing %q:\n%s", want, ddl)
		}
	}

	// v11 sets 'id' => false (fixed id, NOT auto-increment); AutoMigrate-style
	// auto-increment would drift the single-row invariant.
	if strings.Contains(ddl, "AUTO_INCREMENT") {
		t.Errorf("content_check_run id must NOT be AUTO_INCREMENT (v11 'id' => false):\n%s", ddl)
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS content_check_run") {
		t.Errorf("content_check_run Down missing DROP TABLE IF EXISTS content_check_run:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("content_check_run migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}
