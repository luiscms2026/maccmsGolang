package singleflight

import (
	"context"
	"testing"
	"time"
)

func TestLockAcquireReleaseRoundtrip(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	l := New(s)
	const key = "search:flight:roundtrip"

	state, token, err := l.Acquire(ctx, key, time.Minute)
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	if state != Acquired {
		t.Fatalf("Acquire() state = %v, want Acquired", state)
	}
	if token == "" {
		t.Fatal("Acquire() token must be non-empty on success")
	}
	if !l.IsLocked(ctx, key) {
		t.Fatal("IsLocked() = false after acquire, want true")
	}

	// A second acquire while the lock is held must report HeldByOther.
	st2, tok2, _ := l.Acquire(ctx, key, time.Minute)
	if st2 != HeldByOther {
		t.Fatalf("second Acquire() state = %v, want HeldByOther", st2)
	}
	if tok2 != "" {
		t.Fatalf("second Acquire() token = %q, want empty", tok2)
	}

	// Releasing with a wrong token must not delete the lock (v11 Lua compare).
	if err := l.Release(ctx, key, "deadbeefdeadbeefdeadbeefdeadbeef"); err != nil {
		t.Fatalf("Release(wrong token) error = %v", err)
	}
	if !l.IsLocked(ctx, key) {
		t.Fatal("IsLocked() = false after wrong-token release, want true")
	}

	// Releasing with the real token deletes the lock.
	if err := l.Release(ctx, key, token); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if l.IsLocked(ctx, key) {
		t.Fatal("IsLocked() = true after release, want false")
	}

	// The lock is re-acquirable afterwards.
	st3, _, _ := l.Acquire(ctx, key, time.Minute)
	if st3 != Acquired {
		t.Fatalf("re-acquire state = %v, want Acquired", st3)
	}
}

func TestLockReleaseEmptyTokenIsNoop(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	l := New(s)

	// An empty token (caller never held the lock) must be a safe no-op.
	if err := l.Release(ctx, "search:flight:none", ""); err != nil {
		t.Fatalf("Release(empty token) error = %v", err)
	}
}

func TestLockAcquireDirtyKeyDegradesAndDeletes(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	l := New(s)
	const key = "search:flight:dirty"

	// A non-string key type (e.g. someone RPUSHed a list) must not cause a
	// hang or a 500: acquire deletes it and reports Unavailable so the caller
	// computes directly.
	s.setDirty(key, "list")

	state, token, err := l.Acquire(ctx, key, time.Minute)
	if state != Unavailable {
		t.Fatalf("Acquire(dirty) state = %v, want Unavailable", state)
	}
	if token != "" {
		t.Fatalf("Acquire(dirty) token = %q, want empty", token)
	}
	if err == nil {
		t.Fatal("Acquire(dirty) error = nil, want a diagnostic")
	}
	if l.IsLocked(ctx, key) {
		t.Fatal("IsLocked() = true after dirty-key acquire, want false (key deleted)")
	}

	// The dirty key is gone, so a fresh acquire succeeds.
	st2, _, err := l.Acquire(ctx, key, time.Minute)
	if err != nil {
		t.Fatalf("re-acquire after dirty error = %v", err)
	}
	if st2 != Acquired {
		t.Fatalf("re-acquire state = %v, want Acquired", st2)
	}
}

func TestLockAcquireTTLExpiry(t *testing.T) {
	ctx := context.Background()
	s := newMemStore()
	l := New(s)
	const key = "search:flight:ttl"

	// Hold the lock with a short TTL and no release, simulating a killed
	// holder whose finally never ran (v11 D case: not a permanent 429).
	state, token, err := l.Acquire(ctx, key, 30*time.Millisecond)
	if err != nil || state != Acquired || token == "" {
		t.Fatalf("Acquire() = (%v, %q, %v), want (Acquired, token, nil)", state, token, err)
	}

	// Wait for the TTL to expire; the key must then be gone.
	time.Sleep(60 * time.Millisecond)
	if l.IsLocked(ctx, key) {
		t.Fatal("IsLocked() = true after TTL expiry, want false")
	}

	// A subsequent acquire succeeds (recoverable, not stuck).
	st2, _, _ := l.Acquire(ctx, key, time.Minute)
	if st2 != Acquired {
		t.Fatalf("post-expiry acquire state = %v, want Acquired", st2)
	}
}

// vanishedKeyStore simulates SET NX seeing an existing key whose owner releases
// it before TYPE runs (TYPE returns "none").
type vanishedKeyStore struct {
	*memStore
	delCalls int
}

func (s *vanishedKeyStore) SetNX(context.Context, string, string, time.Duration) (bool, error) {
	return false, nil
}

func (s *vanishedKeyStore) Type(context.Context, string) (string, error) {
	return "none", nil
}

func (s *vanishedKeyStore) Del(ctx context.Context, keys ...string) (int64, error) {
	s.delCalls++
	return s.memStore.Del(ctx, keys...)
}

// TestLockAcquireDoesNotDeleteVanishedKey guards the release race: when TYPE
// sees "none", another caller may just have acquired a fresh lock, so the
// acquire path must not issue an unconditional DEL that would drop it.
func TestLockAcquireDoesNotDeleteVanishedKey(t *testing.T) {
	store := &vanishedKeyStore{memStore: newMemStore()}
	l := New(store)
	state, token, err := l.Acquire(context.Background(), "search:flight:vanish", time.Minute)
	if state != Unavailable {
		t.Fatalf("Acquire() state = %v, want Unavailable", state)
	}
	if token != "" {
		t.Fatalf("Acquire() token = %q, want empty", token)
	}
	if err == nil {
		t.Fatal("Acquire() error = nil, want diagnostic")
	}
	if store.delCalls != 0 {
		t.Fatalf("Acquire() issued %d unconditional DEL calls, want 0 for a vanished key", store.delCalls)
	}
}
