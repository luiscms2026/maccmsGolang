package user_profile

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
		t.Fatal("Up is empty: the user_profile table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// user_profile DDL against v11
// database/migrations/20260910000008_create_user_tables.php:87-99: explicit
// CREATE TABLE (not AutoMigrate), the PK user_id, every column, the single
// non-unique index idx_activity, and the InnoDB/utf8mb4 engine/charset.
//
// The critical v11 structural facts locked here:
//   - user_id is the PRIMARY KEY with NO AUTO_INCREMENT (v10 surrogate key
//     dropped, one-to-one with user.id).
//   - activity_level is a SIGNED tinyint (v11 `tinyinteger` without
//     `signed => false`) — it must NOT be declared UNSIGNED.
//   - watch_cnt_window is INT UNSIGNED (v11 `integer signed => false`).
//   - avg_completion_rate is DECIMAL(5,4); pay_amount_window DECIMAL(10,2).
//   - prefer_types / prefer_tags are JSON NULL; last_active_at/created_at/
//     updated_at DATETIME NULL; calc_date DATE NULL.
//   - No UNIQUE KEY beyond the primary key; no foreign key; no deleted_at.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS user_profile",
		"user_id INT UNSIGNED NOT NULL COMMENT",
		"prefer_types JSON NULL DEFAULT NULL",
		"prefer_tags JSON NULL DEFAULT NULL",
		"avg_completion_rate DECIMAL(5,4) NOT NULL DEFAULT 0.0000",
		"watch_cnt_window INT UNSIGNED NOT NULL DEFAULT 0",
		"pay_amount_window DECIMAL(10,2) NOT NULL DEFAULT 0.00",
		"activity_level TINYINT NOT NULL DEFAULT 0",
		"last_active_at DATETIME NULL DEFAULT NULL",
		"calc_date DATE NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (user_id)",
		"KEY idx_activity (activity_level)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("user_profile DDL missing %q:\n%s", want, ddl)
		}
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS user_profile") {
		t.Errorf("user_profile Down missing DROP TABLE IF EXISTS user_profile:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("user_profile migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// user_id is the PK with no surrogate key: it must NOT be AUTO_INCREMENT
	// (v10 代理键取消).
	if strings.Contains(ddl, "user_id INT UNSIGNED NOT NULL AUTO_INCREMENT") {
		t.Errorf("user_profile.user_id must have no AUTO_INCREMENT (v10 surrogate key dropped):\n%s", ddl)
	}
	if strings.Contains(ddl, "AUTO_INCREMENT") {
		t.Errorf("user_profile must declare no AUTO_INCREMENT column at all:\n%s", ddl)
	}

	// activity_level must be a SIGNED tinyint (v11 `tinyinteger` without
	// `signed => false`): declaring it UNSIGNED would drift away from v11.
	if strings.Contains(ddl, "activity_level TINYINT UNSIGNED") {
		t.Errorf("user_profile.activity_level must be signed tinyint (v11 tinyinteger), not UNSIGNED:\n%s", ddl)
	}
	// The unsigned count column must stay unsigned (v11 `integer signed => false`).
	if strings.Contains(ddl, "watch_cnt_window INT NOT NULL") && !strings.Contains(ddl, "watch_cnt_window INT UNSIGNED") {
		t.Errorf("user_profile.watch_cnt_window must be INT UNSIGNED (v11 integer signed => false):\n%s", ddl)
	}

	// No UNIQUE KEY beyond the primary key, no deleted_at, no foreign key.
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("user_profile DDL must declare no UNIQUE KEY (only PK user_id):\n%s", ddl)
	}
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("user_profile DDL must have no deleted_at (v11 无软删除):\n%s", ddl)
	}
	if strings.Contains(ddl, "FOREIGN KEY") {
		t.Errorf("user_profile DDL must declare no FOREIGN KEY (v11 不加外键):\n%s", ddl)
	}
}
