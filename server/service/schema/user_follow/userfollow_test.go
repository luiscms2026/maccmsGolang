package userfollow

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
		t.Fatal("Up is empty: the user_follow table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// user_follow DDL against the user_follow block of v11
// database/migrations/20260910000008_create_user_tables.php:142-150: explicit
// CREATE TABLE (not AutoMigrate), the composite primary key (user_id,
// follow_uid), the five columns with exact unsigned types/defaults, the two
// non-unique indexes, and the InnoDB/utf8mb4 engine/charset. There are no later
// v11 ALTERs on user_follow, so the single CREATE is the final shape.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS user_follow",
		"user_id INT UNSIGNED NOT NULL",
		"follow_uid INT UNSIGNED NOT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"mutual TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (user_id, follow_uid)",
		"KEY idx_follow_uid (follow_uid, status)",
		"KEY idx_created (created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("user_follow DDL missing %q:\n%s", want, ddl)
		}
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS user_follow") {
		t.Errorf("user_follow Down missing DROP TABLE IF EXISTS user_follow:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("user_follow migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// The v10 proxy key follow_id must be gone: no surrogate id column, and the
	// composite pair is the only uniqueness. There must be no standalone
	// AUTO_INCREMENT id and no UNIQUE KEY declaration (the PK is the uniqueness).
	if strings.Contains(ddl, "AUTO_INCREMENT") {
		t.Errorf("user_follow DDL must not declare an AUTO_INCREMENT surrogate id (v10 follow_id dropped):\n%s", ddl)
	}
	if strings.Contains(ddl, "UNIQUE") {
		t.Errorf("user_follow DDL must not declare a UNIQUE KEY (the composite PRIMARY KEY is the only uniqueness):\n%s", ddl)
	}

	// Column order must follow v11 (user_id, follow_uid, status, mutual,
	// created_at), so the GORM scan/write shape in social/follow/store.go binds
	// in the same order.
	if strings.Index(ddl, "\n  user_id ") > strings.Index(ddl, "\n  follow_uid ") ||
		strings.Index(ddl, "\n  follow_uid ") > strings.Index(ddl, "\n  status ") ||
		strings.Index(ddl, "\n  status ") > strings.Index(ddl, "\n  mutual ") ||
		strings.Index(ddl, "\n  mutual ") > strings.Index(ddl, "\n  created_at ") {
		t.Errorf("user_follow column order must be user_id, follow_uid, status, mutual, created_at:\n%s", ddl)
	}
}
