package malladmin

import (
	"context"
	"time"
)

// Store is the persistence boundary for the malladmin slice. A GORM adapter
// implements it in production; MemoryStore backs the tests. It owns the raw
// mall_goods / mall_order reads and writes plus the two lookups the goods
// validation needs (vip user_group existence). All filtering/ordering/
// pagination semantics described here are the v11 facts the adapter must honor
// (e.g. goods ordered `sort asc, id desc`, orders ordered `id desc`).
type Store interface {
	// ——— goods ———
	GoodsFind(ctx context.Context, id int64) (*Goods, bool, error)
	GoodsCreate(ctx context.Context, in GoodsInput, now time.Time) (*Goods, error)
	// GoodsUpdate full-replaces a goods row; found=false means the id does not
	// exist (v11 assertExists → 404).
	GoodsUpdate(ctx context.Context, id int64, in GoodsInput, now time.Time) (*Goods, bool, error)
	// GoodsDelete hard-deletes a row. It returns ErrNotFound when the id does
	// not exist and ErrGoodsInUse when the row is still referenced by at least
	// one mall_order (goods_id). The existence + reference + delete steps are
	// atomic (the GORM adapter runs them in one transaction).
	GoodsDelete(ctx context.Context, id int64) error
	// GoodsDeleteMany hard-deletes the given ids and returns the actual number
	// of deleted rows (missing ids are ignored, no 404).
	GoodsDeleteMany(ctx context.Context, ids []int64) (int64, error)
	// GoodsListUser lists on-shelf goods (status=1) ordered `sort asc, id desc`,
	// optionally filtered by type. Returns the page and the total count.
	GoodsListUser(ctx context.Context, typeFilter string, page, perPage int) ([]Goods, int64, error)
	// GoodsListAdmin lists goods (all statuses) ordered `sort asc, id desc`,
	// filtered by the optional status/type/wd keys.
	GoodsListAdmin(ctx context.Context, f GoodsFilter, page, perPage int) ([]Goods, int64, error)
	// GroupEnabled reports whether a user_group id refers to an enabled paid
	// group (the vip ext existence check, `WHERE id=? AND status=1`).
	GroupEnabled(ctx context.Context, groupID int64) (bool, error)

	// ——— orders ———
	// OrderFindOwn loads an order by id AND user_id (showOwn pre-read). A row
	// that exists for a different user reports found=false (merged semantics).
	OrderFindOwn(ctx context.Context, id, userID int64) (*Order, bool, error)
	// OrderListOwn lists a member's own orders ordered `id desc`.
	OrderListOwn(ctx context.Context, userID int64, page, perPage int) ([]Order, int64, error)
	// OrderListAdmin lists all orders ordered `id desc`, filtered by the
	// optional status/user_id keys.
	OrderListAdmin(ctx context.Context, f OrderFilter, page, perPage int) ([]Order, int64, error)
	// OrderComplete marks an order completed: conditional update
	// `SET status=1, delivery=?, completed_at=? WHERE id=? AND status=0`. It
	// must return ErrNotFound when the id does not exist and
	// ErrOrderNotPending when the row exists but is no longer status=0 (0 rows
	// affected). On success it returns the updated order.
	OrderComplete(ctx context.Context, id int64, delivery map[string]any, now time.Time) (*Order, error)
}

// GoodsService implements the mall goods dictionary CRUD and the two list
// read paths (public on-shelf list, admin filtered list). The vip ext
// user_group existence check goes through Store.GroupEnabled.
type GoodsService struct {
	store Store
}

// NewGoodsService returns a GoodsService backed by store.
func NewGoodsService(store Store) *GoodsService {
	return &GoodsService{store: store}
}

// ListForUser returns the public on-shelf goods list (status=1), mirroring
// MallGoodsService::listForUser: only vip/card/download_quota are accepted as
// the type filter (any other value is ignored, not rejected — v11
// `in_array($type, USER_TYPES)`), ordered `sort asc, id desc`, with the ext
// whitelist applied to each row.
func (s *GoodsService) ListForUser(ctx context.Context, page, perPage int, typeFilter string) (*GoodsPage, error) {
	if err := validatePage(page, perPage); err != nil {
		return nil, err
	}
	if !inStrings(typeFilter, []string{TypeVip, TypeCard, TypeDownloadQuota}) {
		typeFilter = ""
	}
	items, total, err := s.store.GoodsListUser(ctx, typeFilter, page, perPage)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Ext = filterExtForUser(items[i].Type, items[i].Ext)
	}
	return &GoodsPage{Items: items, Total: total}, nil
}

// AdminList returns the admin goods list, mirroring MallGoodsService::adminList
// (optional status/type/wd filters, ordered `sort asc, id desc`). Full ext is
// returned (admin view).
func (s *GoodsService) AdminList(ctx context.Context, f GoodsFilter, page, perPage int) (*GoodsPage, error) {
	if err := validatePage(page, perPage); err != nil {
		return nil, err
	}
	if f.Status != nil && *f.Status != StatusOffShelf && *f.Status != StatusOnShelf {
		return nil, ErrValidationFailed
	}
	if f.Type != "" && !inStrings(f.Type, goodsTypes) {
		return nil, ErrValidationFailed
	}
	items, total, err := s.store.GoodsListAdmin(ctx, f, page, perPage)
	if err != nil {
		return nil, err
	}
	return &GoodsPage{Items: items, Total: total}, nil
}

