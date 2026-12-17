package password

import (
	"context"
	"sync"
)

// User is the minimal member view this slice needs: identity and the current
// stored password hash (bcrypt or a v10 legacy md5 form) for the old-password
// verification and the new-password-equals-old-password guard. It is supplied
// by the already-authenticated caller (the auth middleware), not looked up
// here — mirroring v11 changePassword(User $user, ...).
type User struct {
	ID       uint32
	Password string
}

// Store is the persistence boundary for the password-change slice (the `user`
// table). A GORM adapter implements it in production; MemoryStore backs tests
// and local development.
type Store interface {
	// SetPassword replaces the member's password column (and stamps updated_at
	// in the production adapter) — v11 changePassword's single UPDATE. It is a
	// no-op when the member does not exist (adapter parity with UPDATE 0 rows).
	SetPassword(ctx context.Context, id uint32, hash string) error
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu      sync.RWMutex
	users   map[uint32]*User
	next    uint32
	failSet error // test hook: when non-nil, SetPassword returns it
}

// NewMemoryStore returns an empty in-memory store. Seed members can be added
// with Seed.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{users: make(map[uint32]*User), next: 1}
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
// is the test stand-in for the registration insert (uniqueness is not enforced
// here; the registration slice owns uk_name).
func (m *MemoryStore) Add(u *User) *User {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *u
	cp.ID = m.next
	m.users[cp.ID] = &cp
	m.next++
	return &cp
}

// FailSet makes SetPassword return err until cleared with err == nil. It is the
// fault-injection hook for tests proving that a failed password write surfaces
// the error and skips token invalidation.
func (m *MemoryStore) FailSet(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failSet = err
}

// SetPassword implements Store: replaces the member's password column. With
// FailSet armed it returns the injected error without touching the row.
func (m *MemoryStore) SetPassword(_ context.Context, id uint32, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSet != nil {
		return m.failSet
	}
	u, ok := m.users[id]
	if !ok {
		return nil // absent row: nothing to rewrite (adapter parity with UPDATE 0 rows)
	}
	u.Password = hash
	return nil
}

// PasswordOf returns the stored password hash of the member, for the
// "password unchanged" negative assertions.
func (m *MemoryStore) PasswordOf(id uint32) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[id]
	if !ok {
		return "", false
	}
	return u.Password, true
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
