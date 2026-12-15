package cash

import (
	"context"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Each write
// method holds the store lock for its whole body, so the conditional update and
// the ledger call run atomically and a ledger failure reverts the row change —
// the in-memory analogue of the adapter's single DB transaction.
type MemoryStore struct {
	mu     sync.Mutex
	rows   map[int64]*Cash
	nextID int64
	now    func() time.Time
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is one past the largest seed id.
func NewMemoryStore(seed ...Cash) *MemoryStore {
	m := &MemoryStore{rows: make(map[int64]*Cash, len(seed)), now: time.Now}
	for _, c := range seed {
		if c.ID > m.nextID {
			m.nextID = c.ID
		}
		cp := c
		m.rows[cp.ID] = &cp
	}
	return m
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int64) (*Cash, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.rows[id]
	if !ok {
		return nil, false, nil
	}
	return copyCash(c), true, nil
}

// FindOwn implements Store.
func (m *MemoryStore) FindOwn(_ context.Context, id, userID int64) (*Cash, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.rows[id]
	if !ok || c.UserID != userID {
		return nil, false, nil
	}
	return copyCash(c), true, nil
}

// Apply implements Store: freeze first (a failure writes nothing), then insert
// the pending row. Both happen under the same lock.
func (m *MemoryStore) Apply(ctx context.Context, req ApplyRequest, ledger Ledger) (*Cash, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ledger.Freeze(ctx, req.UserID, req.Points); err != nil {
		return nil, err
	}
	m.nextID++
	row := Cash{
		ID:         m.nextID,
		UserID:     req.UserID,
		Status:     StatusPending,
		Points:     req.Points,
		MoneyCents: req.MoneyCents,
		BankName:   req.BankName,
		BankNo:     req.BankNo,
		PayeeName:  req.PayeeName,
		CreatedAt:  m.now(),
	}
	m.rows[row.ID] = &row
	return copyCash(&row), nil
}

// Approve implements Store: conditional update status 0→1, then settle the
// frozen points; a settle failure reverts the status change (transaction
// rollback).
func (m *MemoryStore) Approve(ctx context.Context, id, adminID int64, ledger Ledger) (*Cash, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.rows[id]
	if !ok || c.Status != StatusPending {
		return nil, ErrCashNotPending
	}

	now := m.now()
	c.Status = StatusPaid
	c.AuditedAt = &now
	c.AuditedBy = adminID

	bizType, idemKey, bizID, remark := SettleArgs(c.ID)
	if err := ledger.SettleFrozen(ctx, c.UserID, bizType, idemKey, c.Points, bizID, remark); err != nil {
		c.Status = StatusPending
		c.AuditedAt = nil
		c.AuditedBy = 0
		return nil, err
	}
	return copyCash(c), nil
}

// Reject implements Store: conditional update status 0→2, then unfreeze the
// points (no ledger entry); an unfreeze failure reverts the status change.
func (m *MemoryStore) Reject(ctx context.Context, id, adminID int64, ledger Ledger) (*Cash, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.rows[id]
	if !ok || c.Status != StatusPending {
		return nil, ErrCashNotPending
	}

	now := m.now()
	c.Status = StatusRejected
	c.AuditedAt = &now
	c.AuditedBy = adminID

	if err := ledger.Unfreeze(ctx, c.UserID, c.Points); err != nil {
		c.Status = StatusPending
		c.AuditedAt = nil
		c.AuditedBy = 0
		return nil, err
	}
	return copyCash(c), nil
}

// Cancel implements Store: conditional update status 0→3 filtered by user_id,
// then unfreeze the points (no ledger entry, no audited_by).
func (m *MemoryStore) Cancel(ctx context.Context, id, userID int64, ledger Ledger) (*Cash, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.rows[id]
	if !ok || c.UserID != userID || c.Status != StatusPending {
		return nil, ErrCashNotPending
	}

	now := m.now()
	c.Status = StatusCanceled
	c.AuditedAt = &now

	if err := ledger.Unfreeze(ctx, c.UserID, c.Points); err != nil {
		c.Status = StatusPending
		c.AuditedAt = nil
		return nil, err
	}
	return copyCash(c), nil
}

// copyCash returns a defensive copy, duplicating the AuditedAt time so a
// caller mutating the result cannot pollute the store.
func copyCash(c *Cash) *Cash {
	if c == nil {
		return nil
	}
	cp := *c
	if c.AuditedAt != nil {
		t := *c.AuditedAt
		cp.AuditedAt = &t
	}
	return &cp
}
