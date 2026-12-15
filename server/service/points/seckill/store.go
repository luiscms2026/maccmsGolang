package seckill

import (
	"context"
	"sync"
)

// purchaseKey is the composite unique key (seckill_id, user_id) of the
// seckill_user table.
type purchaseKey struct {
	seckillID int64
	userID    int64
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Reserve holds a single lock so the stock decrement and
// the seq allocation are atomic, standing in for the one InnoDB transaction
// the GORM adapter must open around the two layers.
type MemoryStore struct {
	mu        sync.RWMutex
	seckills  map[int64]*Seckill
	purchases map[purchaseKey]map[int]string // seq -> order_code
}

// NewMemoryStore returns an in-memory store seeded with the given seckill
// activities. Seed rows are copied defensively (including the nullable
// StartAt/EndAt time pointers), so later mutation of a seed pointer cannot
// change the stored row.
func NewMemoryStore(seed ...*Seckill) *MemoryStore {
	m := &MemoryStore{
		seckills:  make(map[int64]*Seckill, len(seed)),
		purchases: make(map[purchaseKey]map[int]string),
	}
	for _, sk := range seed {
		m.seckills[sk.ID] = cloneSeckill(sk)
	}
	return m
}

// cloneSeckill returns a defensive deep copy of sk, including its nullable
// StartAt/EndAt time pointers. Without the pointer copy, a caller holding the
// original seed pointer (or the *Seckill returned by Find) could mutate the
// stored row's time window through the shared *time.Time, silently changing
// the store's activity state.
func cloneSeckill(sk *Seckill) *Seckill {
	if sk == nil {
		return nil
	}
	cp := *sk
	if sk.StartAt != nil {
		t := *sk.StartAt
		cp.StartAt = &t
	}
	if sk.EndAt != nil {
		t := *sk.EndAt
		cp.EndAt = &t
	}
	return &cp
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int64) (*Seckill, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sk, ok := m.seckills[id]
	if !ok {
		return nil, false, nil
	}
	return cloneSeckill(sk), true, nil
}

// CountPurchases implements Store.
func (m *MemoryStore) CountPurchases(_ context.Context, seckillID, userID int64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.purchases[purchaseKey{seckillID, userID}]), nil
}

// Reserve implements Store. It applies the conditional stock decrement and the
// per-user seq allocation atomically under one lock; the stock increment is
// rolled back (i.e. not performed) when the seq allocation fails.
func (m *MemoryStore) Reserve(_ context.Context, seckillID, userID int64, perUser int, orderCode string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sk, ok := m.seckills[seckillID]
	if !ok {
		return 0, ErrSeckillNotFound
	}
	if !CanSell(sk.Sold, sk.Total) {
		return 0, ErrSeckillSoldOut
	}

	key := purchaseKey{seckillID, userID}
	slots := m.purchases[key]
	used := make([]int, 0, len(slots))
	for seq := range slots {
		used = append(used, seq)
	}
	seq, ok := NextSeq(used, perUser)
	if !ok {
		return 0, ErrSeckillLimitExceeded
	}

	if slots == nil {
		slots = make(map[int]string, perUser)
		m.purchases[key] = slots
	}
	slots[seq] = orderCode
	sk.Sold++

	return seq, nil
}

// Seq returns the order code recorded for (seckillID, userID, seq), or "" if
// no such purchase row exists. It is a test/dev helper.
func (m *MemoryStore) Seq(seckillID, userID int64, seq int) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.purchases[purchaseKey{seckillID, userID}][seq]
}

// Sold returns the current sold count of a seckill activity (test/dev helper).
func (m *MemoryStore) Sold(seckillID int64) (int64, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sk, ok := m.seckills[seckillID]
	if !ok {
		return 0, false
	}
	return sk.Sold, true
}
