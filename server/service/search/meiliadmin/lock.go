package meiliadmin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"
)

// LockKey is the fixed runtime-signal key for the Meili operation lock (v11
// MeiliOperationLock::KEY). It is a runtime signal, deliberately not routed
// through the domain CacheKey "invalidate by domain" scheme: its life is "one
// reindex/clear operation", so it must never be dropped by a content-domain
// invalidation. The project/environment/site prefix is applied by the Store
// adapter (see redis.go).
const LockKey = "meili:admin:reindex_lock"

// LockTTL is the fallback TTL in seconds (v11 MeiliOperationLock::TTL_SECONDS).
// The normal path always releases the lock in the caller's defer; this TTL only
// covers a process killed before the release runs (a full reindex is
// minutes-scale; 600s comfortably exceeds it while guaranteeing a stuck lock
// cannot linger forever).
const LockTTL = 600 * time.Second

// releaseLua mirrors v11 MeiliOperationLock::RELEASE_LUA (and
// singleflight.ReleaseLua): delete the key only when its current value equals
// the caller's token, so a late release after a TTL-expiry re-acquire cannot
// delete a new holder's lock.
const releaseLua = `if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end return 0`

// LockStore is the Valkey boundary for the operation lock. The production
// adapter wraps redis.UniversalClient (see redis.go); tests use an in-memory
// implementation that reproduces SET NX EX and the release Lua's semantics with
// TTL expiry.
type LockStore interface {
	// SetNX sets key to value only when key does not exist, expiring after ttl.
	// It reports whether the key was set (i.e. the lock was acquired).
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	// CompareAndDelete deletes key only when its current value equals expected,
	// reporting whether it was deleted (v11 RELEASE_LUA).
	CompareAndDelete(ctx context.Context, key, expected string) (bool, error)
	// Exists reports whether key currently exists (v11 Cache::has).
	Exists(ctx context.Context, key string) (bool, error)
}

// MeiliOperationLock serializes the "clear + rebuild the same active index"
// operations across processes. It owns no in-memory state that must outlive an
// operation: the token is generated per acquire and the ownership check is the
// Lua compare-and-delete in the store.
type MeiliOperationLock struct {
	store LockStore
	key   string
	ttl   time.Duration
	rand  func() (string, error)
}

// LockOption customizes a MeiliOperationLock (clock/random overrides for tests).
type LockOption func(*MeiliOperationLock)

// WithLockKey overrides the lock key (tests). Production uses LockKey.
func WithLockKey(key string) LockOption {
	return func(l *MeiliOperationLock) { l.key = key }
}

// WithLockTTL overrides the fallback TTL. Production uses LockTTL.
func WithLockTTL(ttl time.Duration) LockOption {
	return func(l *MeiliOperationLock) { l.ttl = ttl }
}

// WithTokenGen overrides the token generator (tests).
func WithTokenGen(gen func() (string, error)) LockOption {
	return func(l *MeiliOperationLock) { l.rand = gen }
}

// NewLock returns a MeiliOperationLock backed by store.
func NewLock(store LockStore, opts ...LockOption) *MeiliOperationLock {
	l := &MeiliOperationLock{
		store: store,
		key:   LockKey,
		ttl:   LockTTL,
		rand:  randomToken,
	}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Acquire attempts to claim the lock with `SET key token NX EX ttl`. It returns
// (token, nil) on success, ("", nil) when another holder owns the lock, and a
// non-nil error only on a Valkey failure (which the caller surfaces as 500, not
// as the 409 contention code — mirroring v11 RedisCommandException).
func (l *MeiliOperationLock) Acquire(ctx context.Context) (string, error) {
	token, err := l.rand()
	if err != nil {
		return "", err
	}
	acquired, err := l.store.SetNX(ctx, l.key, token, l.ttl)
	if err != nil {
		return "", err
	}
	if !acquired {
		return "", nil
	}
	return token, nil
}

// Release releases the lock only when token is the value it still holds (v11
// token compare-and-delete). It reports whether the lock was actually released;
// false is not an error (the lock may have already expired and been re-acquired
// by someone else, in which case this release must not delete their lock).
func (l *MeiliOperationLock) Release(ctx context.Context, token string) (bool, error) {
	return l.store.CompareAndDelete(ctx, l.key, token)
}

// IsLocked reports whether any holder currently owns the lock (v11
// MeiliOperationLock::isLocked), used by the status endpoint's `reindexing`
// field. It is a read-only probe; the real mutual exclusion is Acquire.
func (l *MeiliOperationLock) IsLocked(ctx context.Context) (bool, error) {
	return l.store.Exists(ctx, l.key)
}

// randomToken generates the 32-hex-char ownership token (v11
// bin2hex(random_bytes(16))).
func randomToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
