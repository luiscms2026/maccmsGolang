// Package singleflight implements the D04 search single-flight lock slice
// (v11 app/common/cache/SingleFlight.php plus the issue #1849 orchestration in
// SearchService::resolveOrderedIds,
// app/common/service/SearchService.php:1107-1201).
//
// It owns exactly the rules named in the task: a Valkey `SET key token NX EX
// ttl` lock so that, for one cache key, only one request performs the
// expensive underlying query (Meili / seven-table UNION) while the other
// concurrent requests wait for its result; and the wait-timeout overload where
// `search()` is rejected with `too_many_requests` + `Retry-After` while
// `suggest()`/`locate()` self-query once and never throw 429.
//
// The package exposes two layers:
//
//   - Lock is the lock primitive (acquire via SET NX EX, release via a Lua
//     get-and-compare-then-delete, isLocked). It mirrors the v11 SingleFlight
//     class including the degrade-on-Valkey-failure and the dirty-non-string-key
//     handling.
//   - Flight is the search orchestration around the lock and a result key: the
//     winner computes, publishes the serialized result to the result key, then
//     releases; waiters poll the result key (await) and reuse the winner's
//     result without re-querying. The OverloadAs429 switch chooses 429 vs
//     self-query on wait timeout.
//
// Persistence is expressed through the narrow Store interface (see below) so
// the integrator can wire the Valkey instance without editing this package; a
// go-redis adapter is provided in redis.go and tests run against an in-memory
// store. No database, cache or network is touched here.
//
// Out of scope here and left to the integrator (SearchService wiring): the
// vod_search two-level cache read/upsert, the md5(searchKey) construction, the
// result JSON encode/decode, and the HTTP status mapping. This package only
// owns the lock and the single-flight flow; Compute is the injection point for
// the underlying query.
package singleflight

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// Default timings mirroring v11 SearchService constants
// (app/common/service/SearchService.php):
//
//   - SEARCH_FLIGHT_LOCK_TTL_SECONDS = 120: the lock's fallback TTL. It must be
//     longer than the worst-case seven-table UNION, so a signal-killed holder
//     does not leave the lock expiring mid-query; the normal path releases in a
//     deferred finally.
//   - SEARCH_FLIGHT_WAIT_SECONDS = 5.0: the waiter's window for the winner to
//     publish its result.
//   - SEARCH_FLIGHT_RESULT_TTL_SECONDS = 300: the winner's published result
//     TTL (serves only the wait window).
const (
	// DefaultLockTTL is the lock fallback TTL (SET NX EX).
	DefaultLockTTL = 120 * time.Second
	// DefaultResultTTL is the winner's published result TTL.
	DefaultResultTTL = 300 * time.Second
	// DefaultWait is the waiter's poll window.
	DefaultWait = 5 * time.Second
	// DefaultPoll is the await poll interval (v11 await pollMicroseconds 20000).
	DefaultPoll = 20 * time.Millisecond
	// LockKeyPrefix is the search flight lock key prefix, mirrored from v11
	// SEARCH_FLIGHT_LOCK_PREFIX. It is a fixed runtime signal key (not routed
	// through the per-domain cache versioning): the lock's life is "one
	// computation", so it must not be invalidated with the content domain.
	LockKeyPrefix = "search:flight:"
)

// Store is the Valkey boundary for the single-flight lock. It is the minimal
// command set the lock and flight orchestration need; a go-redis adapter is in
// redis.go and tests use an in-memory implementation. All methods take a
// context first. Keys are passed through as-is: the integrator applies the
// project/environment/site key prefix before calling.
type Store interface {
	// SetNX sets key to value with an expiration only when key does not
	// already exist; it reports whether the key was set (v11 SET NX EX).
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)

	// Set writes value to key with an expiration, overwriting any existing
	// value (used by the winner to publish its result for waiters).
	Set(ctx context.Context, key, value string, ttl time.Duration) error

	// Get returns the key's value and whether it existed.
	Get(ctx context.Context, key string) (value string, found bool, err error)

	// Exists reports whether key exists.
	Exists(ctx context.Context, key string) (bool, error)

	// Type returns the key's Valkey type name: "string", "none" (missing), or
	// another type name ("list", "hash", ...).
	Type(ctx context.Context, key string) (string, error)

	// CompareAndDelete deletes key only when its current value equals
	// expected, atomically (v11 Lua: GET KEYS[1] == ARGV[1] then DEL). It
	// reports whether it deleted.
	CompareAndDelete(ctx context.Context, key, expected string) (bool, error)

	// Del deletes keys, returning the number deleted (used to clear a dirty
	// non-string key).
	Del(ctx context.Context, keys ...string) (int64, error)
}

