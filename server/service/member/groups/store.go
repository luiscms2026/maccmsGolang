package groups

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/vip"
)

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It mirrors the SQL semantics of the `user_group_map` and
// `user` tables just enough for the validity slice: a user's mapped group ids
// (ordered), its vip_end_at (nil = NULL), and whether the user row exists (so
// an orphan user_group_map row can be modeled).
type MemoryStore struct {
	mu     sync.RWMutex
	users  map[uint32]struct{}
	mapped map[uint32][]uint16
	vipEnd map[uint32]time.Time
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:  make(map[uint32]struct{}),
		mapped: make(map[uint32][]uint16),
		vipEnd: make(map[uint32]time.Time),
	}
}

// SetUser marks the user row as present (exists=true) or absent (exists=false).
// A user_group_map row (SetMapping) does not create a user row, so a mapping
// without a matching SetUser models the orphan case that v11's expire-vip
// join against the `user` table skips.
func (m *MemoryStore) SetUser(userID uint32, exists bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if exists {
		m.users[userID] = struct{}{}
	} else {
		delete(m.users, userID)
	}
}

// UserExists implements the optional UserExistence capability: it reports
// whether the user row is present (v11 `user` table).
func (m *MemoryStore) UserExists(_ context.Context, userID uint32) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.users[userID]
	return ok, nil
}

// SetMapping records the user's mapped group ids (storage order). Pass nil or
// an empty slice to clear the user's mappings.
func (m *MemoryStore) SetMapping(userID uint32, groupIDs []uint16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(groupIDs) == 0 {
		delete(m.mapped, userID)
		return
	}
	cp := make([]uint16, len(groupIDs))
	copy(cp, groupIDs)
	m.mapped[userID] = cp
}

// SetVipEndAt records the user's vip_end_at and implies the user row exists
// (a vip_end_at can only be set on an existing user). A zero time is recorded
// as "not set" (NULL).
func (m *MemoryStore) SetVipEndAt(userID uint32, vipEndAt time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[userID] = struct{}{}
	if vipEndAt.IsZero() {
		delete(m.vipEnd, userID)
		return
	}
	m.vipEnd[userID] = vipEndAt
}

// MappedGroupIDs implements Store. It returns nil for an unknown user, which
// the service treats as "no mappings".
func (m *MemoryStore) MappedGroupIDs(_ context.Context, userID uint32) ([]uint16, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := m.mapped[userID]
	if len(ids) == 0 {
		return nil, nil
	}
	cp := make([]uint16, len(ids))
	copy(cp, ids)
	return cp, nil
}

// VipEndAt implements Store.
func (m *MemoryStore) VipEndAt(_ context.Context, userID uint32) (*time.Time, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.vipEnd[userID]
	if !ok {
		return nil, nil
	}
	cp := t
	return &cp, nil
}

// PaidMappedUserIDs implements Store. It returns the distinct user ids that
// have at least one paid mapping, sorted ascending for determinism (the SQL
// WHERE clause is order-insensitive).
func (m *MemoryStore) PaidMappedUserIDs(_ context.Context) ([]uint32, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]uint32, 0)
	for userID, ids := range m.mapped {
		for _, gid := range ids {
			if gid > vip.DefaultGroupID {
				result = append(result, userID)
				break
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

// DeletePaidMappings implements Store. It removes, for each given user id, the
// paid mappings (group_id > vip.DefaultGroupID) while keeping free ones, and
// returns the number of rows removed. Repeating the call removes nothing more
// (idempotent), matching the SQL DELETE of the same predicate.
func (m *MemoryStore) DeletePaidMappings(_ context.Context, userIDs []uint32) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var deleted int64
	for _, userID := range userIDs {
		ids := m.mapped[userID]
		kept := make([]uint16, 0, len(ids))
		for _, gid := range ids {
			if gid > vip.DefaultGroupID {
				deleted++
			} else {
				kept = append(kept, gid)
			}
		}
		if len(kept) == 0 {
			delete(m.mapped, userID)
		} else {
			m.mapped[userID] = kept
		}
	}
	return deleted, nil
}
