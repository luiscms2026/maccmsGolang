package invite

import (
	"context"
	"strings"
	"sync"
)

// MemoryRepo is an in-memory Repository. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryRepo struct {
	mu   sync.RWMutex
	byID map[uint32]*User
}

// NewMemoryRepo returns an in-memory repository seeded with the given members.
func NewMemoryRepo(seed ...User) *MemoryRepo {
	m := &MemoryRepo{byID: make(map[uint32]*User, len(seed))}
	for _, u := range seed {
		m.insert(u)
	}
	return m
}

func (m *MemoryRepo) insert(u User) {
	cp := u
	m.byID[cp.ID] = &cp
}

// FindByInviteCode implements Repository. It matches case-insensitively to
// approximate the member table's utf8mb4_0900_ai_ci collation for the ASCII
// invite-code alphabet; accent folding and ignorable-character equivalences
// belong to the production GORM adapter, not this test double (CodeMatches is
// the security gate for those edges).
func (m *MemoryRepo) FindByInviteCode(_ context.Context, code string) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, u := range m.byID {
		if strings.EqualFold(u.InviteCode, code) {
			cp := *u
			return &cp, nil
		}
	}
	return nil, nil
}

// FindByID implements Repository.
func (m *MemoryRepo) FindByID(_ context.Context, id uint32) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byID[id]
	if !ok {
		return nil, nil
	}
	cp := *u
	return &cp, nil
}
