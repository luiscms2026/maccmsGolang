package profileedit

import (
	"context"
	"errors"
	"sync"
)

// Store is the persistence boundary for the profile-edit slice (the `user`
// table). A GORM adapter implements it in production; MemoryStore backs tests
// and local development. Update must apply only the validated attributes to
// the row with id userID and stamp updated_at (v11 updateProfile sets
// updated_at = now on the single UPDATE); the slice passes only the trimmed,
// validated attribute set and never touches login `name`.
type Store interface {
	Update(ctx context.Context, userID uint32, attrs map[string]string) error
}

// SeedUser is one member row used to seed the memory store.
type SeedUser struct {
	ID       uint32
	NickName string
	QQ       string
	Email    string
	Phone    string
	Question string
	Answer   string
}

// memoryRow is the subset of the user table the profile-edit slice writes.
type memoryRow struct {
	NickName string
	QQ       string
	Email    string
	Phone    string
	Question string
	Answer   string
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu         sync.RWMutex
	rows       map[uint32]*memoryRow
	failUpdate error // test hook: when non-nil, Update returns it
}

// NewMemoryStore returns a store seeded with the given rows.
func NewMemoryStore(seed ...SeedUser) *MemoryStore {
	m := &MemoryStore{rows: make(map[uint32]*memoryRow, len(seed))}
	for _, u := range seed {
		m.rows[u.ID] = &memoryRow{
			NickName: u.NickName,
			QQ:       u.QQ,
			Email:    u.Email,
			Phone:    u.Phone,
			Question: u.Question,
			Answer:   u.Answer,
		}
	}
	return m
}

// FailUpdate makes Update return err until cleared with err == nil. It is the
// fault-injection hook: with it armed, UpdateProfile returns the injected error
// and leaves the stored row unchanged.
func (m *MemoryStore) FailUpdate(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failUpdate = err
}

// Update implements Store. It applies only the keys present in attrs, leaving
// the rest untouched (partial update). The row is created if absent (mirroring
// a valid UPDATE on an existing member; the slice is only ever called with an
// authenticated user id).
func (m *MemoryStore) Update(_ context.Context, userID uint32, attrs map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failUpdate != nil {
		return m.failUpdate
	}
	row := m.rows[userID]
	if row == nil {
		row = &memoryRow{}
		m.rows[userID] = row
	}
	for k, v := range attrs {
		switch k {
		case KeyNickName:
			row.NickName = v
		case KeyQQ:
			row.QQ = v
		case KeyEmail:
			row.Email = v
		case KeyPhone:
			row.Phone = v
		case KeyQuestion:
			row.Question = v
		case KeyAnswer:
			row.Answer = v
		}
	}
	return nil
}

// Snapshot returns a defensive copy of every row for test assertions.
func (m *MemoryStore) Snapshot() map[uint32]SeedUser {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[uint32]SeedUser, len(m.rows))
	for id, r := range m.rows {
		out[id] = SeedUser{
			ID:       id,
			NickName: r.NickName,
			QQ:       r.QQ,
			Email:    r.Email,
			Phone:    r.Phone,
			Question: r.Question,
			Answer:   r.Answer,
		}
	}
	return out
}

var errNotConfigured = errors.New("profileedit: store not configured")

// nilStore is the nil-store fallback: every write fails.
type nilStore struct{}

func (nilStore) Update(_ context.Context, _ uint32, _ map[string]string) error {
	return errNotConfigured
}
