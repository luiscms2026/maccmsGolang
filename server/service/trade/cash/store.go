package cash

import (
	"context"
	"errors"
	"sort"
	"strings"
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

// ListOwn implements Store: the member's own rows newest-first, paginated
// (v11 listOwn). Only rows whose user_id equals userID are returned.
func (m *MemoryStore) ListOwn(_ context.Context, userID int64, page, perPage int) ([]*Cash, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]*Cash, 0, len(m.rows))
	for _, c := range m.rows {
		if c.UserID == userID {
			rows = append(rows, copyCash(c))
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return paginate(rows, page, perPage), int64(len(rows)), nil
}

// List implements Store: the admin list, filtered and newest-first (v11
// adminList). The status filter drives the v11 idx_status_time access path;
// user_id and keyword (bank_no substring) are optional.
func (m *MemoryStore) List(_ context.Context, f ListFilter, page, perPage int) ([]*Cash, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := make([]*Cash, 0, len(m.rows))
	for _, c := range m.rows {
		if f.Status != nil && c.Status != *f.Status {
			continue
		}
		if f.UserID != nil && c.UserID != *f.UserID {
			continue
		}
		if f.Keyword != "" && !strings.Contains(c.BankNo, f.Keyword) {
			continue
		}
		rows = append(rows, copyCash(c))
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return paginate(rows, page, perPage), int64(len(rows)), nil
}

// ShowOwn implements Store: one of the member's own rows, or found=false when
// the id is missing or belongs to another member (v11 showOwn merged 404).
func (m *MemoryStore) ShowOwn(_ context.Context, id, userID int64) (*Cash, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.rows[id]
	if !ok || c.UserID != userID {
		return nil, false, nil
	}
	return copyCash(c), true, nil
}

// BatchApprove implements Store: per-id approve in input order (duplicates
// collapsed), reusing the single-row status=0 conditional update + settleFrozen.
// A row that already left status=0 — or does not exist — is skipped and never
// re-settled; any other error fails the batch immediately (v11 approveMany).
func (m *MemoryStore) BatchApprove(ctx context.Context, ids []int64, adminID int64, ledger Ledger) (BatchResult, error) {
	var res BatchResult
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if _, err := m.Approve(ctx, id, adminID, ledger); err != nil {
			if errors.Is(err, ErrCashNotPending) || errors.Is(err, ErrNotFound) {
				res.Skipped = append(res.Skipped, id)
				continue
			}
			return BatchResult{}, err
		}
		res.Approved = append(res.Approved, id)
	}
	return res, nil
}

// BatchDelete implements Store: per-id physical delete (v11 deleteRows /
// adminDelete). A still-pending row is deleted through the status=0 gate and
// its frozen points unfrozen; a row that already left status=0 is deleted
// without touching funds — so the race between a batch delete and an
// approve/reject/cancel can never double-return points.
func (m *MemoryStore) BatchDelete(ctx context.Context, ids []int64, ledger Ledger) (int64, error) {
	var deleted int64
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		n, err := m.deleteOne(ctx, id, ledger)
		if err != nil {
			return deleted, err
		}
		deleted += n
	}
	return deleted, nil
}

// deleteOne deletes one row atomically under the store lock: a pending row is
// deleted under the status=0 gate and its frozen points unfrozen (a ledger
// failure restores the row), a non-pending row is deleted without touching
// funds, a missing id deletes nothing. Returns 1 when a row was deleted.
func (m *MemoryStore) deleteOne(ctx context.Context, id int64, ledger Ledger) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.rows[id]
	if !ok {
		return 0, nil
	}
	if c.Status != StatusPending {
		delete(m.rows, id)
		return 1, nil
	}
	delete(m.rows, id)
	if err := ledger.Unfreeze(ctx, c.UserID, c.Points); err != nil {
		m.rows[id] = c // roll the delete back on a ledger failure
		return 0, err
	}
	return 1, nil
}

// normalizePage maps a caller page/perPage to an (offset, limit) pair,
// applying the v11 defaults (page 1, per_page 20) for non-positive inputs.
// Shape validation (422 for out-of-range values) stays with the HTTP adapter.
func normalizePage(page, perPage int) (offset, limit int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return (page - 1) * perPage, perPage
}

// paginate slices an already-sorted row slice to the requested page.
func paginate(rows []*Cash, page, perPage int) []*Cash {
	offset, limit := normalizePage(page, perPage)
	if offset >= len(rows) {
		return nil
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[offset:end]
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
