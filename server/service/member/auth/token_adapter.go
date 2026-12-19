package auth

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
)

// tokenStoreAdapter adapts the production tokens.Store (Valkey) to the legacy
// granular TokenStore interface this service uses. The production contract
// consolidates index registration into Set and sliding renewal into Get, so the
// granular AddToIndex/RemoveFromIndex/Touch hooks are no-ops here — their work
// is already done by Set/Get/Remove. The adapter keeps auth.Service unchanged
// while letting the integrator wire the real Valkey store.
type tokenStoreAdapter struct{ s tokens.Store }

func newTokenStoreAdapter(s tokens.Store) TokenStore {
	return tokenStoreAdapter{s: s}
}

func (a tokenStoreAdapter) Set(ctx context.Context, token string, userID uint32) error {
	// tokens.Set writes the token key and registers it in the user's reverse
	// index (v11 issueToken + addToTokenIndex).
	return a.s.Set(ctx, token, userID)
}

func (a tokenStoreAdapter) Get(ctx context.Context, token string) (uint32, bool, error) {
	// tokens.Get applies the sliding TTL renewal to both the token key and the
	// reverse index (v11 findUserByToken storage half).
	return a.s.Get(ctx, token)
}

func (a tokenStoreAdapter) Delete(ctx context.Context, token string) error {
	// tokens.Remove deletes the token key and un-registers it from its owner's
	// reverse index (v11 logout).
	return a.s.Remove(ctx, token)
}

func (a tokenStoreAdapter) AddToIndex(ctx context.Context, userID uint32, token string) error {
	return nil // already registered by Set
}

func (a tokenStoreAdapter) RemoveFromIndex(ctx context.Context, userID uint32, token string) error {
	return nil // already un-registered by Remove
}

func (a tokenStoreAdapter) RevokeAll(ctx context.Context, userID uint32) (int64, error) {
	n, err := a.s.InvalidateAllTokens(ctx, userID)
	return int64(n), err
}

func (a tokenStoreAdapter) Touch(ctx context.Context, token string, userID uint32) error {
	return nil // already renewed by Get
}
