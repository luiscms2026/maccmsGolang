package admin

import (
	"context"
	"sort"
	"sync"
	"time"
)

// storedUser is a member row plus the write-only columns this slice never
// reads back (password hash, portrait, question, answer) kept so the store
// models the full v11 `user` row.
type storedUser struct {
	User
	Password string
	Portrait string
	Question string
	Answer   string
}

// MemoryStore is an in-memory MemberStore + GroupStore. It is intended for
// tests and local development only; it is not shared across processes and must
// not be used to persist real data. It mirrors the `user`, `user_group` and
// `user_group_map` tables just enough for the admin slice: member rows (with
// the write-only password/portrait/question/answer columns), per-user group
// mappings (ordered by sort), and group definition rows.
type MemoryStore struct {
	mu        sync.RWMutex
	users     map[uint32]*storedUser
	mapped    map[uint32][]MappedGroup
	groups    map[uint16]*Group
	nextUser  uint32
	nextGroup uint16
}

// NewMemoryStore returns an empty in-memory store. Seed members/groups with
// SeedUser / SeedGroup before use (the v11 migration always seeds the three
// default groups 1/2/3 first).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:     make(map[uint32]*storedUser),
		mapped:    make(map[uint32][]MappedGroup),
		groups:    make(map[uint16]*Group),
		nextUser:  1,
		nextGroup: 1,
	}
}

// SeedUser inserts an existing member for test setup. It does not enforce name
// uniqueness (the create path owns uk_name).
func (m *MemoryStore) SeedUser(u User) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.ID >= m.nextUser {
		m.nextUser = u.ID + 1
	}
	cp := u
	m.users[u.ID] = &storedUser{User: cp}
}

// SeedGroup inserts an existing group definition for test setup.
func (m *MemoryStore) SeedGroup(g Group) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if g.ID >= m.nextGroup {
		m.nextGroup = g.ID + 1
	}
	cp := g
	m.groups[g.ID] = &cp
}

// SetMapping records the user's mapped group rows (ordered by sort). Pass nil
// or an empty slice to clear.
func (m *MemoryStore) SetMapping(userID uint32, mg []MappedGroup) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(mg) == 0 {
		delete(m.mapped, userID)
		return
	}
	cp := make([]MappedGroup, len(mg))
	copy(cp, mg)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Sort < cp[j].Sort })
	m.mapped[userID] = cp
}

// --- MemberStore ---

// List implements MemberStore.
func (m *MemoryStore) List(_ context.Context) ([]User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, u.User)
	}
	return out, nil
}

// MappedGroups implements MemberStore.
func (m *MemoryStore) MappedGroups(_ context.Context, userIDs []uint32) (map[uint32][]MappedGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[uint32][]MappedGroup, len(userIDs))
	for _, id := range userIDs {
		if mg, ok := m.mapped[id]; ok {
			cp := make([]MappedGroup, len(mg))
			copy(cp, mg)
			out[id] = cp
		}
	}
	return out, nil
}

// Find implements MemberStore.
func (m *MemoryStore) Find(_ context.Context, id uint32) (*User, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[id]
	if !ok {
		return nil, false, nil
	}
	cp := u.User
	return &cp, true, nil
}

// Create implements MemberStore. It rejects a duplicate name (the uk_name
// unique index) and assigns the next id.
func (m *MemoryStore) Create(_ context.Context, u NewUser) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.nameTaken(u.Name) {
		return nil, ErrUserNameDuplicate
	}

	id := m.nextUser
	m.nextUser++
	su := &storedUser{
		User: User{
			ID:        id,
			Name:      u.Name,
			NickName:  u.NickName,
			QQ:        u.QQ,
			Email:     u.Email,
			Phone:     u.Phone,
			Status:    u.Status,
			CreatedAt: u.CreatedAt,
			UpdatedAt: u.UpdatedAt,
		},
		Password: u.Password,
		Portrait: u.Portrait,
		Question: u.Question,
		Answer:   u.Answer,
	}
	m.users[id] = su
	cp := su.User
	return &cp, nil
}

