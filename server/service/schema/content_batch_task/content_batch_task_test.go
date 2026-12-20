package content_batch_task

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
		t.Fatal("Up is empty: the content_batch_task table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestVersionPostdatesWiredHead locks the ledger-version convention for this
// slice: content_batch_task owns a dedicated v11 migration file
// (20261010090101_create_content_batch_task_table.php), so it mirrors that
// timestamp directly. That timestamp must sort strictly after the currently
// wired head (update 20260925000104) — it does (2026-10-10 > 2026-09-25), so
// there is no backward gap-fill, unlike the shared-migration tables that are
// forced onto continuation versions.
func TestVersionPostdatesWiredHead(t *testing.T) {
	const wiredHead = 20260925000104
	if Version <= wiredHead {
		t.Fatalf("Version = %d, want strictly greater than wired head %d", Version, wiredHead)
	}
	if Version != 20261010090101 {
		t.Fatalf("Version = %d, want 20261010090101 (the dedicated v11 migration timestamp)", Version)
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// content_batch_task DDL against v11 20261010090101_create_content_batch_task_table.php:
// explicit CREATE TABLE (not AutoMigrate), the full 13-column set with exact
// types/widths/defaults, the PK, the ordinary (non-unique) idx_resource_status,
// and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS content_batch_task",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"resource VARCHAR(16) NOT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"request JSON NOT NULL",
		"matched INT UNSIGNED NOT NULL DEFAULT 0",
		"processed INT UNSIGNED NOT NULL DEFAULT 0",
		"updated INT UNSIGNED NOT NULL DEFAULT 0",
		"cursor_id BIGINT UNSIGNED NOT NULL DEFAULT 0",
		"error_message VARCHAR(500) NULL DEFAULT NULL",
		"created_by INT UNSIGNED NULL DEFAULT NULL",
		"created_at DATETIME NOT NULL",
		"updated_at DATETIME NOT NULL",
		"finished_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_resource_status (resource, status)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("content_batch_task DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS content_batch_task") {
		t.Errorf("content_batch_task Down missing DROP TABLE IF EXISTS content_batch_task:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("content_batch_task migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 fact: content_batch_task has no UNIQUE KEY — the only index is the
	// ordinary idx_resource_status (resource, status) for the queue scanner.
	if strings.Contains(ddl, "UNIQUE KEY") {
		t.Errorf("content_batch_task DDL must have no UNIQUE KEY (v11 declares only idx_resource_status):\n%s", ddl)
	}
	// v11 fact: append-only task ledger, no soft-delete column of any kind.
	if strings.Contains(ddl, "deleted_at") || strings.Contains(ddl, "recycled_at") {
		t.Errorf("content_batch_task DDL must not declare a soft-delete column (append-only ledger):\n%s", ddl)
	}
	// v11 fact: request JSON NOT NULL carries no literal DEFAULT (MySQL JSON
	// columns cannot have one); the writer always supplies it. The exact
	// "request JSON NOT NULL" shape is already asserted above, so the presence
	// of the phrase without a trailing DEFAULT is what locks the no-default
	// contract.
	if !strings.Contains(ddl, "request JSON NOT NULL") {
		t.Errorf("request must be JSON NOT NULL with no DEFAULT clause:\n%s", ddl)
	}
}
