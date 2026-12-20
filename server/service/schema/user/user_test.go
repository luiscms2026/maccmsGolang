package user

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
		t.Fatal("Up is empty: the user table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the user
// DDL against the user block of v11
// database/migrations/20260910000008_create_user_tables.php (with the
// 20260917000003 follow_count/fans_count/pm_allow_stranger and 20260917000005
// mail_notify_pref ALTERs merged): explicit CREATE TABLE (not AutoMigrate), the
// 40 columns with exact types/widths/defaults, the PK, the UNIQUE KEY uk_name,
// the six ordinary KEYs, and the InnoDB/utf8mb4 engine/charset. It also asserts
// the v11 negative facts: no deleted_at (物理删除), no unique key on invite_code
// (v10 存量大量为空).
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS user",
		"id INT UNSIGNED NOT NULL AUTO_INCREMENT",
		"name VARCHAR(30) NOT NULL DEFAULT ''",
		"password VARCHAR(255) NOT NULL DEFAULT ''",
		"nick_name VARCHAR(30) NOT NULL DEFAULT ''",
		"qq VARCHAR(16) NOT NULL DEFAULT ''",
		"email VARCHAR(120) NOT NULL DEFAULT ''",
		"phone VARCHAR(20) NOT NULL DEFAULT ''",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"portrait VARCHAR(255) NOT NULL DEFAULT ''",
		"portrait_thumb VARCHAR(255) NOT NULL DEFAULT ''",
		"openid_qq VARCHAR(64) NOT NULL DEFAULT ''",
		"openid_weixin VARCHAR(64) NOT NULL DEFAULT ''",
		"question VARCHAR(255) NOT NULL DEFAULT ''",
		"answer VARCHAR(255) NOT NULL DEFAULT ''",
		"lang VARCHAR(12) NOT NULL DEFAULT ''",
		"points INT UNSIGNED NOT NULL DEFAULT 0",
		"points_froze INT UNSIGNED NOT NULL DEFAULT 0",
		"down_quota INT UNSIGNED NOT NULL DEFAULT 0",
		"extend SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"random VARCHAR(32) NOT NULL DEFAULT ''",
		"vip_end_at DATETIME NULL DEFAULT NULL",
		"pid INT UNSIGNED NOT NULL DEFAULT 0",
		"pid_2 INT UNSIGNED NOT NULL DEFAULT 0",
		"pid_3 INT UNSIGNED NOT NULL DEFAULT 0",
		"invite_code VARCHAR(20) NOT NULL DEFAULT ''",
		"invite_count INT UNSIGNED NOT NULL DEFAULT 0",
		"invite_reward_at DATETIME NULL DEFAULT NULL",
		"invite_reward_level INT UNSIGNED NOT NULL DEFAULT 0",
		"reg_ip VARCHAR(45) NOT NULL DEFAULT ''",
		"login_ip VARCHAR(45) NOT NULL DEFAULT ''",
		"last_login_ip VARCHAR(45) NOT NULL DEFAULT ''",
		"login_count INT UNSIGNED NOT NULL DEFAULT 0",
		"login_at DATETIME NULL DEFAULT NULL",
		"last_login_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"follow_count INT UNSIGNED NOT NULL DEFAULT 0",
		"fans_count INT UNSIGNED NOT NULL DEFAULT 0",
		"pm_allow_stranger TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"mail_notify_pref JSON NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_name (name)",
		"KEY idx_invite_code (invite_code)",
		"KEY idx_email (email)",
		"KEY idx_phone (phone)",
		"KEY idx_created (created_at)",
		"KEY idx_pid (pid)",
		"KEY idx_vip_end (vip_end_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("user DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS user") {
		t.Errorf("user Down missing DROP TABLE IF EXISTS user:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("user migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 事实：无软删除，后台删除为物理删除。
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("user DDL must not declare deleted_at (v11 物理删除):\n%s", ddl)
	}
	// v11 事实：invite_code 不加唯一约束（v10 存量大量为空，新账号由应用层保证唯一）。
	if strings.Contains(ddl, "UNIQUE KEY uk_invite_code") || strings.Contains(ddl, "UNIQUE KEY idx_invite_code") {
		t.Errorf("user DDL must not declare a unique key on invite_code:\n%s", ddl)
	}
}