// NameTakenExcluding implements MemberStore.
func (m *MemoryStore) NameTakenExcluding(_ context.Context, name string, excludeID uint32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, u := range m.users {
		if id != excludeID && u.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// UpdateProfile implements MemberStore: writes only the submitted profile
// fields (+ updated_at), leaving absent fields unchanged (partial update).
func (m *MemoryStore) UpdateProfile(_ context.Context, id uint32, p ProfileFields) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return nil
	}
	if p.Name != nil {
		u.Name = *p.Name
	}
	if p.NickName != nil {
		u.NickName = *p.NickName
	}
	if p.QQ != nil {
		u.QQ = *p.QQ
	}
	if p.Email != nil {
		u.Email = *p.Email
	}
	if p.Phone != nil {
		u.Phone = *p.Phone
	}
	if p.Portrait != nil {
		u.Portrait = *p.Portrait
	}
	if p.Question != nil {
		u.Question = *p.Question
	}
	if p.Answer != nil {
		u.Answer = *p.Answer
	}
	u.UpdatedAt = time.Now().Format(DateTimeLayout)
	return nil
}

// UpdateStatus implements MemberStore.
func (m *MemoryStore) UpdateStatus(_ context.Context, id uint32, status uint8) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return nil // absent row: nothing to update (adapter parity with UPDATE 0 rows)
	}
	u.Status = status
	u.UpdatedAt = time.Now().Format(DateTimeLayout)
	return nil
}

// SetGroups implements MemberStore: replaces the user's mappings and (when
// setVIP) the user's vip_end_at.
func (m *MemoryStore) SetGroups(_ context.Context, id uint32, mg []MappedGroup, vipEndAt *time.Time, setVIP bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if setVIP {
		if u, ok := m.users[id]; ok {
			u.VipEndAt = vipEndAt
			u.UpdatedAt = time.Now().Format(DateTimeLayout)
		}
	}
	if len(mg) == 0 {
		delete(m.mapped, id)
		return nil
	}
	cp := make([]MappedGroup, len(mg))
	copy(cp, mg)
	m.mapped[id] = cp
	return nil
}

// SetPassword implements MemberStore.
func (m *MemoryStore) SetPassword(_ context.Context, id uint32, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return nil
	}
	u.Password = hash
	u.UpdatedAt = time.Now().Format(DateTimeLayout)
	return nil
}

// DeleteBatch implements MemberStore: removes the users and their mappings,
// returning the count actually deleted.
func (m *MemoryStore) DeleteBatch(_ context.Context, ids []uint32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted := 0
	for _, id := range ids {
		if _, ok := m.users[id]; !ok {
			continue
		}
		delete(m.users, id)
		delete(m.mapped, id)
		deleted++
	}
	return deleted, nil
}

// ActiveGroupIDs implements MemberStore: the subset of ids present with
// status=1.
func (m *MemoryStore) ActiveGroupIDs(_ context.Context, ids []uint16) (map[uint16]bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[uint16]bool, len(ids))
	for _, id := range ids {
		if g, ok := m.groups[id]; ok && g.Status == 1 {
			out[id] = true
		}
	}
	return out, nil
}

func (m *MemoryStore) nameTaken(name string) bool {
	for _, u := range m.users {
		if u.Name == name {
			return true
		}
	}
	return false
}

// --- GroupStore ---

// ListGroups implements GroupStore.
func (m *MemoryStore) ListGroups(_ context.Context) ([]Group, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Group, 0, len(m.groups))
	for _, g := range m.groups {
		out = append(out, *g)
	}
	return out, nil
}

// FindGroup implements GroupStore.
func (m *MemoryStore) FindGroup(_ context.Context, id uint16) (*Group, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.groups[id]
	if !ok {
		return nil, false, nil
	}
	cp := *g
	return &cp, true, nil
}

// CreateGroup implements GroupStore.
func (m *MemoryStore) CreateGroup(_ context.Context, g Group) (*Group, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextGroup
	m.nextGroup++
	cp := g
	cp.ID = id
	m.groups[id] = &cp
	return &cp, nil
}

// SaveGroup implements GroupStore.
func (m *MemoryStore) SaveGroup(_ context.Context, id uint16, g Group) (*Group, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.groups[id]; !ok {
		return nil, ErrNotFound
	}
	cp := g
	cp.ID = id
	m.groups[id] = &cp
	return &cp, nil
}

// DeleteGroup implements GroupStore: existence check + in-use check +
// delete, atomic under the store lock.
func (m *MemoryStore) DeleteGroup(_ context.Context, id uint16) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.groups[id]; !ok {
		return ErrNotFound
	}
	for _, mg := range m.mapped {
		for _, row := range mg {
			if row.GroupID == id {
				return ErrUserGroupInUse
			}
		}
	}
	delete(m.groups, id)
	return nil
}
