package accesslog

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
		t.Fatal("Up is empty: the access_log table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// access_log DDL against v11 database/migrations/20260921000501_create_access_log_table.php
// plus the merged 20261026150101 admin_authenticated ALTER: explicit CREATE
// TABLE (not AutoMigrate), the PK, all columns, the three non-unique indexes,
// and the InnoDB/utf8mb4 engine/charset.
//
// The boolean columns are asserted as the v11 Phinx `boolean` shape — signed
// tinyint(1) — NOT tinyint unsigned (the P1 fixed by this revision).
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS access_log",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"method VARCHAR(10) NOT NULL",
		"path VARCHAR(255) NOT NULL",
		"status_code SMALLINT UNSIGNED NOT NULL",
		"ip VARCHAR(45) NOT NULL",
		"is_admin TINYINT(1) NOT NULL DEFAULT 0",
		"admin_authenticated TINYINT(1) NOT NULL DEFAULT 0",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_created_at (created_at)",
		"KEY idx_is_admin_created_at (is_admin, created_at)",
		"KEY idx_status_code_created_at (status_code, created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("access_log DDL missing %q:\n%s", want, ddl)
		}
	}

	// admin_authenticated is merged right after is_admin (v11 `after is_admin`),
	// so the final column order matches the final v11 table shape.
	if strings.Index(ddl, "\n  is_admin ") > strings.Index(ddl, "\n  admin_authenticated ") {
		t.Errorf("admin_authenticated must come after is_admin:\n%s", ddl)
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS access_log") {
		t.Errorf("access_log Down missing DROP TABLE IF EXISTS access_log:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("access_log migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// access_log is append-only: it must carry no UNIQUE KEY (v11 declares none).
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("access_log DDL must not declare a UNIQUE KEY (append-only log):\n%s", ddl)
	}

	// The boolean columns must be signed tinyint(1): a UNSIGNED declaration on
	// either would drift away from the v11 Phinx `boolean` shape.
	for _, bad := range []string{
		"is_admin TINYINT UNSIGNED",
		"admin_authenticated TINYINT UNSIGNED",
	} {
		if strings.Contains(ddl, bad) {
			t.Errorf("access_log DDL must not declare %q (v11 boolean is signed tinyint(1)):\n%s", bad, ddl)
		}
	}
}
