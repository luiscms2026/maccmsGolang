package ext_search_cache

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger list validation (positive, unique,
// strictly ascending versions) and carries non-empty Up/Down (reversible).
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
		t.Fatal("Up is empty: the ext_search_cache table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationsRejectDuplicateAndOutOfOrder locks the list-level rejection
// guarantees against this slice specifically: a duplicate version and a
// non-ascending (out-of-order) list are rejected before any storage is
// touched.
func TestMigrationsRejectDuplicateAndOutOfOrder(t *testing.T) {
	ms := Migrations()

	// Duplicate version: append the same migration twice.
	dup := append([]versionledger.Migration{}, ms...)
	dup = append(dup, dup[0])
	if got := versionledger.Code(versionledger.Validate(dup)); got != versionledger.Code(versionledger.ErrDuplicateVersion) {
		t.Fatalf("Validate(duplicate) code = %q, want %q", got, versionledger.Code(versionledger.ErrDuplicateVersion))
	}

	// Out-of-order: [Version, Version-1] is not strictly ascending.
	oos := []versionledger.Migration{
		{Version: Version, Name: migrationName, Up: extSearchCacheUp, Down: extSearchCacheDown},
		{Version: Version - 1, Name: migrationName, Up: extSearchCacheUp, Down: extSearchCacheDown},
	}
	if got := versionledger.Code(versionledger.Validate(oos)); got != versionledger.Code(versionledger.ErrOutOfOrder) {
		t.Fatalf("Validate(out-of-order) code = %q, want %q", got, versionledger.Code(versionledger.ErrOutOfOrder))
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// ext_search_cache DDL against the ext_search_cache block of v11
// database/migrations/20260910000012_create_collect_tables.php:101-115:
// explicit CREATE TABLE (not AutoMigrate), the 10 columns with exact
// types/widths/defaults, the ascii/ascii_bin cache_key, the PK, the UNIQUE KEY
// uk_cache_key, KEY idx_query (prefix query_word(64)) / idx_expire, and the
// InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS ext_search_cache",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"cache_key CHAR(40) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT ''",
		"query_word VARCHAR(255) NOT NULL DEFAULT ''",
		"query_mid TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"provider_code VARCHAR(32) NOT NULL DEFAULT ''",
		"result_total INT UNSIGNED NOT NULL DEFAULT 0",
		"result_payload JSON NULL DEFAULT NULL",
		"expire_at DATETIME NULL DEFAULT NULL",
		"created_at DATETIME NULL DEFAULT NULL",
		"updated_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_cache_key (cache_key)",
		"KEY idx_query (query_word(64), query_mid)",
		"KEY idx_expire (expire_at)",
		"ENGINE=InnoDB",
		"utf8mb4",
		"utf8mb4_0900_ai_ci",
		"COMMENT='外部搜索缓存'",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("ext_search_cache DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS ext_search_cache") {
		t.Errorf("ext_search_cache Down missing DROP TABLE IF EXISTS ext_search_cache:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("ext_search_cache migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
	// deleted_at must not be present (v11 无软删除).
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("ext_search_cache must have no deleted_at (v11 无软删除):\n%s", ddl)
	}
	// No foreign keys (repository-wide style).
	if strings.Contains(ddl, "FOREIGN KEY") || strings.Contains(ddl, "REFERENCES") {
		t.Errorf("ext_search_cache must have no foreign keys:\n%s", ddl)
	}
}
