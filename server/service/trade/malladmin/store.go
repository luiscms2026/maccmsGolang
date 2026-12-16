package malladmin

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Every
// write holds the store lock for its whole body, so the conditional
// update / insert / delete are atomic — the in-memory analogue of the
// adapter's single DB transaction.
type MemoryStore struct {
	mu        sync.Mutex
	goods     map[int64]*Goods
	orders    map[int64]*Order
	nextGoods int64
	nextOrder int64
	groups    map[int64]bool // groupID -> enabled, for the vip ext lookup
}

// NewMemoryStore returns an empty in-memory store. SeedGoods / SeedOrder /
// SeedGroup populate it for tests.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		goods:  make(map[int64]*Goods),
		orders: make(map[int64]*Order),
		groups: make(map[int64]bool),
	}
}

var _ Store = (*MemoryStore)(nil)

// SeedGoods inserts or replaces a goods row (test/dev helper).
func (m *MemoryStore) SeedGoods(g Goods) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if g.ID > m.nextGoods {
		m.nextGoods = g.ID
	}
	cp := g
	cp.Ext = cloneMap(g.Ext)
	m.goods[g.ID] = &cp
}

// SeedOrder inserts or replaces an order row (test/dev helper).
func (m *MemoryStore) SeedOrder(o Order) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o.ID > m.nextOrder {
		m.nextOrder = o.ID
	}
	cp := o
	cp.Snapshot = cloneMap(o.Snapshot)
	cp.Delivery = cloneMap(o.Delivery)
	if o.CompletedAt != nil {
		t := *o.CompletedAt
		cp.CompletedAt = &t
	}
	m.orders[o.ID] = &cp
}

// SeedGroup marks a user_group id as enabled/disabled for the vip ext lookup
// (test/dev helper).
func (m *MemoryStore) SeedGroup(groupID int64, enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.groups[groupID] = enabled
}

// GroupEnabled implements the GroupLookup through the Store (vip ext
// validation): a group not seeded is treated as disabled, mirroring the v11
// `user_group WHERE id=? AND status=1` miss.
func (m *MemoryStore) GroupEnabled(_ context.Context, groupID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.groups[groupID], nil
}

// GoodsFind implements Store.
func (m *MemoryStore) GoodsFind(_ context.Context, id int64) (*Goods, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.goods[id]
	if !ok {
		return nil, false, nil
	}
	return copyGoods(g), true, nil
}

// GoodsCreate implements Store: assign the next id and insert.
func (m *MemoryStore) GoodsCreate(_ context.Context, in GoodsInput, now time.Time) (*Goods, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextGoods++
	g := &Goods{
		ID:        m.nextGoods,
		Name:      in.Name,
		Type:      in.Type,
		Points:    in.Points,
		Stock:     in.Stock,
		Sort:      in.Sort,
		Status:    in.Status,
		Ext:       cloneMap(in.Ext),
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.goods[g.ID] = g
	return copyGoods(g), nil
}

// GoodsUpdate implements Store: full-replace an existing row (found=false when
// the id is missing).
func (m *MemoryStore) GoodsUpdate(_ context.Context, id int64, in GoodsInput, now time.Time) (*Goods, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.goods[id]
	if !ok {
		return nil, false, nil
	}
	g.Name = in.Name
	g.Type = in.Type
	g.Points = in.Points
	g.Stock = in.Stock
	g.Sort = in.Sort
	g.Status = in.Status
	g.Ext = cloneMap(in.Ext)
	g.UpdatedAt = now
	return copyGoods(g), true, nil
}

// GoodsDelete implements Store: hard-delete a row, refusing a referenced row
// (ErrGoodsInUse) and a missing id (ErrNotFound). The check runs under the
// store lock, so the existence/reference/delete sequence is atomic.
func (m *MemoryStore) GoodsDelete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.goods[id]; !ok {
		return ErrNotFound
	}
	for _, o := range m.orders {
		if o.GoodsID == id {
			return ErrGoodsInUse
		}
	}
	delete(m.goods, id)
	return nil
}

// GoodsDeleteMany implements Store: hard-delete the given ids, return the
// actual deleted count.
func (m *MemoryStore) GoodsDeleteMany(_ context.Context, ids []int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, id := range ids {
		if _, ok := m.goods[id]; ok {
			delete(m.goods, id)
			n++
		}
	}
	return n, nil
}

