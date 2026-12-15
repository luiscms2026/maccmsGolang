package mall

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data. Exchange
// holds the store lock for its whole body, so the conditional stock decrement,
// the order insert, the ledger deduction and the delivery are atomic — the
// in-memory analogue of the adapter's single DB transaction, and the reason the
// G5 "exactly one of two concurrent requests wins the last unit" rule is
// testable without storage.
type MemoryStore struct {
	mu          sync.Mutex
	goods       map[int64]*Goods
	points      map[int64]int64
	orders      map[int64]*Order
	nextOrderID int64
	deliver     func(g Goods, quantity int) (map[string]any, error)
}

// NewMemoryStore returns an empty in-memory store whose delivery rules mirror
// the production adapter's defaults: entity stays pending, vip/download_quota
// auto-deliver, and card reports ErrCardStockEmpty until card issuance is
// wired (T47).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		goods:   make(map[int64]*Goods),
		points:  make(map[int64]int64),
		orders:  make(map[int64]*Order),
		deliver: defaultDeliver,
	}
}

// defaultDeliver computes the delivery result from the goods type. The actual
// delivery side-effects (vip extension, card issuance/transfer, download-quota
// accumulation) are not wired in this package; a card goods reports
// ErrCardStockEmpty (empty card pool), matching the v11 failure an empty card
// pool surfaces.
func defaultDeliver(g Goods, quantity int) (map[string]any, error) {
	switch g.Type {
	case TypeEntity:
		return nil, nil
	case TypeVip:
		return map[string]any{"type": "vip"}, nil
	case TypeDownloadQuota:
		return map[string]any{"type": "download_quota", "quantity": quantity}, nil
	case TypeCard:
		return nil, ErrCardStockEmpty
	default:
		// v11 MallOrderService::deliver() returns null for any type other
		// than vip/card/download_quota (including entity), leaving the order
		// pending instead of failing the exchange.
		return nil, nil
	}
}

// SeedGoods inserts or replaces a goods row. It is a test/dev helper for
// pre-seeding the catalogue (stock, points, type, ext, status).
func (m *MemoryStore) SeedGoods(g Goods) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := g
	m.goods[cp.ID] = &cp
}

// SeedUser sets the available points for uid. It is a test/dev helper for
// pre-seeding balances (the value Store.UserPoints reads).
func (m *MemoryStore) SeedUser(uid, points int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.points[uid] = points
}

// Goods implements Store.
func (m *MemoryStore) Goods(_ context.Context, id int64) (Goods, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.goods[id]
	if !ok {
		return Goods{}, ErrGoodsUnavailable
	}
	return *g, nil
}

// UserPoints implements Store.
func (m *MemoryStore) UserPoints(_ context.Context, userID int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.points[userID], nil
}

// Exchange implements Store. Under one lock it runs the four steps of the
// adapter's single transaction, ordered so a delivery fault happens before any
// points move (G5 "积分不扣"):
//
//  1. conditional stock decrement — stock < quantity returns
//     ErrStockInsufficient with OrderWritten=false and writes nothing;
//  2. delivery computation — a fault returns OrderWritten=true and writes
//     nothing, so the ledger is never charged;
//  3. order insert (pending status, immutable snapshot) then the points
//     deduction through the injected ledger; a deduction failure rolls the
//     stock and the order back and reports OrderWritten=true;
//  4. status finalization from the delivery result.
func (m *MemoryStore) Exchange(ctx context.Context, req ExchangeRequest, ledger Ledger) (Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	g, ok := m.goods[req.Goods.ID]
	if !ok {
		return Order{}, &ExchangeError{Err: ErrGoodsUnavailable}
	}
	if g.Stock < int64(req.Quantity) {
		return Order{}, &ExchangeError{Err: ErrStockInsufficient}
	}

	delivery, err := m.deliver(*g, req.Quantity)
	if err != nil {
		return Order{}, &ExchangeError{Err: err, OrderWritten: true}
	}

	g.Stock -= int64(req.Quantity)
	m.nextOrderID++
	order := &Order{
		ID:        m.nextOrderID,
		UserID:    req.UserID,
		GoodsID:   req.Goods.ID,
		GoodsName: req.Goods.Name,
		GoodsType: req.Goods.Type,
		Points:    req.Points,
		Quantity:  req.Quantity,
		Status:    OrderPending,
		Snapshot:  BuildSnapshot(req.Goods),
	}
	m.orders[order.ID] = order

	if req.Points > 0 {
		bizType, bizID, delta, idemKey, remark := LedgerArgs(order.ID, req.Points, req.Goods.Name)
		if err := ledger.Record(ctx, req.UserID, bizType, bizID, delta, idemKey, remark); err != nil {
			g.Stock += int64(req.Quantity)
			delete(m.orders, order.ID)
			return Order{}, &ExchangeError{Err: err, OrderWritten: true}
		}
		m.points[req.UserID] -= req.Points
	}

	order.Status = DeliveryStatus(delivery)
	order.Delivery = delivery
	return *order, nil
}

// RecordFailure implements Store: persist a status=2 failed order for a
// rolled-back exchange (v11 recordFailedOrder). The reason is already truncated
// by Service before this call; the store only writes the row.
func (m *MemoryStore) RecordFailure(_ context.Context, req ExchangeRequest, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextOrderID++
	m.orders[m.nextOrderID] = &Order{
		ID:        m.nextOrderID,
		UserID:    req.UserID,
		GoodsID:   req.Goods.ID,
		GoodsName: req.Goods.Name,
		GoodsType: req.Goods.Type,
		Points:    req.Points,
		Quantity:  req.Quantity,
		Status:    OrderFailed,
		Snapshot:  BuildSnapshot(req.Goods),
		Remarks:   reason,
	}
	return nil
}

// Stock returns the current stock of a goods row, for test assertions.
func (m *MemoryStore) Stock(id int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.goods[id]
	if !ok {
		return 0
	}
	return g.Stock
}

// Points returns the current available points of a user, for test assertions.
func (m *MemoryStore) Points(uid int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.points[uid]
}

// Orders returns a defensive copy of every stored order sorted by id, for test
// assertions.
func (m *MemoryStore) Orders() []Order {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]int64, 0, len(m.orders))
	for id := range m.orders {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]Order, 0, len(ids))
	for _, id := range ids {
		out = append(out, *m.orders[id])
	}
	return out
}
