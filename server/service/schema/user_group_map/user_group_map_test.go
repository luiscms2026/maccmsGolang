package user_group_map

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
		t.Fatal("Up is empty: the user_group_map table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// user_group_map DDL against the user_group_map block of v11
// database/migrations/20260910000008_create_user_tables.php (line 80): explicit
// CREATE TABLE (not AutoMigrate), the three columns with exact types/defaults,
// the composite PRIMARY KEY (user_id, group_id), the single non-unique KEY
// idx_group (group_id), and the InnoDB/utf8mb4 engine/charset. It also asserts
// the v11 negative facts: no surrogate auto-increment id, no UNIQUE KEY, no
// foreign key, no deleted_at soft-delete column.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS user_group_map",
		"user_id INT UNSIGNED NOT NULL",
		"group_id SMALLINT UNSIGNED NOT NULL",
		"sort SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"PRIMARY KEY (user_id, group_id)",
		"KEY idx_group (group_id)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("user_group_map DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS user_group_map") {
		t.Errorf("user_group_map Down missing DROP TABLE IF EXISTS user_group_map:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("user_group_map migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 事实：无代理键自增 id（复合主键 user_id+group_id 取代 v10 代理键）。
	if strings.Contains(ddl, "AUTO_INCREMENT") {
		t.Errorf("user_group_map DDL must not declare AUTO_INCREMENT (composite PK, no surrogate id):\n%s", ddl)
	}
	// v11 事实：无独立 UNIQUE KEY（复合主键是唯一约束），无外键，无软删列。
	if strings.Contains(ddl, "UNIQUE KEY") {
		t.Errorf("user_group_map DDL must not declare a separate UNIQUE KEY (the composite PK is the only unique constraint):\n%s", ddl)
	}
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("user_group_map DDL must not declare foreign keys:\n%s", ddl)
	}
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("user_group_map DDL must not declare deleted_at (no soft delete):\n%s", ddl)
	}
}
