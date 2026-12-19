package arti18n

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
		t.Fatal("Up is empty: the art_i18n table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// art_i18n DDL against v11 database/migrations/20260910000005_create_art_tables.php
// (art_i18n block): explicit CREATE TABLE (not AutoMigrate), the composite
// PRIMARY KEY (art_id, lang), the KEY idx_lang_name, every base column, and the
// InnoDB/utf8mb4 engine/charset.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS art_i18n",
		"art_id INT UNSIGNED NOT NULL",
		"lang VARCHAR(12) NOT NULL",
		"name VARCHAR(255) NOT NULL DEFAULT ''",
		"sub VARCHAR(255) NOT NULL DEFAULT ''",
		"blurb VARCHAR(255) NOT NULL DEFAULT ''",
		"remarks VARCHAR(100) NOT NULL DEFAULT ''",
		"content MEDIUMTEXT NULL DEFAULT NULL",
		"status TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"source VARCHAR(10) NOT NULL DEFAULT 'manual'",
		"updated_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (art_id, lang)",
		"KEY idx_lang_name (lang, name(64))",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("art_i18n DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(down, "DROP TABLE IF EXISTS art_i18n") {
		t.Errorf("art_i18n Down missing DROP TABLE IF EXISTS art_i18n:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("art_i18n migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}
}

// TestMigrationDoesNotMergeUnconsumedAlterColumns locks the "需核增量" decision
// documented in the package: the later v11 ALTERs 20261010110001 (issue #742:
// tag/class) and 20261010130001 (issue #792: title/note) are NOT merged into
// the create statement because they are not in domains/03-catalog.md §B and have
// no Go consumer yet (mirroring the vod package's vod_i18n treatment). The
// create statement must therefore not declare those four columns; a future Go
// consumer landing on them must add a NEW strictly-ascending version, never edit
// this migration (改结构请新增 migration).
func TestMigrationDoesNotMergeUnconsumedAlterColumns(t *testing.T) {
	ddl := strings.Join(Migrations()[0].Up, "\n")
	for _, absent := range []string{"tag ", "class ", "title ", "note "} {
		// Match only column declarations (a leading newline + two-space indent
		// + name + space), not the words appearing inside comments or comments
		// of other columns. The package comment for content/title/note already
		// mentions them, so the assertion targets the DDL column list only.
		if strings.Contains(ddl, "\n  "+absent) {
			t.Errorf("art_i18n DDL unexpectedly declares unconsumed column %q:\n%s", strings.TrimSpace(absent), ddl)
		}
	}
}
