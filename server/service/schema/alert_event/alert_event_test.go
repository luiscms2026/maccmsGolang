package alert_event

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
		t.Fatal("Up is empty: the alert_event table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11FinalShape asserts the structural fidelity of the
// alert_event DDL against the v11 net shape
// (20260921000302_create_alert_event_table.php + 20261010074701_alert_rule_event_v10.php
// upEvent merged): explicit CREATE TABLE (not AutoMigrate), the 17 final
// columns with exact types/widths/defaults, the PK, the three non-unique
// indexes, and the InnoDB/utf8mb4 engine/charset. It also asserts the v10
// ALTER's removed columns (comparator/channel/notify_ok/notify_reason) are
// absent — they must not reappear in the final DDL.
func TestMigrationDDLMatchesV11FinalShape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS alert_event",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"alert_rule_id BIGINT UNSIGNED NOT NULL",
		"rule_name VARCHAR(100) NOT NULL DEFAULT ''",
		"metric VARCHAR(64) NOT NULL DEFAULT ''",
		"severity INT UNSIGNED NOT NULL DEFAULT 2",
		"status VARCHAR(16) NOT NULL DEFAULT 'triggered'",
		"value DECIMAL(18,4) NOT NULL DEFAULT 0.0000",
		"baseline DECIMAL(18,4) NOT NULL DEFAULT 0.0000",
		"threshold DECIMAL(18,4) NOT NULL DEFAULT 0.0000",
		"summary VARCHAR(500) NOT NULL DEFAULT ''",
		"start_ts INT UNSIGNED NOT NULL DEFAULT 0",
		"last_ts INT UNSIGNED NOT NULL DEFAULT 0",
		"end_ts INT UNSIGNED NOT NULL DEFAULT 0",
		"notify_ts INT UNSIGNED NOT NULL DEFAULT 0",
		"notify_cnt INT UNSIGNED NOT NULL DEFAULT 0",
		"notify_result VARCHAR(500) NOT NULL DEFAULT ''",
		"created_at DATETIME NOT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_alert_event_rule_created (alert_rule_id, created_at)",
		"KEY idx_alert_event_rule_end (alert_rule_id, end_ts)",
		"KEY idx_alert_event_status_start (status, start_ts)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("alert_event DDL missing %q:\n%s", want, ddl)
		}
	}

	// The v10 ALTER dropped these columns from the v11 create migration; the
	// merged final DDL must not reintroduce them.
	for _, removed := range []string{
		"comparator",
		"channel",
		"notify_ok",
		"notify_reason",
	} {
		if strings.Contains(ddl, removed) {
			t.Errorf("alert_event DDL must not contain the v10-removed column %q:\n%s", removed, ddl)
		}
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS alert_event") {
		t.Errorf("alert_event Down missing DROP TABLE IF EXISTS alert_event:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("alert_event migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}
