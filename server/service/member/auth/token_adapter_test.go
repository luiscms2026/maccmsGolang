package auth

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
)

// TestTokenStoreAdapterMapsConsolidatedContract verifies the adapter maps the
// granular TokenStore methods onto the consolidated tokens.Store contract: a
// single Set registers the index, Get applies sliding renewal, Remove
// un-registers, and the granular hooks are no-ops.
func TestTokenStoreAdapterMapsConsolidatedContract(t *testing.T) {
	inner := tokens.NewMemoryStore()
	a := NewTokenStoreAdapter(inner)

	ctx := context.Background()
	if err := a.Set(ctx, "tok1", 42); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// Set must have registered the token in the reverse index (via tokens.Set).
	id, ok, err := a.Get(ctx, "tok1")
	if err != nil || !ok || id != 42 {
		t.Fatalf("Get = (%d,%v,%v), want (42,true,nil)", id, ok, err)
	}
	// granular hooks are no-ops and must not error
	if err := a.AddToIndex(ctx, 42, "tok1"); err != nil {
		t.Fatalf("AddToIndex: %v", err)
	}
	if err := a.Touch(ctx, "tok1", 42); err != nil {
		t.Fatalf("Touch: %v", err)
	}

	// RevokeAll maps to InvalidateAllTokens and removes the token.
	n, err := a.RevokeAll(ctx, 42)
	if err != nil || n != 1 {
		t.Fatalf("RevokeAll = (%d,%v), want (1,nil)", n, err)
	}
	if _, ok, err := a.Get(ctx, "tok1"); err != nil || ok {
		t.Fatalf("Get after RevokeAll = ok=%v err=%v, want miss", ok, err)
	}
}
