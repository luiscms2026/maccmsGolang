package contentchecklog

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
		t.Fatal("Up is empty: the content_check_log table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestVersionPostdatesWiredHead locks the ledger-version convention for this
// slice: content_check_log is the only table created by its v11 migration
// (20261023142301_add_content_check_columns_and_log_table.php), so it mirrors
// that timestamp directly. That timestamp must sort strictly after the
// currently wired head (update 20260925000104) — it does (2026-10-23 >
// 2026-09-25) — and strictly before the sibling content_check_run slice
// (20261025130001), so there is no backward gap-fill and the two content_check
// tables keep v11's own migration order.
func TestVersionPostdatesWiredHead(t *testing.T) {
	const wiredHead = 20260925000104
	if Version <= wiredHead {
		t.Fatalf("Version = %d, want strictly greater than wired head %d", Version, wiredHead)
	}
	if Version != 20261023142301 {
		t.Fatalf("Version = %d, want 20261023142301 (the dedicated v11 migration timestamp)", Version)
	}
	// Sibling content_check_run (v11 20261025130001) sorts after this table,
	// matching v11's migration order.
	const siblingContentCheckRun = 20261025130001
	if Version >= siblingContentCheckRun {
		t.Fatalf("Version = %d, want strictly less than sibling content_check_run %d", Version, siblingContentCheckRun)
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// content_check_log DDL against the content_check_log half of v11
// 20261023142301_add_content_check_columns_and_log_table.php: explicit CREATE
// TABLE (not AutoMigrate), the full 8-column set with exact
// types/widths/defaults, the PK, the three ordinary (non-unique) indexes, and
// the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS content_check_log",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"created_at DATETIME NOT NULL",
		"module VARCHAR(16) NOT NULL DEFAULT ''",
		"content_id INT UNSIGNED NOT NULL DEFAULT 0",
		"name VARCHAR(255) NOT NULL DEFAULT ''",
		"kind VARCHAR(32) NOT NULL DEFAULT ''",
		"result VARCHAR(16) NOT NULL DEFAULT ''",
		"msg VARCHAR(500) NOT NULL DEFAULT ''",
		"PRIMARY KEY (id)",
		"KEY idx_created_at (created_at)",
		"KEY idx_module_content (module, content_id, created_at)",
		"KEY idx_kind_created (kind, created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("content_check_log DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS content_check_log") {
		t.Errorf("content_check_log Down missing DROP TABLE IF EXISTS content_check_log:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("content_check_log migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 fact: content_check_log has no UNIQUE KEY — the three indexes are all
	// ordinary (append-only log, repeated rows must be recordable).
	if strings.Contains(ddl, "UNIQUE KEY") {
		t.Errorf("content_check_log DDL must have no UNIQUE KEY (v11 declares only three ordinary indexes):\n%s", ddl)
	}
	// v11 fact: append-only log, no soft-delete column of any kind.
	if strings.Contains(ddl, "deleted_at") || strings.Contains(ddl, "recycled_at") {
		t.Errorf("content_check_log DDL must not declare a soft-delete column (append-only log):\n%s", ddl)
	}
	// v11 fact: created_at is NOT NULL with no literal DEFAULT — the writers
	// always stamp it (writeLog inserts date('Y-m-d H:i:s')).
	if strings.Contains(ddl, "created_at DATETIME NOT NULL DEFAULT") {
		t.Errorf("created_at must be DATETIME NOT NULL with no DEFAULT clause:\n%s", ddl)
	}
}
