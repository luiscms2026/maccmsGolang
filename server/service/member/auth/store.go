package auth

import (
	"context"
	"sync"
	"time"
)

// memberStats holds the login-stat columns (login_ip/last_login_ip/
// login_count/login_at/last_login_at) the MemoryStore tracks for
// WriteMemberLoginStats, mirroring the `user` table columns.
type memberStats struct {
	LoginIP     string
	LastLoginIP string
	LoginCount  uint32
	LoginAt     string
	LastLoginAt string
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It mirrors the `user` table just enough for the auth
// slice: name lookup (case-insensitive, standing in for utf8mb4_0900_ai_ci),
// id lookup and password rewrite, the email lookup (matchEmail) and the login
// statistics write-back.
type MemoryStore struct {
	mu    sync.RWMutex
	users map[uint32]*User
	stats map[uint32]*memberStats
	next  uint32
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users: make(map[uint32]*User),
		stats: make(map[uint32]*memberStats),
		next:  1,
	}
}

// Seed inserts an existing member for test setup. A nil User is ignored.
func (m *MemoryStore) Seed(u *User) {
	if u == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.ID >= m.next {
		m.next = u.ID + 1
	}
	cp := *u
	m.users[u.ID] = &cp
}

// Add inserts a member and assigns the next id, returning the stored copy. It
// is the test stand-in for the registration insert (name uniqueness is not
// enforced here; the registration slice owns uk_name).
func (m *MemoryStore) Add(u *User) *User {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *u
	cp.ID = m.next
	m.users[cp.ID] = &cp
	m.next++
	return &cp
}

// FindByName implements Store: first exact-match, then case-insensitive
// (lower-cased) match, mirroring the case-insensitive collation of the real
// name index. Returns nil when absent.
func (m *MemoryStore) FindByName(_ context.Context, name string) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Exact match first (deterministic when two names differ only by case).
	for _, u := range m.users {
		if u.Name == name {
			cp := *u
			return &cp, nil
		}
	}
	for _, u := range m.users {
		if equalFoldASCII(u.Name, name) {
			cp := *u
			return &cp, nil
		}
	}
	return nil, nil
}

// FindByEmail implements Store: the active (status===1) member whose email
// matches case-insensitively; when several share the email, the smallest id
// wins (mirroring the v11 email query's status=1 filter + order by id).
// Returns nil when none.
func (m *MemoryStore) FindByEmail(_ context.Context, email string) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var found *User
	for _, u := range m.users {
		if u.Status != StatusActive || !equalFoldASCII(u.Email, email) {
			continue
		}
		if found == nil || u.ID < found.ID {
			found = u
		}
	}
	if found == nil {
		return nil, nil
	}
	cp := *found
	return &cp, nil
}

// FindByID implements Store.
func (m *MemoryStore) FindByID(_ context.Context, id uint32) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[id]
	if !ok {
		return nil, nil
	}
	cp := *u
	return &cp, nil
}

// RewritePassword implements Store: replaces the member's password column.
func (m *MemoryStore) RewritePassword(_ context.Context, id uint32, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return nil // absent row: nothing to rewrite (adapter parity with UPDATE 0 rows)
	}
	u.Password = hash
	return nil
}

// WriteMemberLoginStats implements Store: login_count +1, login_at/ip <- this
// login, last_login_at/ip <- the previous login_at/ip (mirroring the v11
// single UPDATE's left-to-right assignment). An absent member is a no-op
// (adapter parity with UPDATE 0 rows).
func (m *MemoryStore) WriteMemberLoginStats(_ context.Context, id uint32, ip string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[id]; !ok {
		return nil
	}
	s := m.stats[id]
	if s == nil {
		s = &memberStats{}
		m.stats[id] = s
	}
	s.LastLoginAt = s.LoginAt
	s.LastLoginIP = s.LoginIP
	s.LoginCount++
	s.LoginAt = time.Now().Format("2006-01-02 15:04:05")
	s.LoginIP = ip
	return nil
}

// SetStatus mutates a seeded member's status (the test stand-in for the admin
// ban/deactivate action). It is a no-op when the member does not exist.
func (m *MemoryStore) SetStatus(id uint32, status uint8) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.users[id]; ok {
		u.Status = status
	}
}

// Snapshot returns a defensive copy of every stored member, for assertions.
func (m *MemoryStore) Snapshot() []User {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, *u)
	}
	return out
}

// equalFoldASCII lower-cases only ASCII A-Z, mirroring the case-insensitive
// portion of utf8mb4_0900_ai_ci that matters for the ASCII login names used
// in tests (full accent-insensitivity is the SQL adapter's concern).
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// MemoryTokenStore is an in-memory TokenStore. It is intended for tests and
// local development only; it is not shared across processes and must not be
// used to persist real data. It models the v11 Valkey auth:user:* keys and the
// reverse index without TTL expiry (the production adapter applies the 7200s
// TTL and sliding renewal via Touch; here Touch is a no-op and tokens live
// until Delete/RevokeAll).
type MemoryTokenStore struct {
	mu     sync.RWMutex
	tokens map[string]uint32              // token -> userID
	index  map[uint32]map[string]struct{} // userID -> set of tokens
}

// NewMemoryTokenStore returns an empty in-memory token store.
func NewMemoryTokenStore() *MemoryTokenStore {
	return &MemoryTokenStore{
		tokens: make(map[string]uint32),
		index:  make(map[uint32]map[string]struct{}),
	}
}

// Set implements TokenStore.
func (m *MemoryTokenStore) Set(_ context.Context, token string, userID uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[token] = userID
	return nil
}

// Get implements TokenStore.
func (m *MemoryTokenStore) Get(_ context.Context, token string) (uint32, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.tokens[token]
	return id, ok, nil
}

// Delete implements TokenStore.
func (m *MemoryTokenStore) Delete(_ context.Context, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tokens, token)
	return nil
}

// AddToIndex implements TokenStore.
func (m *MemoryTokenStore) AddToIndex(_ context.Context, userID uint32, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.index[userID]
	if set == nil {
		set = make(map[string]struct{})
		m.index[userID] = set
	}
	set[token] = struct{}{}
	return nil
}

// RemoveFromIndex implements TokenStore.
func (m *MemoryTokenStore) RemoveFromIndex(_ context.Context, userID uint32, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.index[userID]
	if set != nil {
		delete(set, token)
		if len(set) == 0 {
			delete(m.index, userID)
		}
	}
	return nil
}

// RevokeAll implements TokenStore: removes every live token of the user and
// the index itself, returning the number of tokens removed.
func (m *MemoryTokenStore) RevokeAll(_ context.Context, userID uint32) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.index[userID]
	var n int64
	for token := range set {
		delete(m.tokens, token)
		n++
	}
	delete(m.index, userID)
	return n, nil
}

// Touch implements TokenStore. The memory store applies no TTL, so it is a
// no-op (the production Valkey adapter renews the token key and index TTL).
func (m *MemoryTokenStore) Touch(_ context.Context, _ string, _ uint32) error {
	return nil
}

// LiveTokens returns the current token->userID mapping for test assertions
// (e.g. verifying that a login wrote the token store).
func (m *MemoryTokenStore) LiveTokens() map[string]uint32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]uint32, len(m.tokens))
	for k, v := range m.tokens {
		out[k] = v
	}
	return out
}