// State is the outcome of a Lock.Acquire attempt.
type State int

const (
	// Acquired means the caller holds the lock and must Release with the
	// returned token after computing.
	Acquired State = iota
	// HeldByOther means another process holds the lock; the caller should
	// await the winner's published result instead of computing.
	HeldByOther
	// Unavailable means Valkey is unavailable or the key is a dirty
	// non-string type; the caller should compute directly without waiting
	// (v11 acquire() returns false).
	Unavailable
)

// String returns a stable name for the state, for diagnostics and tests.
func (s State) String() string {
	switch s {
	case Acquired:
		return "acquired"
	case HeldByOther:
		return "held_by_other"
	case Unavailable:
		return "unavailable"
	default:
		return fmt.Sprintf("state(%d)", int(s))
	}
}

// Lock is the Valkey single-flight lock primitive.
type Lock struct {
	store Store
}

// New returns a Lock backed by store.
func New(store Store) *Lock {
	return &Lock{store: store}
}

// Acquire tries to acquire the lock for key with the given fallback TTL.
//
// The returned state decides the caller's next step:
//
//   - Acquired: token is non-empty; compute and then Release(ctx, key, token).
//   - HeldByOther: another holder; await its result (see Flight) rather than
//     computing.
//   - Unavailable: Valkey failed, the key type could not be determined, or the
//     key was a dirty non-string type (which is deleted here); compute directly
//     without waiting — a Valkey failure must not degrade into every request
//     waiting a full window.
//
// err is non-nil only to carry a diagnostic (Valkey failure or a deleted dirty
// key); the caller proceeds by state regardless.
func (l *Lock) Acquire(ctx context.Context, key string, ttl time.Duration) (State, string, error) {
	token, err := newToken()
	if err != nil {
		return Unavailable, "", err
	}

	ok, err := l.store.SetNX(ctx, key, token, ttl)
	if err != nil {
		return Unavailable, "", err
	}
	if ok {
		return Acquired, token, nil
	}

	// SET NX returned false: either another holder (string type) or a dirty
	// key of a different type. Distinguish via TYPE, exactly as v11 does, so a
	// dirty key is deleted and the caller computes directly instead of waiting
	// a window and then failing.
	typ, err := l.store.Type(ctx, key)
	if err != nil {
		return Unavailable, "", err
	}
	if typ == "string" {
		return HeldByOther, "", nil
	}

	if typ == "none" {
		// The key vanished between SET NX and TYPE (the previous holder
		// released it, possibly followed by a new acquire). Do NOT delete it
		// here: an unconditional DEL could remove a lock just acquired by a
		// different caller, breaking mutual exclusion. Degrade to computing
		// directly, matching the "cannot singleflight" branch.
		return Unavailable, "", fmt.Errorf("singleflight: lock key %q vanished before type check", key)
	}

	// Any non-string type is a dirty key: delete it and compute directly so a
	// stale list/hash key cannot turn into a permanent 429.
	_, _ = l.store.Del(ctx, key)
	return Unavailable, "", fmt.Errorf("singleflight: dirty lock key %q has type %q, deleted", key, typ)
}

// Release deletes the lock only when its current value still equals token
// (v11 Lua get-and-compare). A token that no longer matches — because the lock
// expired via TTL and another process re-acquired it — is left untouched, so a
// late release cannot delete a new holder's lock. token == "" is a no-op (the
// caller never held the lock). A returned error is diagnostic only: the lock
// TTL is the fallback.
func (l *Lock) Release(ctx context.Context, key, token string) error {
	if token == "" {
		return nil
	}
	_, err := l.store.CompareAndDelete(ctx, key, token)
	return err
}

// IsLocked reports whether key is currently held by some process. On a Valkey
// failure it returns false (treated as "nobody holds it"), mirroring v11
// isLocked() so a waiter never spins forever on an unavailable store.
func (l *Lock) IsLocked(ctx context.Context, key string) bool {
	ok, err := l.store.Exists(ctx, key)
	return err == nil && ok
}

// newToken returns a 32-char hex token (v11 bin2hex(random_bytes(16))).
func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
