package ai_suggestion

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
	if m.Name != migrationName {
		t.Fatalf("Name = %q, want %q", m.Name, migrationName)
	}
	if len(m.Up) == 0 {
		t.Fatal("Up is empty: the ai_suggestion table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// ai_suggestion DDL against v11 database/migrations/20260920000801_create_ai_suggestion_table.php
// merged with 20261006000201_add_confidence_to_ai_suggestion_table.php:
// explicit CREATE TABLE (not AutoMigrate), the PK, the four non-unique indexes,
// the merged confidence column, and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS ai_suggestion",
		"PRIMARY KEY (id)",
		"KEY idx_content (mid, rid, type)",
		"KEY idx_status (status)",
		"KEY idx_created_at (created_at)",
		"KEY idx_ai_task (ai_task_id)",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"mid TINYINT UNSIGNED NOT NULL",
		"rid INT UNSIGNED NOT NULL",
		"type VARCHAR(20) NOT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"ai_task_id BIGINT UNSIGNED NOT NULL",
		"prompt_version VARCHAR(40) NOT NULL",
		"model VARCHAR(100) NOT NULL",
		"original_value MEDIUMTEXT NOT NULL",
		"suggested_value MEDIUMTEXT NULL DEFAULT NULL",
		"generation_error TEXT NULL DEFAULT NULL",
		"confidence DECIMAL(4,3) NULL DEFAULT NULL",
		"processed_by INT UNSIGNED NULL DEFAULT NULL",
		"processed_at DATETIME NULL DEFAULT NULL",
		"reverted_by INT UNSIGNED NULL DEFAULT NULL",
		"reverted_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"ENGINE=InnoDB",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("ai_suggestion DDL missing %q:\n%s", want, ddl)
		}
	}

	// v11 契约：无唯一键 —— (mid,rid,type) 的 pending 查重是应用层行为，
	// idx_content 只加速查询，不是约束。这里锁定该契约不被误加唯一键。
	if strings.Contains(ddl, "UNIQUE KEY") {
		t.Errorf("ai_suggestion must have no UNIQUE KEY (v11 契约：应用层查重，无 DB 唯一约束):\n%s", ddl)
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS ai_suggestion") {
		t.Errorf("ai_suggestion Down missing DROP TABLE IF EXISTS ai_suggestion:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("ai_suggestion migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}
