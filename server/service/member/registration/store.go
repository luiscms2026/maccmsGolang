package registration

import (
	"context"
	"sync"
	"time"
)

// Store is the persistence boundary for the registration slice. A GORM adapter
// implements it in production (the `user` table); MemoryStore backs tests and
// local development.
type Store interface {
	// Create inserts a new member row and returns it with its assigned id. A
	// name collision on uk_name must return ErrUserNameDuplicate (the unique
	// index is the last line of defence against concurrent duplicates, v11
	// maps the MySQL 1062 to user_name_duplicate).
	Create(ctx context.Context, u *User) (*User, error)

	// CountRegistrationsSince returns the number of members registered from ip
	// at or after since (created_at >= since). It backs the reg_num daily cap.
	CountRegistrationsSince(ctx context.Context, ip string, since time.Time) (int64, error)

	// PhoneExists reports whether any member already holds phone (backing the
	// pre-insert duplicate check; user.phone has no unique index in v11).
	PhoneExists(ctx context.Context, phone string) (bool, error)

	// EmailExists reports whether any member already holds email (backing the
	// pre-insert duplicate check; user.email has only a non-unique index).
	EmailExists(ctx context.Context, email string) (bool, error)
}

// storedUser is a member row plus its parsed created_at, kept for the
// CountRegistrationsSince comparison in MemoryStore.
type storedUser struct {
	User
	createdAt time.Time
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu    sync.RWMutex
	users map[uint32]*storedUser
	next  uint32
}

// NewMemoryStore returns an empty in-memory store. Seed members can be added
// with Seed.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{users: make(map[uint32]*storedUser), next: 1}
}

// Seed inserts an existing member for test setup (e.g. to occupy a phone or
// email). The provided CreatedAt must be in "2006-01-02 15:04:05" layout;
// on parse failure the row still participates in name/phone/email checks but
// not in the since-count.
func (m *MemoryStore) Seed(u User) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.ID >= m.next {
		m.next = u.ID + 1
	}
	su := &storedUser{User: u}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", u.CreatedAt, time.Local); err == nil {
		su.createdAt = t
	}
	m.users[u.ID] = su
}

// Create implements Store. It rejects a duplicate name (case-sensitive exact
// match; the production adapter delegates to the uk_name collation and maps
// 1062 to ErrUserNameDuplicate) and otherwise assigns the next id and stores a
// defensive copy.
func (m *MemoryStore) Create(_ context.Context, u *User) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.nameTaken(u.Name) {
		return nil, ErrUserNameDuplicate
	}

	cp := *u
	cp.ID = m.next
	su := &storedUser{User: cp}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", cp.CreatedAt, time.Local); err == nil {
		su.createdAt = t
	}
	m.users[cp.ID] = su
	m.next++
	return &cp, nil
}

// CountRegistrationsSince implements Store.
func (m *MemoryStore) CountRegistrationsSince(_ context.Context, ip string, since time.Time) (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var n int64
	for _, su := range m.users {
		if su.RegIP == ip && !su.createdAt.Before(since) {
			n++
		}
	}
	return n, nil
}

// PhoneExists implements Store.
func (m *MemoryStore) PhoneExists(_ context.Context, phone string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, su := range m.users {
		if su.Phone == phone {
			return true, nil
		}
	}
	return false, nil
}

// EmailExists implements Store.
func (m *MemoryStore) EmailExists(_ context.Context, email string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, su := range m.users {
		if su.Email == email {
			return true, nil
		}
	}
	return false, nil
}

func (m *MemoryStore) nameTaken(name string) bool {
	for _, su := range m.users {
		if su.Name == name {
			return true
		}
	}
	return false
}

// Snapshot returns a defensive copy of every stored member, for test
// assertions.
func (m *MemoryStore) Snapshot() []User {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]User, 0, len(m.users))
	for _, su := range m.users {
		out = append(out, su.User)
	}
	return out
}
