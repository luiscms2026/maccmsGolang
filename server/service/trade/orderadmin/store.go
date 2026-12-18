package orderadmin

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Every
// read/write holds the store lock for its whole body, so a list never observes
// a half-applied delete.
type MemoryStore struct {
	mu     sync.Mutex
	rows   map[int64]*Order
	nextID int64
}

// NewMemoryStore returns an empty in-memory store. Seed populates it for
// tests.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int64]*Order)}
}

var _ Store = (*MemoryStore)(nil)

// Seed inserts or replaces an order row (test/dev helper).
func (m *MemoryStore) Seed(o Order) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o.ID > m.nextID {
		m.nextID = o.ID
	}
	cp := o
	cp.Remarks = cloneMap(o.Remarks)
	if o.PaidAt != nil {
		t := *o.PaidAt
		cp.PaidAt = &t
	}
	m.rows[o.ID] = &cp
}

// ListAdmin implements Store: all rows matching f, ordered `id desc`.
func (m *MemoryStore) ListAdmin(_ context.Context, f Filter, page, perPage int) ([]Order, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []Order
	for _, o := range m.rows {
		if !matchFilter(o, f) {
			continue
		}
		all = append(all, *copyOrder(o))
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ID > all[j].ID })
	total := int64(len(all))
	return pageSlice(all, page, perPage), total, nil
}

// FindAdmin implements Store.
func (m *MemoryStore) FindAdmin(_ context.Context, id int64) (*Order, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.rows[id]
	if !ok {
		return nil, false, nil
	}
	return copyOrder(o), true, nil
}

// DeleteMany implements Store: hard-delete the given ids, return the actual
// deleted count (missing ids ignored).
func (m *MemoryStore) DeleteMany(_ context.Context, ids []int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			n++
		}
	}
	return n, nil
}

// DeleteAll implements Store: hard-delete every row, return the deleted count.
func (m *MemoryStore) DeleteAll(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := int64(len(m.rows))
	m.rows = make(map[int64]*Order)
	return n, nil
}

// matchFilter applies the same filter semantics as the GORM adapter. The date
// boundaries are interpreted as the day's [00:00:00, 23:59:59] inclusive
// window (v11 appends the time-of-day before comparing); the service already
// validated the dates parse, so a parse failure here (a direct store caller
// with a bad date) degrades to "no date filter".
func matchFilter(o *Order, f Filter) bool {
	if f.Status != nil && o.Status != *f.Status {
		return false
	}
	if f.PayType != "" && o.PayType != f.PayType {
		return false
	}
	if f.UserID != 0 && o.UserID != f.UserID {
		return false
	}
	if f.Code != "" && !strings.Contains(o.Code, f.Code) {
		return false
	}
	if f.StartDate != "" {
		start, err := time.Parse("2006-01-02", f.StartDate)
		if err == nil && o.CreatedAt.Before(start) {
			return false
		}
	}
	if f.EndDate != "" {
		end, err := time.Parse("2006-01-02", f.EndDate)
		if err == nil {
			nextDay := end.AddDate(0, 0, 1)
			if !o.CreatedAt.Before(nextDay) {
				return false
			}
		}
	}
	return true
}

func pageSlice(all []Order, page, perPage int) []Order {
	start := (page - 1) * perPage
	if start >= len(all) {
		return []Order{}
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	return all[start:end]
}

func copyOrder(o *Order) *Order {
	if o == nil {
		return nil
	}
	cp := *o
	cp.Remarks = cloneMap(o.Remarks)
	if o.PaidAt != nil {
		t := *o.PaidAt
		cp.PaidAt = &t
	}
	return &cp
}

func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
