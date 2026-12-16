package adminbootstrap

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsWellFormed verifies the registration entry returns exactly two
// migrations in ascending version order that pass the versionledger's list
// validation, each with non-empty Up/Down.
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 2 {
		t.Fatalf("len(Migrations()) = %d, want 2", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	if ms[0].Version != Version {
		t.Fatalf("ms[0].Version = %d, want %d", ms[0].Version, Version)
	}
	if ms[1].Version != VersionUsernameUK {
		t.Fatalf("ms[1].Version = %d, want %d", ms[1].Version, VersionUsernameUK)
	}
	for i, m := range ms {
		if m.Name == "" {
			t.Fatalf("ms[%d] name is empty", i)
		}
		if len(m.Up) == 0 {
			t.Fatalf("ms[%d] Up is empty", i)
		}
		if len(m.Down) == 0 {
			t.Fatalf("ms[%d] Down is empty: RollbackLast would report ErrNotReversible", i)
		}
	}
}

// TestAdminAuditDDLMatchesV11Shape asserts the structural fidelity of the
// admin_audit DDL against v11 database/migrations/
// 20260921000101_create_admin_audit_table.php: explicit CREATE TABLE (not
// AutoMigrate), PK id, the idx_created_at / idx_admin_id indexes, the audit
// columns, and the InnoDB/utf8mb4 engine/charset.
func TestAdminAuditDDLMatchesV11Shape(t *testing.T) {
	ddl := strings.Join(Migrations()[0].Up, "\n")
	down := strings.Join(Migrations()[0].Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS admin_audit",
		"PRIMARY KEY (id)",
		"KEY idx_created_at (created_at)",
		"KEY idx_admin_id (admin_id)",
		"admin_id INT UNSIGNED NOT NULL DEFAULT 0",
		"admin_username VARCHAR(60) NOT NULL DEFAULT ''",
		"action VARCHAR(100) NOT NULL DEFAULT ''",
		"target_resource VARCHAR(60) NULL",
		"request_summary JSON NULL",
		"success TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"error_code VARCHAR(60) NULL",
		"ip_truncated VARCHAR(45) NOT NULL DEFAULT ''",
		"ua_category VARCHAR(20) NOT NULL DEFAULT 'unknown'",
		"created_at DATETIME(3) NOT NULL",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("admin_audit DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS admin_audit") {
		t.Errorf("admin_audit Down missing DROP TABLE IF EXISTS admin_audit:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("admin_audit migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}

// TestUsernameUKDDLIsGuarded asserts the username UNIQUE KEY migration adds
// uk_sys_users_username on sys_users.username via an idempotent, guarded ALTER
// (information_schema check + prepared statement) and is reversible.
func TestUsernameUKDDLIsGuarded(t *testing.T) {
	up := strings.Join(Migrations()[1].Up, "\n")
	down := strings.Join(Migrations()[1].Down, "\n")

	for _, want := range []string{
		"information_schema.STATISTICS",
		"index_name = 'uk_sys_users_username'",
		"ADD UNIQUE KEY uk_sys_users_username (username)",
		"PREPARE",
		"EXECUTE",
	} {
		if !strings.Contains(up, want) {
			t.Errorf("username UK Up missing %q:\n%s", want, up)
		}
	}
	if !strings.Contains(down, "DROP INDEX uk_sys_users_username") {
		t.Errorf("username UK Down missing DROP INDEX uk_sys_users_username:\n%s", down)
	}
}
