package order

import (
	"context"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Insert is
// mutex-guarded and enforces the uk_code uniqueness invariant, so it faithfully
// models the conditional `WHERE code=?`/unique-index collision that the
// service's retry loop relies on.
type MemoryStore struct {
	mu     sync.Mutex
	rows   map[string]*Order // code -> row
	nextID int64
	now    func() time.Time
}

// NewMemoryStore returns an in-memory store seeded with the given rows (keyed
// by code; a duplicate seed code is last-wins, mirroring uk_code). The next
// assigned id is one past the largest seed id.
func NewMemoryStore(seed ...Order) *MemoryStore {
	m := &MemoryStore{rows: make(map[string]*Order, len(seed)), now: time.Now}
	for _, o := range seed {
		if o.ID > m.nextID {
			m.nextID = o.ID
		}
		cp := o
		m.rows[o.Code] = &cp
	}
	return m
}

// Insert implements Store. It returns ErrCodeCollision when a row with the
// same code already exists, so the service retries with a fresh candidate.
func (m *MemoryStore) Insert(_ context.Context, req InsertRequest) (*Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.rows[req.Code]; exists {
		return nil, ErrCodeCollision
	}
	m.nextID++
	row := &Order{
		ID:        m.nextID,
		UserID:    req.UserID,
		Status:    StatusPending,
		Code:      req.Code,
		Price:     req.Price,
		Points:    req.Points,
		PayType:   req.PayType,
		CreatedAt: m.now(),
	}
	m.rows[req.Code] = row
	return copyOrder(row), nil
}

// FindByCode implements Store: the caller's own row by code; a code that does
// not exist or belongs to another member reports found=false.
func (m *MemoryStore) FindByCode(_ context.Context, code string, userID int64) (*Order, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.rows[code]
	if !ok || o.UserID != userID {
		return nil, false, nil
	}
	return copyOrder(o), true, nil
}

// Snapshot returns a defensive copy of every stored row, for test assertions.
// Rows are returned in no guaranteed order.
func (m *MemoryStore) Snapshot() []Order {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Order, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, *r)
	}
	return out
}

// Count returns the number of stored rows.
func (m *MemoryStore) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

func copyOrder(o *Order) *Order {
	if o == nil {
		return nil
	}
	cp := *o
	return &cp
}