// Create validates and creates a goods row, mirroring MallGoodsService::create.
func (s *GoodsService) Create(ctx context.Context, in GoodsInput) (*Goods, error) {
	norm, err := s.validate(ctx, in)
	if err != nil {
		return nil, err
	}
	return s.store.GoodsCreate(ctx, norm, time.Now())
}

// Update validates and full-replaces a goods row, mirroring
// MallGoodsService::update: a missing id returns ErrNotFound (404).
func (s *GoodsService) Update(ctx context.Context, id int64, in GoodsInput) (*Goods, error) {
	norm, err := s.validate(ctx, in)
	if err != nil {
		return nil, err
	}
	goods, found, err := s.store.GoodsUpdate(ctx, id, norm, time.Now())
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return goods, nil
}

// Delete hard-deletes a goods row. A missing id returns ErrNotFound (404)
// and a row still referenced by a mall_order returns ErrGoodsInUse (404) —
// the task's `删除被引用/不存在商品 404` counter-example. The check is done
// by the Store so the adapter can run existence + reference + delete in one
// transaction.
func (s *GoodsService) Delete(ctx context.Context, id int64) error {
	return s.store.GoodsDelete(ctx, id)
}

// DeleteMany hard-deletes the given ids and returns the actual deleted count,
// mirroring MallGoodsService::deleteMany: ids are de-duplicated and filtered
// to positive values; missing ids are ignored (no 404).
func (s *GoodsService) DeleteMany(ctx context.Context, ids []int64) (int64, error) {
	seen := make(map[int64]struct{}, len(ids))
	cleaned := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		cleaned = append(cleaned, id)
	}
	if len(cleaned) == 0 {
		return 0, nil
	}
	return s.store.GoodsDeleteMany(ctx, cleaned)
}

// validate runs the full goods write validation: field shape rules (name,
// type, points, stock, status) and the per-type ext normalization. It returns
// a copy of in whose Ext has been normalized.
func (s *GoodsService) validate(ctx context.Context, in GoodsInput) (GoodsInput, error) {
	if in.Name == "" || len([]rune(in.Name)) > 100 {
		return GoodsInput{}, ErrValidationFailed
	}
	if !inStrings(in.Type, goodsTypes) {
		return GoodsInput{}, ErrValidationFailed
	}
	if in.Points < 0 || in.Stock < 0 {
		return GoodsInput{}, ErrValidationFailed
	}
	if in.Status != StatusOffShelf && in.Status != StatusOnShelf {
		return GoodsInput{}, ErrValidationFailed
	}
	ext, err := s.normalizeExt(ctx, in.Type, in.Ext)
	if err != nil {
		return GoodsInput{}, err
	}
	in.Ext = ext
	return in, nil
}

// OrderService implements the mall order listing / own-detail / complete flows.
type OrderService struct {
	store Store
}

// NewOrderService returns an OrderService backed by store.
func NewOrderService(store Store) *OrderService {
	return &OrderService{store: store}
}

// ListOwn returns a member's own orders ordered `id desc`, with the snapshot
// delivery-rule keys stripped (member view), mirroring
// MallOrderService::listOwn.
func (s *OrderService) ListOwn(ctx context.Context, userID int64, page, perPage int) (*OrderPage, error) {
	if err := validatePage(page, perPage); err != nil {
		return nil, err
	}
	items, total, err := s.store.OrderListOwn(ctx, userID, page, perPage)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Snapshot = filterSnapshotForUser(items[i].Snapshot)
	}
	return &OrderPage{Items: items, Total: total}, nil
}

// ShowOwn returns one member-owned order by id, mirroring
// MallOrderService::showOwn: an id that does not exist or belongs to another
// member returns ErrNotFound (404). The snapshot delivery-rule keys are
// stripped (member view).
func (s *OrderService) ShowOwn(ctx context.Context, userID, id int64) (*Order, error) {
	order, found, err := s.store.OrderFindOwn(ctx, id, userID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	order.Snapshot = filterSnapshotForUser(order.Snapshot)
	return order, nil
}

// AdminList returns the admin order list (optional status/user_id filters,
// ordered `id desc`), mirroring MallOrderService::adminList. Full snapshot and
// delivery are returned (admin view).
func (s *OrderService) AdminList(ctx context.Context, f OrderFilter, page, perPage int) (*OrderPage, error) {
	if err := validatePage(page, perPage); err != nil {
		return nil, err
	}
	if f.Status != nil && (*f.Status < OrderPending || *f.Status > OrderFailed) {
		return nil, ErrValidationFailed
	}
	items, total, err := s.store.OrderListAdmin(ctx, f, page, perPage)
	if err != nil {
		return nil, err
	}
	return &OrderPage{Items: items, Total: total}, nil
}

// Complete marks a pending order as completed (physical delivery registered),
// mirroring the Go contract for MallOrderService::complete: `WHERE status=0 →
// 1`. A missing id returns ErrNotFound (404); a row that is no longer
// status=0 (already completed or cancelled) returns ErrOrderNotPending (422,
// 0 affected rows). The delivery map is the admin-provided shipping/consignee
// record, stored verbatim as the order's delivery JSON.
func (s *OrderService) Complete(ctx context.Context, id int64, delivery map[string]any) (*Order, error) {
	if delivery == nil {
		delivery = map[string]any{}
	}
	return s.store.OrderComplete(ctx, id, delivery, time.Now())
}

// validatePage mirrors the v11 Pagination rules the mall list endpoints share:
// page >= 1 and 1 <= perPage <= 100, else validation_failed (422).
func validatePage(page, perPage int) error {
	if page < 1 || perPage < 1 || perPage > 100 {
		return ErrValidationFailed
	}
	return nil
}
