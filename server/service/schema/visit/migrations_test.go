package visit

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
		t.Fatal("Up is empty: the visit table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestVersionContinuationAfterWiredHead asserts the visit slice's continuation
// version is strictly greater than the already-wired business migration head
// (ai_response_feedback 20261016118102) and does NOT mirror the v11 file
// timestamp 20260910000008 (claimed by the namesake user table, a backward
// gap-fill that versionledger would reject). The exact number is provisional:
// wave-13 siblings may collide and the integrator renumbers.
func TestVersionContinuationAfterWiredHead(t *testing.T) {
	if Version <= 20261016118102 {
		t.Fatalf("Version %d must sort strictly after the wired head ai_response_feedback 20261016118102", Version)
	}
	if Version == 20260910000008 {
		t.Fatalf("Version must not mirror the v11 file timestamp 20260910000008 (claimed by the namesake user table)")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the visit
// DDL against v11 database/migrations/20260910000008_create_user_tables.php:165:
// explicit CREATE TABLE (not AutoMigrate), the PK id, every column, the two
// non-unique indexes, and the InnoDB/utf8mb4 engine/charset.
//
// The critical v11 structural facts locked here:
//   - id is BIGINT UNSIGNED AUTO_INCREMENT (v11 biginteger identity).
//   - user_id is INT UNSIGNED DEFAULT 0 (0=游客).
//   - ip VARCHAR(45) / referer VARCHAR(255) both NOT NULL DEFAULT 空串.
//   - referer is the v10 visit_ly column (列重命名).
//   - created_at DATETIME NULL.
//   - KEY idx_user (user_id), KEY idx_created (created_at).
//   - No UNIQUE key (append-only history), no deleted_at, no foreign key.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS visit",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"user_id INT UNSIGNED NOT NULL DEFAULT 0",
		"ip VARCHAR(45) NOT NULL DEFAULT ''",
		"referer VARCHAR(255) NOT NULL DEFAULT ''",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_user (user_id)",
		"KEY idx_created (created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("visit DDL missing %q:\n%s", want, ddl)
		}
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS visit") {
		t.Errorf("visit Down missing DROP TABLE IF EXISTS visit:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("visit migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// v11 fact: append-only history table — no UNIQUE key (same (user_id, ip,
	// day) may record multiple rows within the daily cap).
	if strings.Contains(ddl, "UNIQUE KEY") || strings.Contains(ddl, "UNIQUE INDEX") {
		t.Errorf("visit must not declare any unique key (v11 追加式历史表，无唯一键):\n%s", ddl)
	}

	// v11 fact: no soft delete (后台批量删除为物理 DELETE), no foreign key.
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("visit DDL must have no deleted_at (v11 无软删除):\n%s", ddl)
	}
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("visit DDL must declare no FOREIGN KEY (v11 不加外键):\n%s", ddl)
	}

	// id / user_id are v11 unsigned integers: an UNSIGNED omission drifts away
	// from v11 (`signed => false` on both).
	for _, bad := range []string{
		"id BIGINT NOT NULL",
		"user_id INT NOT NULL",
	} {
		if strings.Contains(ddl, bad) {
			t.Errorf("visit DDL must not declare %q (v11 columns are UNSIGNED):\n%s", bad, ddl)
		}
	}
}
