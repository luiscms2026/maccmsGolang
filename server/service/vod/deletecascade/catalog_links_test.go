package deletecascade

import (
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestTagClassMigrationsWellFormed verifies the D03 content_tag/content_class
// migration slice is a single, valid, reversible versionledger entry with the
// v11 taxonomy version number and non-empty Up/Down statements, so the
// integrator can concatenate it without violating the strict ascending order or
// the reversibility contract.
func TestTagClassMigrationsWellFormed(t *testing.T) {
	ms := TagClassMigrations()
	if len(ms) != 1 {
		t.Fatalf("len(TagClassMigrations()) = %d, want 1", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(TagClassMigrations()) = %v, want nil", err)
	}
	if ms[0].Version != TagClassTablesVersion {
		t.Fatalf("Version = %d, want %d", ms[0].Version, TagClassTablesVersion)
	}
	if ms[0].Name == "" {
		t.Fatal("migration name is empty")
	}
	if len(ms[0].Up) != 2 {
		t.Fatalf("len(Up) = %d, want 2 (content_tag + content_class)", len(ms[0].Up))
	}
	if len(ms[0].Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible")
	}
}
