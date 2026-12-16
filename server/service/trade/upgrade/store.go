package upgrade

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// Store is the persistence boundary for the upgrade transaction. A GORM
// adapter implements it in production (owning the single DB transaction that
// v11 GroupUpgradeService::upgrade wraps in Db::transaction); MemoryStore backs
// tests and local dev. The store must run the points deduction (through the
// injected Ledger) and the grant (user.vip_end_at extension + user_group_map
// row) as one atomic unit, so a ledger failure rolls the grant back and a grant
// failure rolls the deduction back — the in-memory analogue of the single DB
// transaction.
type Store interface {
	// Upgrade runs the atomic upgrade transaction for a validated request. It
	// must, in order:
	//
	//  1. when req.Points > 0, deduct -req.Points through ledger.Record with
	//     the group-upgrade idempotency key (req.IdempotencyKey, the client
	//     key; the 18-domain ledger prefixes biz type + uid). A replay of an
	//     already-committed key must return the user's current vip_end_at with
	//     Replayed=true and perform no grant; a ledger failure
	//     (points_insufficient_balance / not_found) must return verbatim with
	//     no state change;
	//
	//  2. on a fresh deduction (or req.Points == 0) extend user.vip_end_at via
	//     ExtendVipEndAt (顺延, never reset) and ensure the user_group_map row
	//     exists, returning the new vip_end_at. A user row that is gone returns
	//     ErrNotFound (not_found 404).
	Upgrade(ctx context.Context, req UpgradeRequest, ledger Ledger) (UpgradeOutcome, error)
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Upgrade
// holds the store lock for its whole body, so the ledger deduction and the
// grant run atomically and a ledger failure reverts nothing — the in-memory
// analogue of the adapter's single DB transaction (and what makes two
// concurrent same-key upgrades yield exactly one deduction and one grant).
type MemoryStore struct {
	mu       sync.Mutex
	users    map[int64]*time.Time  // user_id -> vip_end_at (key present = row exists, nil = NULL)
	groupMap map[int64]map[int]int // user_id -> group_id -> sort
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:    make(map[int64]*time.Time),
		groupMap: make(map[int64]map[int]int),
	}
}

// SeedUser registers a user row with the given vip_end_at (nil = NULL). It is
// a test/dev helper for pre-seeding the user / user_group_map state.
func (m *MemoryStore) SeedUser(userID int64, vipEndAt *time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[userID] = cloneTime(vipEndAt)
}

// VipEndAt returns the stored vip_end_at for userID and whether the user row
// exists, for test assertions.
func (m *MemoryStore) VipEndAt(userID int64) (*time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.users[userID]
	if !ok {
		return nil, false
	}
	return cloneTime(v), true
}

// GroupIDs returns the mapped group ids for userID in no guaranteed order, for
// test assertions.
func (m *MemoryStore) GroupIDs(userID int64) []int {
	m.mu.Lock()
	defer m.mu.Unlock()
	mp := m.groupMap[userID]
	out := make([]int, 0, len(mp))
	for g := range mp {
		out = append(out, g)
	}
	return out
}

// Upgrade implements Store.
func (m *MemoryStore) Upgrade(ctx context.Context, req UpgradeRequest, ledger Ledger) (UpgradeOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := UpgradeOutcome{Points: req.Points}

	if req.Points > 0 {
		rec, err := ledger.Record(ctx, req.UserID, BizTypeGroupUpgrade,
			req.IdempotencyKey, -req.Points, strconv.Itoa(req.GroupID),
			LedgerRemark(req.Duration, false))
		if err != nil {
			return UpgradeOutcome{}, err
		}
		out.LedgerID = rec.ID
		out.Replayed = rec.Replayed
		if rec.Replayed {
			cur, ok := m.users[req.UserID]
			if !ok {
				// A replayed key implies the original commit succeeded, so the
				// user existed then; gone now is a data inconsistency.
				return UpgradeOutcome{}, ErrNotFound
			}
			if cur != nil {
				out.VipEndAt = *cur
			}
			return out, nil
		}
	}

	vip, err := m.applyGrant(req.UserID, req.GroupID, req.Days, req.Now)
	if err != nil {
		return UpgradeOutcome{}, err
	}
	out.VipEndAt = vip
	return out, nil
}

// applyGrant mirrors v11 GroupUpgradeService::applyGrant: read the current
// vip_end_at, extend it (顺延) by days from ExtendVipEndAt, write it back
// (a missing user row → ErrNotFound), and ensure the user_group_map row exists
// (appending with sort = max(sort)+1). Callers must hold m.mu.
func (m *MemoryStore) applyGrant(userID int64, groupID int, days int, now time.Time) (time.Time, error) {
	cur, ok := m.users[userID]
	if !ok {
		return time.Time{}, ErrNotFound
	}

	newVip := ExtendVipEndAt(cur, days, now)
	m.users[userID] = &newVip

	mp, ok := m.groupMap[userID]
	if !ok {
		mp = make(map[int]int)
		m.groupMap[userID] = mp
	}
	if _, exists := mp[groupID]; !exists {
		maxSort := 0
		for _, s := range mp {
			if s > maxSort {
				maxSort = s
			}
		}
		mp[groupID] = maxSort + 1
	}

	return newVip, nil
}

// cloneTime returns a defensive copy of t (nil stays nil).
func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}
