package ai_client_action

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
		t.Fatal("Up is empty: the ai_client_action table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// ai_client_action DDL against the ai_client_action block of v11
// database/migrations/20261016118101_create_ai_client_action_tables.php:
// explicit CREATE TABLE (not AutoMigrate), the 10 columns with exact
// types/widths/defaults, the PK, the UNIQUE KEY uk_action, KEY idx_response /
// idx_thread, and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS ai_client_action",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"action_id VARCHAR(32) NOT NULL",
		"thread_id BIGINT UNSIGNED NOT NULL",
		"response_id VARCHAR(40) NOT NULL",
		"name VARCHAR(40) NOT NULL",
		"arguments JSON NULL DEFAULT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"state JSON NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"consumed_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_action (action_id)",
		"KEY idx_response (response_id)",
		"KEY idx_thread (thread_id)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("ai_client_action DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS ai_client_action") {
		t.Errorf("ai_client_action Down missing DROP TABLE IF EXISTS ai_client_action:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("ai_client_action migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// ai_response_feedback is created by the same v11 migration file but must
	// not leak into this package's Up (it is a separate slice).
	if strings.Contains(ddl, "ai_response_feedback") {
		t.Errorf("ai_client_action Up must not create ai_response_feedback:\n%s", ddl)
	}
}
