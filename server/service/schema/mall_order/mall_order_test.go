package mall_order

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
		t.Fatal("Up is empty: the mall_order table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// mall_order DDL against the v11 table (database/migrations/20260910000009_
// create_points_trade_tables.php:215): explicit CREATE TABLE (not AutoMigrate),
// the 13 columns with exact types/widths/defaults (bigint id, int unsigned
// user_id/goods_id/points/quantity, tinyint unsigned status, json snapshot/
// delivery), the PK, the three non-unique indexes idx_user_time / idx_goods /
// idx_status_time, the absence of any UNIQUE KEY and soft-delete column, and
// the InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS mall_order",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"user_id INT UNSIGNED NOT NULL DEFAULT 0",
		"goods_id INT UNSIGNED NOT NULL DEFAULT 0",
		"goods_name VARCHAR(100) NOT NULL DEFAULT ''",
		"goods_type VARCHAR(20) NOT NULL DEFAULT ''",
		"points INT UNSIGNED NOT NULL DEFAULT 0",
		"quantity INT UNSIGNED NOT NULL DEFAULT 1",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"snapshot JSON NULL DEFAULT NULL",
		"delivery JSON NULL DEFAULT NULL",
		"remarks VARCHAR(255) NOT NULL DEFAULT ''",
		"completed_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_user_time (user_id, created_at)",
		"KEY idx_goods (goods_id)",
		"KEY idx_status_time (status, created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("mall_order DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS mall_order") {
		t.Errorf("mall_order Down missing DROP TABLE IF EXISTS mall_order:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("mall_order migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// Negative (反例): v11 mall_order has NO business unique key and NO
	// soft-delete column — a UNIQUE KEY or deleted_at would contradict
	// domains/09-trade.md §B and silently block the status=2 failure-order row
	// or the physical-delete semantics.
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("mall_order DDL must not declare a UNIQUE key (v11 无业务 UK):\n%s", ddl)
	}
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("mall_order DDL must not declare deleted_at (hard delete):\n%s", ddl)
	}
}
