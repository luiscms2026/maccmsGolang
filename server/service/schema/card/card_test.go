package card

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
		t.Fatal("Up is empty: the card table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the card
// DDL against the v11 card table (database/migrations/20260910000009_create_
// points_trade_tables.php:108-126 with the 20260918000101 password CHAR(64)
// ALTER merged): explicit CREATE TABLE (not AutoMigrate), the 10 columns with
// exact types/widths/defaults, the PK, the UNIQUE KEY uk_no, KEY idx_user /
// idx_use_status, and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS card",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"no VARCHAR(32) NOT NULL DEFAULT ''",
		"password CHAR(64) NOT NULL DEFAULT ''",
		"money DECIMAL(12,2) UNSIGNED NOT NULL DEFAULT 0.00",
		"points INT UNSIGNED NOT NULL DEFAULT 0",
		"use_status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"sale_status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"user_id INT UNSIGNED NOT NULL DEFAULT 0",
		"used_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_no (no)",
		"KEY idx_user (user_id)",
		"KEY idx_use_status (use_status)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("card DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS card") {
		t.Errorf("card Down missing DROP TABLE IF EXISTS card:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("card migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// The password column must be the sha256 hash width (CHAR(64)), not the base
	// migration's VARCHAR(32) plaintext, and the deferred encrypted_password
	// column must be absent (no Go consumer yet; see the package comment).
	if strings.Contains(ddl, "password VARCHAR(32)") {
		t.Errorf("card DDL must not keep the base VARCHAR(32) plaintext password:\n%s", ddl)
	}
	if strings.Contains(ddl, "encrypted_password") {
		t.Errorf("card DDL must not include encrypted_password (deferred, no Go consumer):\n%s", ddl)
	}
}
