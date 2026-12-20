package stat_flow_day

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger's list validation (positive, unique,
// strictly ascending versions) and carries non-empty Up/Down. It also locks
// the version to 20261110183802 (base 20261110183801 + 1, the second table of
// the shared v11 migration) so the integrator's serial wiring cannot silently
// collide with the sibling stat_path_day slice.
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
	if m.Version != 20261110183802 {
		t.Fatalf("Version = %d, want 20261110183802 (base 20261110183801 + 1 for the second table)", m.Version)
	}
	if m.Name == "" {
		t.Fatal("migration name is empty")
	}
	if len(m.Up) == 0 {
		t.Fatal("Up is empty: the stat_flow_day table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// stat_flow_day DDL against v11 database/migrations/20261110183801_add_stat_behavior_day_tables.php
// stat_flow_day block (line 62): explicit CREATE TABLE (not AutoMigrate), the
// PK, all columns (with prev_path=512 / route=255 widths, flow_cnt unsigned,
// the three NOT NULL datetimes), the single non-unique idx_bucket_date index,
// and the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS stat_flow_day",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"bucket_date DATE NOT NULL",
		"prev_path VARCHAR(512) NOT NULL DEFAULT ''",
		"route VARCHAR(255) NOT NULL DEFAULT ''",
		"flow_cnt INT UNSIGNED NOT NULL DEFAULT 0",
		"computed_at DATETIME NOT NULL",
		"created_at DATETIME NOT NULL",
		"updated_at DATETIME NOT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_bucket_date (bucket_date)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("stat_flow_day DDL missing %q:\n%s", want, ddl)
		}
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS stat_flow_day") {
		t.Errorf("stat_flow_day Down missing DROP TABLE IF EXISTS stat_flow_day:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("stat_flow_day migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// stat_flow_day is an aggregation table: v11 declares NO unique key (only
	// the non-unique idx_bucket_date). A UNIQUE KEY would drift away from v11.
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("stat_flow_day DDL must not declare a UNIQUE KEY (v11 has none):\n%s", ddl)
	}

	// flow_cnt is Phinx `integer` with `signed => false` → INT UNSIGNED. A
	// signed INT would drift away from v11.
	if strings.Contains(ddl, "flow_cnt INT NOT NULL") {
		t.Errorf("stat_flow_day.flow_cnt must be INT UNSIGNED (v11 signed => false):\n%s", ddl)
	}

	// prev_path must NOT be narrowed to 255: v11 declares limit 512 (stat_pv
	// prev_path is also 512).
	for _, bad := range []string{
		"prev_path VARCHAR(255)",
		"route VARCHAR(512)",
	} {
		if strings.Contains(ddl, bad) {
			t.Errorf("stat_flow_day DDL must not declare %q (prev_path=512, route=255 in v11):\n%s", bad, ddl)
		}
	}
}
