package ip_block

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
	if m.Name != migrationName {
		t.Fatalf("Name = %q, want %q", m.Name, migrationName)
	}
	if len(m.Up) == 0 {
		t.Fatal("Up is empty: the ip_block table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// ip_block DDL against v11 database/migrations/20260921000402_create_ip_block_table.php:
// explicit CREATE TABLE (not AutoMigrate), the 9 columns with exact
// types/widths/defaults, the PK, the three non-unique indexes, and the
// InnoDB/utf8mb4 engine/charset. It also asserts the audit-table invariants:
// no UNIQUE KEY (the same ip_or_cidr may appear in many history rows), no
// foreign key, and no soft-delete GORM column (unban is revoked_at/revoked_by,
// not DeletedAt).
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS ip_block",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"ip_or_cidr VARCHAR(64) NOT NULL",
		"reason VARCHAR(255) NOT NULL",
		"source VARCHAR(10) NOT NULL",
		"created_by VARCHAR(60) NOT NULL DEFAULT 'system'",
		"expires_at DATETIME NOT NULL",
		"revoked_at DATETIME NULL DEFAULT NULL",
		"revoked_by VARCHAR(60) NULL DEFAULT NULL",
		"created_at DATETIME NOT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_ip_or_cidr (ip_or_cidr)",
		"KEY idx_expires_at (expires_at)",
		"KEY idx_created_at (created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("ip_block DDL missing %q:\n%s", want, ddl)
		}
	}

	// ip_block is an append-only audit/event record: it must carry no UNIQUE KEY
	// (v11 declares none) — the same ip_or_cidr may be banned and unbanned many
	// times, producing many rows.
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("ip_block DDL must not declare a UNIQUE KEY (audit event record):\n%s", ddl)
	}

	// v11 declares no foreign key (same as the repository's log/record tables).
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("ip_block DDL must not declare a foreign key:\n%s", ddl)
	}

	// Unban is a soft delete via revoked_at/revoked_by, not a GORM DeletedAt.
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("ip_block DDL must not declare a deleted_at soft-delete column (unban uses revoked_at):\n%s", ddl)
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS ip_block") {
		t.Errorf("ip_block Down missing DROP TABLE IF EXISTS ip_block:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("ip_block migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}
