package db_backup_task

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
		t.Fatal("Up is empty: the db_backup_task table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationVersionSortsAfterWiredHead locks the ordering contract: the
// continuation version must sort strictly after the already-wired
// businessMigrations head (update 20260925000104) so that a forward
// concatenation is ascending, while a list that places the slice below that
// head is out-of-order at the list level.
func TestMigrationVersionSortsAfterWiredHead(t *testing.T) {
	if Version <= 20260925000104 {
		t.Fatalf("Version = %d must sort strictly after the wired head update 20260925000104", Version)
	}

	ms := Migrations()
	ooo := append([]versionledger.Migration{}, ms...)
	ooo = append(ooo, versionledger.Migration{
		Version: 20260925000104, // the wired head: below this slice's Version
		Name:    "out-of-order",
		Up:      []string{`CREATE TABLE IF NOT EXISTS ooo_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS ooo_probe`},
	})
	if got := versionledger.Code(versionledger.Validate(ooo)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}

	dup := append([]versionledger.Migration{}, ms...)
	dup = append(dup, versionledger.Migration{
		Version: ms[0].Version, // duplicate of the slice's own version
		Name:    "dup",
		Up:      []string{`CREATE TABLE IF NOT EXISTS dup_probe (id INTEGER PRIMARY KEY)`},
		Down:    []string{`DROP TABLE IF EXISTS dup_probe`},
	})
	if got := versionledger.Code(versionledger.Validate(dup)); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
		t.Fatalf("Validate(duplicate) code = %q, want %q", got, versionledger.Code(versionledger.ErrDuplicateVersion))
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// db_backup_task DDL against v11 database/migrations/20260918001201_create_db_backup_task_table.php
// plus the merged volumes (20261008160301) and tables (20261010083501) ALTERs:
// explicit CREATE TABLE (not AutoMigrate), all 17 columns with exact types/
// widths/defaults, the PK, the two non-unique indexes, and the
// InnoDB/utf8mb4 engine/charset. It also asserts the D16 constraints v11
// documents: no foreign key (不加外键) and no soft-delete column (D16 任务表
// 硬删除).
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS db_backup_task",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"type TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"tables TEXT NULL DEFAULT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"source_backup_id BIGINT UNSIGNED NULL DEFAULT NULL",
		"pre_backup_id BIGINT UNSIGNED NULL DEFAULT NULL",
		"object_key VARCHAR(255) NULL DEFAULT NULL",
		"volumes INT UNSIGNED NOT NULL DEFAULT 1",
		"size_bytes BIGINT UNSIGNED NULL DEFAULT NULL",
		"checksum VARCHAR(64) NULL DEFAULT NULL",
		"table_count INT UNSIGNED NULL DEFAULT NULL",
		"row_count BIGINT UNSIGNED NULL DEFAULT NULL",
		"error_message TEXT NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"started_at DATETIME NULL DEFAULT NULL",
		"finished_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"KEY idx_status (status)",
		"KEY idx_type_created (type, created_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("db_backup_task DDL missing %q:\n%s", want, ddl)
		}
	}

	// The merged ALTER columns must sit in their v11 AFTER positions: tables
	// directly after type, volumes directly after object_key.
	if strings.Index(ddl, "\n  type ") > strings.Index(ddl, "\n  tables ") {
		t.Errorf("tables must come after type (v11 `after type`):\n%s", ddl)
	}
	if strings.Index(ddl, "\n  object_key ") > strings.Index(ddl, "\n  volumes ") {
		t.Errorf("volumes must come after object_key (v11 `after object_key`):\n%s", ddl)
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS db_backup_task") {
		t.Errorf("db_backup_task Down missing DROP TABLE IF EXISTS db_backup_task:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("db_backup_task migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// v11 明示不加外键：DDL 不得出现 FOREIGN KEY。
	if strings.Contains(ddl, "FOREIGN KEY") {
		t.Errorf("db_backup_task DDL must not declare a foreign key (v11 不加外键):\n%s", ddl)
	}
	// D16 任务/台账表无软删除列（删除即物理删除）。
	if strings.Contains(ddl, "deleted_at") || strings.Contains(ddl, "recycled_at") {
		t.Errorf("db_backup_task DDL must not carry a soft-delete column (16-jobs.md 事务边界):\n%s", ddl)
	}
}
