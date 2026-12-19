package update

import (
	"context"
	"testing"
)

// TestSetPolicyUpsertsMissingRow verifies the P1 fix: SetPolicy on an empty
// update_site_state table must create both channel rows and persist the value,
// not silently no-op (v11 UpdateStateService::save first calls get() which
// INSERT IGNOREs the row). Removing the ensureStateRow call from SaveState must
// make this test fail.
func TestSetPolicyUpsertsMissingRow(t *testing.T) {
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)

	if err := state.SetPolicy(context.Background(), false, "test-admin"); err != nil {
		t.Fatalf("SetPolicy on empty table: %v", err)
	}
	for _, ch := range []string{channelStable, channelSecurity} {
		row, err := store.GetState(context.Background(), ch)
		if err != nil {
			t.Fatalf("GetState(%s): %v", ch, err)
		}
		if row.AutoInstallSecurity {
			t.Fatalf("channel %s auto_install_security = true, want false (SetPolicy persisted)", ch)
		}
	}
}
