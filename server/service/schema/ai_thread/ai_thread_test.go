package ai_thread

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
		t.Fatal("Up is empty: the ai_thread table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// ai_thread DDL against the ai_thread block of v11
// database/migrations/20261015117801_create_ai_thread_tables.php: explicit
// CREATE TABLE (not AutoMigrate), the 11 columns with exact
// types/widths/defaults, the PK, the UNIQUE KEY uk_uid, KEY idx_user /
// idx_client, and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS ai_thread",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"uid VARCHAR(32) NOT NULL",
		"user_id INT UNSIGNED NOT NULL DEFAULT 0",
		"client_id VARCHAR(64) NOT NULL DEFAULT ''",
		"title VARCHAR(120) NOT NULL DEFAULT ''",
		"search_mode VARCHAR(16) NOT NULL DEFAULT 'fast'",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"message_count INT UNSIGNED NOT NULL DEFAULT 0",
		"last_response_id VARCHAR(40) NOT NULL DEFAULT ''",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_uid (uid)",
		"KEY idx_user (user_id, status, updated_at)",
		"KEY idx_client (client_id, status, updated_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("ai_thread DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS ai_thread") {
		t.Errorf("ai_thread Down missing DROP TABLE IF EXISTS ai_thread:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("ai_thread migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// deleted_at must not be present (v11 无软删除，删除即物理删含消息).
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("ai_thread must have no deleted_at (v11 无软删除):\n%s", ddl)
	}
	// ai_thread_message is created by the same v11 migration file but must not
	// leak into this package's Up (it is a separate slice F01116).
	if strings.Contains(ddl, "ai_thread_message") {
		t.Errorf("ai_thread Up must not create ai_thread_message:\n%s", ddl)
	}
}
