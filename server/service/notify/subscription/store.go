package subscription

import (
	"context"
	"sort"
	"sync"
	"time"
	"unicode/utf8"
)

// Store is the persistence boundary for push subscriptions. The integrator
// implements it against the push_subscription table; tests use MemoryStore.
//
// The dedup semantics live in the unique key (user_id, endpoint(191)): Upsert
// must treat two rows whose (user_id, first-191-characters-of-endpoint)
// collide as the same row and refresh it in place, exactly as MySQL's
// ON DUPLICATE KEY UPDATE on uk_user_endpoint does.
type Store interface {
	// Upsert inserts the subscription, or — when the (user_id, endpoint(191))
	// unique key already exists — refreshes p256dh/auth/user_agent/updated_at
	// on the existing row and keeps its id/created_at/endpoint (endpoint is not
	// in v11's duplicate() update list). It returns the stored row and
	// created=true when a new row was inserted.
	Upsert(ctx context.Context, sub Subscription) (*Subscription, bool, error)
	// Find returns the row with the exact (userID, endpoint) match, or
	// found=false. v11 store() uses this exact match to decide the member-cap
	// eviction, independent of the 191-prefix unique key.
	Find(ctx context.Context, userID int64, endpoint string) (*Subscription, bool, error)
	// CountByUser returns the number of rows for userID.
	CountByUser(ctx context.Context, userID int64) (int, error)
	// EvictOldest deletes the n oldest rows (lowest id) for userID and returns
	// the number removed. It removes at most n rows.
	EvictOldest(ctx context.Context, userID int64, n int) (int, error)
}

// endpointKey191 returns the unique-key projection of an endpoint: the first
// EndpointKeyLen characters, mirroring the uk_user_endpoint(user_id,
// endpoint(191)) prefix index. Endpoints sharing this prefix collide on the
// unique key even when the full strings differ — a documented v11 behaviour.
func endpointKey191(endpoint string) string {
	if utf8.RuneCountInString(endpoint) <= EndpointKeyLen {
		return endpoint
	}
	return string([]rune(endpoint)[:EndpointKeyLen])
}

// MemoryStore is an in-memory Store. It models the (user_id, endpoint(191))
// unique key so the dedup rule is exercised exactly as the real index would.
// It is intended for tests and local development only; it is not shared across
// processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int64]*Subscription
	next int64
	now  func() time.Time
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed. now defaults to
// time.Now; tests may replace it for deterministic timestamps.
func NewMemoryStore(seed ...Subscription) *MemoryStore {
	m := &MemoryStore{rows: make(map[int64]*Subscription, len(seed)), next: 1, now: time.Now}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

func (m *MemoryStore) insert(r Subscription) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.rows[cp.ID] = &cp
}

// Upsert implements Store. On a key collision it refreshes the existing row's
// p256dh/auth/user_agent/updated_at and keeps its id/created_at/endpoint.
func (m *MemoryStore) Upsert(_ context.Context, sub Subscription) (*Subscription, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := endpointKey191(sub.Endpoint)
	for _, r := range m.rows {
		if r.UserID == sub.UserID && endpointKey191(r.Endpoint) == key {
			r.P256DH = sub.P256DH
			r.Auth = sub.Auth
			r.UserAgent = sub.UserAgent
			r.UpdatedAt = m.now()
			cp := *r
			return &cp, false, nil
		}
	}

	now := m.now()
	cp := sub
	cp.ID = m.next
	m.next++
	cp.CreatedAt = now
	cp.UpdatedAt = now
	m.rows[cp.ID] = &cp
	return &cp, true, nil
}

// Find implements Store with the exact (userID, endpoint) match.
func (m *MemoryStore) Find(_ context.Context, userID int64, endpoint string) (*Subscription, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.rows {
		if r.UserID == userID && r.Endpoint == endpoint {
			cp := *r
			return &cp, true, nil
		}
	}
	return nil, false, nil
}

// CountByUser implements Store.
func (m *MemoryStore) CountByUser(_ context.Context, userID int64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, r := range m.rows {
		if r.UserID == userID {
			n++
		}
	}
	return n, nil
}

// EvictOldest implements Store, removing the n lowest-id rows for userID.
func (m *MemoryStore) EvictOldest(_ context.Context, userID int64, n int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]int64, 0)
	for id, r := range m.rows {
		if r.UserID == userID {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	removed := 0
	for i := 0; i < n && i < len(ids); i++ {
		delete(m.rows, ids[i])
		removed++
	}
	return removed, nil
}

// Snapshot returns a defensive copy of every stored row, sorted by id
// ascending, for test assertions.
func (m *MemoryStore) Snapshot() []Subscription {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Subscription, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
