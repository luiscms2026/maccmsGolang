package tokens

import (
	"context"
	"sync"
	"time"
)

// memEntry is one token key's value: the owning user id and its expiry instant.
type memEntry struct {
	userID   uint32
	expireAt time.Time
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It mirrors the Valkey semantics just far enough for the
// contract:
//
//   - token keys expire individually (GET on an expired key misses, mirroring
//     Valkey lazy expiry);
//   - the reverse index is a per-user Set whose own TTL lapses independently
//     but is refreshed whenever its tokens are renewed (the v11 7B P1 fix), so
//     an index that already expired is not resurrected by a later EXPIRE;
//   - Set prunes stale index members whose token key has lapsed (v11
//     addToTokenIndex's EXISTS sweep).
//
// Atomicity is provided by a single mutex: within one process every operation
// is indivisible, which is the closest a non-Valkey double can get to the Lua
// EVAL atomicity of InvalidateAllTokens. The real adapter must use the Lua
// script for cross-process atomicity.
type MemoryStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	now      func() time.Time
	tokens   map[string]memEntry            // full token key -> entry
	index    map[uint32]map[string]struct{} // userID -> set of token hashes
	indexExp map[uint32]time.Time           // userID -> index-set expiry
}

// NewMemoryStore returns an empty in-memory store using the contract TokenTTL.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		ttl:      TokenTTL,
		now:      time.Now,
		tokens:   make(map[string]memEntry),
		index:    make(map[uint32]map[string]struct{}),
		indexExp: make(map[uint32]time.Time),
	}
}

// WithTTL overrides the store's TTL (default TokenTTL). It is a test hook for
// exercising expiry and renewal without waiting 7200 seconds; call it before
// any concurrent use.
func (m *MemoryStore) WithTTL(ttl time.Duration) *MemoryStore {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ttl = ttl
	return m
}

// WithClock overrides the store's clock (default time.Now). It is a test hook
// for deterministic expiry tests; call it before any concurrent use.
func (m *MemoryStore) WithClock(now func() time.Time) *MemoryStore {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
	return m
}

// Set implements Store. It writes the token key, then prunes stale members of
// the user's index and registers this token's hash, then refreshes the index
// TTL — the exact v11 issueToken → addToTokenIndex order.
func (m *MemoryStore) Set(_ context.Context, token string, userID uint32) error {
	if token == "" {
		return ErrEmptyToken
	}
	if userID == 0 {
		return ErrEmptyUserID
	}

	key := TokenKey(token)
	hash := TokenHash(token)

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	ttl := m.ttl

	// 1. token key first (v11 set(tokenKey, userID, TTL)).
	m.tokens[key] = memEntry{userID: userID, expireAt: now.Add(ttl)}

	// 2. the reverse index: drop a lapsed set (SMEMBERS of an expired key is
	// empty), then prune stale members, then SADD this hash, then EXPIRE.
	m.dropExpiredIndex(userID, now)
	idx := m.index[userID]
	if idx == nil {
		idx = make(map[string]struct{})
		m.index[userID] = idx
	}
	for h := range idx {
		e, ok := m.tokens[TokenKeyPrefix+h]
		if !ok || !now.Before(e.expireAt) {
			delete(idx, h)
			if ok {
				delete(m.tokens, TokenKeyPrefix+h)
			}
		}
	}
	idx[hash] = struct{}{}
	m.indexExp[userID] = now.Add(ttl)
	return nil
}

// Get implements Store. A hit renews the token key and, when its index set is
// still live, the index TTL (v11 findUserByToken). A miss never recreates a key.
func (m *MemoryStore) Get(_ context.Context, token string) (uint32, bool, error) {
	if token == "" {
		return 0, false, ErrEmptyToken
	}

	key := TokenKey(token)

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	ttl := m.ttl

	e, ok := m.tokens[key]
	if !ok || !now.Before(e.expireAt) {
		// Absent or expired: miss (and lazily reap the dead key).
		if ok {
			delete(m.tokens, key)
		}
		return 0, false, nil
	}

	// Sliding renewal of the token key (EXPIRE; never SET).
	e.expireAt = now.Add(ttl)
	m.tokens[key] = e

	// 7B P1 fix: the index TTL follows the token's sliding renewal, but only
	// when the index set is still live — EXPIRE on a missing/lapsed key is a
	// no-op and must not resurrect it.
	if exp, ok := m.indexExp[e.userID]; ok && now.Before(exp) {
		m.indexExp[e.userID] = now.Add(ttl)
	}
	return e.userID, true, nil
}

// Remove implements Store (v11 logout): read the token key, delete it, then
// SREM the hash from its owner's live index. Absent/expired tokens are no-ops.
func (m *MemoryStore) Remove(_ context.Context, token string) error {
	if token == "" {
		return ErrEmptyToken
	}

	key := TokenKey(token)
	hash := TokenHash(token)

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()

	e, ok := m.tokens[key]
	if !ok || !now.Before(e.expireAt) {
		if ok {
			delete(m.tokens, key)
		}
		return nil
	}

	delete(m.tokens, key)

	// SREM only against a still-live index set (SREM on a missing key is a no-op).
	if exp, ok := m.indexExp[e.userID]; ok && now.Before(exp) {
		if idx := m.index[e.userID]; idx != nil {
			delete(idx, hash)
		}
	}
	return nil
}

// InvalidateAllTokens implements Store with the in-process equivalent of the
// Lua script: it reads the live index set (empty when the set has lapsed),
// deletes every reconstructed token key, deletes the set itself, and returns
// the member count (including stale members whose DEL was a no-op).
func (m *MemoryStore) InvalidateAllTokens(_ context.Context, userID uint32) (int, error) {
	if userID == 0 {
		return 0, ErrEmptyUserID
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()

	// SMEMBERS of an expired/missing index set is empty and DEL is a no-op.
	if exp, ok := m.indexExp[userID]; ok && !now.Before(exp) {
		delete(m.index, userID)
		delete(m.indexExp, userID)
		return 0, nil
	}

	idx := m.index[userID]
	if len(idx) == 0 {
		return 0, nil
	}

	n := len(idx)
	for h := range idx {
		delete(m.tokens, TokenKeyPrefix+h)
	}
	delete(m.index, userID)
	delete(m.indexExp, userID)
	return n, nil
}

// TTL implements Store. It returns the remaining time-to-live of the token
// key: > 0 while alive, 0 when absent or already expired.
func (m *MemoryStore) TTL(_ context.Context, token string) (time.Duration, error) {
	if token == "" {
		return 0, ErrEmptyToken
	}

	key := TokenKey(token)

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()

	e, ok := m.tokens[key]
	if !ok {
		return 0, nil
	}
	if remaining := e.expireAt.Sub(now); remaining > 0 {
		return remaining, nil
	}
	return 0, nil
}

// dropExpiredIndex lazily reaps a reverse-index set whose TTL has lapsed. It
// must be called with m.mu held. After this, m.index[userID] is the empty/
// absent set that SMEMBERS would return for an expired Valkey key.
func (m *MemoryStore) dropExpiredIndex(userID uint32, now time.Time) {
	exp, ok := m.indexExp[userID]
	if !ok || now.Before(exp) {
		return
	}
	delete(m.index, userID)
	delete(m.indexExp, userID)
}
