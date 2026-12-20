package statsession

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
	if m.Name == "" {
		t.Fatal("migration name is empty")
	}
	if len(m.Up) == 0 {
		t.Fatal("Up is empty: the stat_session table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// stat_session DDL against v11 database/migrations/20260920000501_create_stat_session_table.php
// plus the merged ALTERs (region_code 20261007033401, v10 fields 20261010093401,
// covering index 20261108182401): explicit CREATE TABLE (not AutoMigrate), the
// PK, all 18 data columns in final v11 column order, the UNIQUE uk_session_id,
// and the six secondary indexes (idx_started_at already widened to the covering
// index). is_bounce is asserted as the v11 Phinx `boolean` + `signed => false`
// shape — tinyint(1) unsigned — NOT a plain tinyint unsigned.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS stat_session",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"session_id VARCHAR(32) NOT NULL",
		"first_source VARCHAR(100) NOT NULL DEFAULT ''",
		"device_category VARCHAR(20) NOT NULL DEFAULT 'unknown'",
		"ip_truncated VARCHAR(45) NOT NULL DEFAULT ''",
		"region_code VARCHAR(8) NOT NULL DEFAULT ''",
		"started_at DATETIME NOT NULL",
		"ended_at DATETIME NOT NULL",
		"visitor_id VARCHAR(64) NOT NULL DEFAULT ''",
		"user_id INT UNSIGNED NOT NULL DEFAULT 0",
		"device_type VARCHAR(16) NOT NULL DEFAULT ''",
		"os VARCHAR(32) NOT NULL DEFAULT ''",
		"browser VARCHAR(32) NOT NULL DEFAULT ''",
		"app_version VARCHAR(32) NOT NULL DEFAULT ''",
		"entry_path VARCHAR(512) NOT NULL DEFAULT ''",
		"exit_path VARCHAR(512) NOT NULL DEFAULT ''",
		"page_count SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"duration_sec INT UNSIGNED NOT NULL DEFAULT 0",
		"is_bounce TINYINT(1) UNSIGNED NOT NULL DEFAULT 0",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_session_id (session_id)",
		"KEY idx_started_at (started_at, duration_sec, is_bounce)",
		"KEY idx_ended_at (ended_at)",
		"KEY idx_user (user_id)",
		"KEY idx_visitor (visitor_id)",
		"KEY idx_device_started (device_type, started_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("stat_session DDL missing %q:\n%s", want, ddl)
		}
	}

	// region_code is merged right after ip_truncated (v11 `after ip_truncated`),
	// and the v10 columns come after ended_at, so the final column order matches
	// the final v11 table shape.
	if strings.Index(ddl, "\n  ip_truncated ") > strings.Index(ddl, "\n  region_code ") {
		t.Errorf("region_code must come after ip_truncated:\n%s", ddl)
	}
	if strings.Index(ddl, "\n  ended_at ") > strings.Index(ddl, "\n  visitor_id ") {
		t.Errorf("v10 columns must come after ended_at:\n%s", ddl)
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS stat_session") {
		t.Errorf("stat_session Down missing DROP TABLE IF EXISTS stat_session:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("stat_session migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// is_bounce must be tinyint(1) unsigned (v11 Phinx `boolean` + signed=false);
	// a bare `TINYINT UNSIGNED` (no (1)) would drift away from the v11 shape.
	if strings.Contains(ddl, "is_bounce TINYINT UNSIGNED") {
		t.Errorf("stat_session is_bounce must be TINYINT(1) UNSIGNED (v11 boolean), not bare TINYINT UNSIGNED:\n%s", ddl)
	}
	if strings.Contains(ddl, "is_bounce TINYINT(1) NOT NULL") && !strings.Contains(ddl, "is_bounce TINYINT(1) UNSIGNED") {
		t.Errorf("stat_session is_bounce must be UNSIGNED (v11 boolean signed=false):\n%s", ddl)
	}

	// The covering index must already be merged: idx_started_at must NOT be the
	// pre-#1824 single-column shape.
	if strings.Contains(ddl, "KEY idx_started_at (started_at)\n") {
		t.Errorf("stat_session idx_started_at must be the covering index (started_at, duration_sec, is_bounce), not the pre-ALTER single column:\n%s", ddl)
	}
}
