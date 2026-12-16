package findpassword

import (
	"context"
	"sync"
)

// User is the minimal member view this slice needs: identity, the contact
// columns (phone/email) for the code path, the stored security question/answer
// (密保) for the question path, and the current password hash so the store can
// model "password unchanged" assertions in tests. A GORM adapter maps `user`
// table rows onto it.
type User struct {
	ID       uint32
	Name     string
	Phone    string
	Email    string
	Question string
	Answer   string
	Password string
}

// Store is the persistence boundary for the find-password slice (the `user`
// table). A GORM adapter implements it in production; MemoryStore backs tests
// and local development.
type Store interface {
	// FindByName returns the member whose name matches under the table's
	// utf8mb4_0900_ai_ci collation (case/accent-insensitive), or nil when no
	// such member exists. The service passes the already-trimmed name.
	FindByName(ctx context.Context, name string) (*User, error)

	// FindByPhone returns the member currently holding phone, or nil. The
	// service passes the raw (untrimmed) target, mirroring v11
	// User::where('phone', $target)->find().
	FindByPhone(ctx context.Context, phone string) (*User, error)

	// FindByEmail returns the member currently holding email, or nil. The
	// service passes the raw (untrimmed) target, mirroring v11
	// User::where('email', $target)->find().
	FindByEmail(ctx context.Context, email string) (*User, error)

	// SetPassword replaces the member's password column (and stamps updated_at
	// in the production adapter) — v11 resetPassword's single UPDATE. It is a
	// no-op when the member does not exist (adapter parity with UPDATE 0 rows).
	SetPassword(ctx context.Context, id uint32, hash string) error
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Name/phone/email lookups are exact matches on the seeded
// strings (the production GORM adapter delegates the case/accent-insensitivity
// to the utf8mb4_0900_ai_ci collation).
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

// FindByName implements Store. Returns nil when absent.
func (m *MemoryStore) FindByName(_ context.Context, name string) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, u := range m.users {
		if u.Name == name {
			cp := *u
			return &cp, nil
		}
	}
	return nil, nil
}

// FindByPhone implements Store. Returns nil when absent.
func (m *MemoryStore) FindByPhone(_ context.Context, phone string) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, u := range m.users {
		if u.Phone == phone {
			cp := *u
			return &cp, nil
		}
	}
	return nil, nil
}

// FindByEmail implements Store. Returns nil when absent.
func (m *MemoryStore) FindByEmail(_ context.Context, email string) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, u := range m.users {
		if u.Email == email {
			cp := *u
			return &cp, nil
		}
	}
	return nil, nil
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
// "password unchanged" negative assertions (G06).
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
