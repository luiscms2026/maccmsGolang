package access_anomaly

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
		t.Fatal("Up is empty: the access_anomaly table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// access_anomaly DDL against v11
// database/migrations/20260921000401_create_access_anomaly_table.php: explicit
// CREATE TABLE (not AutoMigrate), the 11 columns with exact types/widths/
// defaults, the PK, the UNIQUE KEY uk_type_ip, KEY idx_created_at /
// idx_last_seen_at, and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS access_anomaly",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"type VARCHAR(30) NOT NULL",
		"ip_or_segment VARCHAR(64) NOT NULL",
		"matched_rule VARCHAR(255) NOT NULL DEFAULT ''",
		"hit_count INT UNSIGNED NOT NULL DEFAULT 1",
		"disposition VARCHAR(20) NOT NULL",
		"reason VARCHAR(255) NOT NULL DEFAULT ''",
		"first_seen_at DATETIME NOT NULL",
		"last_seen_at DATETIME NOT NULL",
		"created_at DATETIME NOT NULL",
		"updated_at DATETIME NOT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_type_ip (type, ip_or_segment)",
		"KEY idx_created_at (created_at)",
		"KEY idx_last_seen_at (last_seen_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("access_anomaly DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS access_anomaly") {
		t.Errorf("access_anomaly Down missing DROP TABLE IF EXISTS access_anomaly:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("access_anomaly migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}
