package contentrelation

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
		t.Fatal("Up is empty: the content_relation table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// content_relation DDL against the content_relation block of v11
// database/migrations/20260910000003_create_taxonomy_tables.php:90: explicit
// CREATE TABLE (not AutoMigrate), the seven columns with exact
// types/widths/defaults, the PK, the UNIQUE KEY uk_rel
// (src_mid, src_id, dst_mid, dst_id, dst_name), the KEY idx_dst (dst_mid,
// dst_id), and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS content_relation",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"src_mid TINYINT UNSIGNED NOT NULL",
		"src_id INT UNSIGNED NOT NULL",
		"dst_mid TINYINT UNSIGNED NOT NULL",
		"dst_id INT UNSIGNED NOT NULL DEFAULT 0",
		"dst_name VARCHAR(255) NOT NULL DEFAULT ''",
		"sort SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_rel (src_mid, src_id, dst_mid, dst_id, dst_name)",
		"KEY idx_dst (dst_mid, dst_id)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("content_relation DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS content_relation") {
		t.Errorf("content_relation Down missing DROP TABLE IF EXISTS content_relation:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("content_relation migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// v11 facts that must NOT appear in this table:
	//   - no created_at / updated_at column (a pure join row, ordered by sort);
	//   - no soft-delete column (no recycled_at / deleted_at);
	//   - no foreign key (v11 uses an application-level guarantee);
	//   - no secondary (non-unique) index besides idx_dst.
	for _, forbidden := range []string{
		"created_at",
		"updated_at",
		"recycled_at",
		"deleted_at",
		"FOREIGN KEY",
		"CONSTRAINT",
	} {
		if strings.Contains(ddl, forbidden) {
			t.Errorf("content_relation DDL must not contain %q:\n%s", forbidden, ddl)
		}
	}
}
