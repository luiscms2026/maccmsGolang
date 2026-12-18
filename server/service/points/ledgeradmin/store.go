package ledgeradmin

import (
	"context"
	"sort"
	"sync"
)

// Store is the persistence boundary for the ledgeradmin slice. A GORM adapter
// implements it in production against the v11 points_log table; MemoryStore
// backs tests and local development. ListLedger must push the filter down
// (the admin ledger spans every user, so it must not page through all rows in
// memory), order `id desc` and paginate, returning the total matching count.
// DeleteLedger deletes ledger rows ONLY — it must never touch user.points /
// points_froze — and returns the number of rows actually deleted (absent ids
// are skipped).
type Store interface {
	// ListLedger returns the points_log rows matching f (user_id / biz_type /
	// commission_level / date range), ordered id desc and paginated, plus the
	// total matching count. Read-only.
	ListLedger(ctx context.Context, f Filter) ([]AdminLedgerItem, int64, error)
	// DeleteLedger physically deletes the given ids, returning the actual
	// number of rows deleted (absent ids are ignored). ids == nil means
	// "delete every row" (chunked). It must delete rows only and never change
	// user.points / points_froze.
	DeleteLedger(ctx context.Context, ids []int64) (int64, error)
}

// rawRow is the in-memory representation of one points_log row. typeCol is the
// raw `type` column (v11 default 1; migrated v10 commission rows keep their
// plog_type 4/5/6).
type rawRow struct {
	id           int64
	userID       int64
	delta        int64
	balanceAfter int64
	bizType      string
	bizID        string
	remark       string
	typeCol      int
	createdAt    string
}

// item formats rawRow into the public AdminLedgerItem, deriving the
// commission level from biz_type + biz_id + remark + type.
func (r rawRow) item() AdminLedgerItem {
	return AdminLedgerItem{
		ID:              r.id,
		UserID:          r.userID,
		Delta:           r.delta,
		BalanceAfter:    r.balanceAfter,
		BizType:         r.bizType,
		BizID:           r.bizID,
		Remark:          r.remark,
		CommissionLevel: commissionLevelOf(r.bizType, r.bizID, r.remark, r.typeCol),
		CreatedAt:       r.createdAt,
	}
}

// matchFilter applies the same filter semantics as the GORM adapter. The date
// boundaries are the inclusive [start 00:00:00, end 23:59:59] created_at
// window, compared lexicographically on the normalized "Y-m-d H:i:s" literal
// (the service already validated the dates parse, so a bad date here degrades
// to "no date filter").
func matchFilter(r rawRow, f Filter) bool {
	if f.UserID != nil && r.userID != *f.UserID {
		return false
	}
	if f.BizType != "" && r.bizType != f.BizType {
		return false
	}
	if f.CommissionLevel != nil {
		lvl := commissionLevelOf(r.bizType, r.bizID, r.remark, r.typeCol)
		if lvl == nil || *lvl != *f.CommissionLevel {
			return false
		}
	}
	if f.StartDate != "" {
		lo := f.StartDate + " 00:00:00"
		hi := f.EndDate + " 23:59:59"
		if r.createdAt < lo || r.createdAt > hi {
			return false
		}
	}
	return true
}

// SeedRow is a test/dev seed descriptor for one points_log row. Type is the
// raw `type` column (default 1 when 0); set it to 4/5/6 to seed a migrated
// v10 commission row whose level is read from type.
type SeedRow struct {
	ID           int64
	UserID       int64
	Delta        int64
	BalanceAfter int64
	BizType      string
	BizID        string
	Remark       string
	Type         int
	CreatedAt    string // Y-m-d H:i:s
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Every
// read/write holds the store lock for its whole body, so a list never observes
// a half-applied delete. The listErr/deleteErr fields inject failures for the
// fault-injection tests.
type MemoryStore struct {
	mu     sync.Mutex
	rows   map[int64]rawRow
	nextID int64

	// Fault injection (test-only). When non-nil, the matching method returns
	// this error instead of doing its work (and deletes nothing).
	listErr   error
	deleteErr error
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int64]rawRow)}
}

var _ Store = (*MemoryStore)(nil)

// Seed inserts or replaces one points_log row (test/dev helper).
func (m *MemoryStore) Seed(r SeedRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.ID > m.nextID {
		m.nextID = r.ID + 1
	}
	typeCol := r.Type
	if typeCol == 0 {
		typeCol = 1
	}
	m.rows[r.ID] = rawRow{
		id:           r.ID,
		userID:       r.UserID,
		delta:        r.Delta,
		balanceAfter: r.BalanceAfter,
		bizType:      r.BizType,
		bizID:        r.BizID,
		remark:       r.Remark,
		typeCol:      typeCol,
		createdAt:    r.CreatedAt,
	}
}

// ListLedger implements Store: all rows matching f, ordered id desc and
// paginated, plus the total matching count.
func (m *MemoryStore) ListLedger(_ context.Context, f Filter) ([]AdminLedgerItem, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, 0, m.listErr
	}

	matched := make([]rawRow, 0, len(m.rows))
	for _, r := range m.rows {
		if matchFilter(r, f) {
			matched = append(matched, r)
		}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].id > matched[j].id })

	total := int64(len(matched))
	page := pageSlice(matched, f.Page, f.PerPage)
	items := make([]AdminLedgerItem, 0, len(page))
	for _, r := range page {
		items = append(items, r.item())
	}
	return items, total, nil
}

// DeleteLedger implements Store: delete the given ids (nil = every row),
// returning the actual deleted count. It never touches any account state — the
// memory store has no user table, mirroring the fact that the ledger delete is
// a pure points_log operation.
func (m *MemoryStore) DeleteLedger(_ context.Context, ids []int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deleteErr != nil {
		return 0, m.deleteErr
	}
	if ids == nil {
		n := int64(len(m.rows))
		m.rows = make(map[int64]rawRow)
		return n, nil
	}
	var n int64
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			n++
		}
	}
	return n, nil
}

// RowCount returns the number of persisted rows (test assertion helper).
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// pageSlice returns the 1-based page slice of rows (already ordered id desc),
// or an empty slice when the page is past the end.
func pageSlice(rows []rawRow, page, perPage int) []rawRow {
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []rawRow{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}
