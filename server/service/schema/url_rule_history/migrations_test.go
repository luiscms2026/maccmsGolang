package url_rule_history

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
		t.Fatal("Up is empty: the url_rule_history table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// url_rule_history DDL against v11
// database/migrations/20260924002301_create_url_rule_history_table.php:
// explicit CREATE TABLE (not AutoMigrate), the PK, all four columns, the two
// non-unique indexes, and the InnoDB/utf8mb4 engine/charset. It also asserts
// the append-only shape (no unique key, no created_at/updated_at/deleted_at).
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS url_rule_history",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"type VARCHAR(32) NOT NULL",
		"old_template VARCHAR(255) NOT NULL",
		"replaced_at DATETIME NOT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_type_replaced_at (type, replaced_at)",
		"KEY idx_replaced_at (replaced_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("url_rule_history DDL missing %q:\n%s", want, ddl)
		}
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS url_rule_history") {
		t.Errorf("url_rule_history Down missing DROP TABLE IF EXISTS url_rule_history:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("url_rule_history migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// url_rule_history is append-only: the v11 migration declares NO unique key
	// (identical type/replaced_at rows must all be recordable), and it carries
	// no created_at/updated_at/deleted_at — replaced_at is the only timestamp.
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("url_rule_history DDL must not declare a UNIQUE KEY (append-only history):\n%s", ddl)
	}
	for _, absent := range []string{"created_at", "updated_at", "deleted_at"} {
		if strings.Contains(ddl, absent) {
			t.Errorf("url_rule_history DDL must not declare %q (v11 has only replaced_at):\n%s", absent, ddl)
		}
	}

	// Column order fidelity: replaced_at must come after old_template (matching
	// v11 addColumn order: id, type, old_template, replaced_at).
	if strings.Index(ddl, "\n  old_template ") > strings.Index(ddl, "\n  replaced_at ") {
		t.Errorf("replaced_at must come after old_template:\n%s", ddl)
	}
}
