package sign

import (
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsWellFormed verifies the three D18 sign migrations are in
// ascending version order, pass the versionledger list validation, and each has
// non-empty Up/Down.
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 3 {
		t.Fatalf("len(Migrations()) = %d, want 3", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	for i, m := range ms {
		if m.Name == "" || len(m.Up) == 0 || len(m.Down) == 0 {
			t.Fatalf("ms[%d] malformed: name=%q up=%d down=%d", i, m.Name, len(m.Up), len(m.Down))
		}
	}
}