// GoodsListUser implements Store: on-shelf rows ordered `sort asc, id desc`,
// optional type filter.
func (m *MemoryStore) GoodsListUser(_ context.Context, typeFilter string, page, perPage int) ([]Goods, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []Goods
	for _, g := range m.goods {
		if g.Status != StatusOnShelf {
			continue
		}
		if typeFilter != "" && g.Type != typeFilter {
			continue
		}
		all = append(all, *copyGoods(g))
	}
	sortGoods(all)
	total := int64(len(all))
	return pageSliceGoods(all, page, perPage), total, nil
}

// GoodsListAdmin implements Store: all rows ordered `sort asc, id desc`,
// optional status/type/wd filters (wd = literal name substring).
func (m *MemoryStore) GoodsListAdmin(_ context.Context, f GoodsFilter, page, perPage int) ([]Goods, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []Goods
	for _, g := range m.goods {
		if f.Status != nil && g.Status != *f.Status {
			continue
		}
		if f.Type != "" && g.Type != f.Type {
			continue
		}
		if f.Wd != "" && !strings.Contains(g.Name, f.Wd) {
			continue
		}
		all = append(all, *copyGoods(g))
	}
	sortGoods(all)
	total := int64(len(all))
	return pageSliceGoods(all, page, perPage), total, nil
}

// OrderFindOwn implements Store.
func (m *MemoryStore) OrderFindOwn(_ context.Context, id, userID int64) (*Order, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok || o.UserID != userID {
		return nil, false, nil
	}
	return copyOrder(o), true, nil
}

// OrderListOwn implements Store: own orders ordered `id desc`.
func (m *MemoryStore) OrderListOwn(_ context.Context, userID int64, page, perPage int) ([]Order, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []Order
	for _, o := range m.orders {
		if o.UserID != userID {
			continue
		}
		all = append(all, *copyOrder(o))
	}
	sortOrders(all)
	total := int64(len(all))
	return pageSliceOrders(all, page, perPage), total, nil
}

// OrderListAdmin implements Store: all orders ordered `id desc`, optional
// status/user_id filters.
func (m *MemoryStore) OrderListAdmin(_ context.Context, f OrderFilter, page, perPage int) ([]Order, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []Order
	for _, o := range m.orders {
		if f.Status != nil && o.Status != *f.Status {
			continue
		}
		if f.UserID != 0 && o.UserID != f.UserID {
			continue
		}
		all = append(all, *copyOrder(o))
	}
	sortOrders(all)
	total := int64(len(all))
	return pageSliceOrders(all, page, perPage), total, nil
}

// OrderComplete implements Store: conditional update status 0→1. A missing id
// returns ErrNotFound; an existing id whose status != 0 returns
// ErrOrderNotPending (0 affected rows).
func (m *MemoryStore) OrderComplete(_ context.Context, id int64, delivery map[string]any, now time.Time) (*Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok {
		return nil, ErrNotFound
	}
	if o.Status != OrderPending {
		return nil, ErrOrderNotPending
	}
	o.Status = OrderCompleted
	o.Delivery = cloneMap(delivery)
	o.CompletedAt = &now
	return copyOrder(o), nil
}

// —— helpers ——

func sortGoods(g []Goods) {
	sort.SliceStable(g, func(i, j int) bool {
		if g[i].Sort != g[j].Sort {
			return g[i].Sort < g[j].Sort
		}
		return g[i].ID > g[j].ID
	})
}

func sortOrders(o []Order) {
	sort.SliceStable(o, func(i, j int) bool { return o[i].ID > o[j].ID })
}

func pageSliceGoods(all []Goods, page, perPage int) []Goods {
	start := (page - 1) * perPage
	if start >= len(all) {
		return []Goods{}
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	return all[start:end]
}

func pageSliceOrders(all []Order, page, perPage int) []Order {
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

func copyGoods(g *Goods) *Goods {
	if g == nil {
		return nil
	}
	cp := *g
	cp.Ext = cloneMap(g.Ext)
	return &cp
}

func copyOrder(o *Order) *Order {
	if o == nil {
		return nil
	}
	cp := *o
	cp.Snapshot = cloneMap(o.Snapshot)
	cp.Delivery = cloneMap(o.Delivery)
	if o.CompletedAt != nil {
		t := *o.CompletedAt
		cp.CompletedAt = &t
	}
	return &cp
}
