// Package malladmin implements the D09 points-mall admin/listing slice that
// the redeem-only `mall` package deliberately left out of scope: the mall
// goods dictionary CRUD (create / full-replace update / single & batch hard
// delete — the single delete refuses a goods still referenced by an order,
// 404 mall_goods_in_use — plus the public on-shelf list and the admin filtered
// list) and the
// mall order listing / own-detail / complete (mark-physical-delivery) flows.
// It mirrors v11 MallGoodsService and MallOrderService
// (app/common/service/trade/MallGoodsService.php,
// app/common/service/trade/MallOrderService.php).
//
// The package lives in its own directory (`malladmin`) so it never collides
// with the redeem slice owned by `server/service/trade/mall` (the stock /
// exchange boundary). Nothing in this package redeems, deducts points or
// touches user.points — it only reads/writes the `mall_goods` and `mall_order`
// rows through the Store interface.
//
// Out of scope here and left to the integrator / later slices:
//   - the HTTP adapter (route registration, bearer auth, mall.* /
//     mall.order.* permission checks, the 401/403 envelope and the
//     error-code → HTTP-status mapping);
//   - card-secret reveal when reading a delivery (`card_pwd` decryption via
//     CardSecretCipher) — deliveries are returned verbatim;
//   - the redeem/delivery side effects themselves (vip extension, card
//     issuance, download-quota accumulation) — those belong to `mall`;
//   - the post-exchange notification.
package malladmin

import (
	"errors"
	"time"
)

// Goods type values (mall_goods.type).
const (
	TypeVip           = "vip"
	TypeCard          = "card"
	TypeDownloadQuota = "download_quota"
	TypeEntity        = "entity"
)

// Goods status values (mall_goods.status).
const (
	StatusOffShelf int8 = 0
	StatusOnShelf  int8 = 1
)

// Order status values (mall_order.status): 0=待发放 1=已完成 2=已取消(失败订单).
const (
	OrderPending   int8 = 0
	OrderCompleted int8 = 1
	OrderFailed    int8 = 2
)

// Goods is the mall_goods row view returned by the CRUD/list methods. Ext is
// the decoded mall_goods.ext JSON map (invalid/empty JSON yields an empty map,
// never nil).
type Goods struct {
	ID        int64
	Name      string
	Type      string
	Points    int64
	Stock     int64
	Sort      int64
	Status    int8
	Ext       map[string]any
	CreatedAt time.Time
	UpdatedAt time.Time
}

// GoodsInput is the validated/typed goods write payload (POST /admin/mall/goods
// and PUT /admin/mall/goods/{id}, both full-replace). Ext is the raw decoded
// ext map and is validated/normalized per Type by the service.
type GoodsInput struct {
	Name   string
	Type   string
	Points int64
	Stock  int64
	Sort   int64
	Status int8
	Ext    map[string]any
}

// GoodsFilter is the admin list filter (GET /admin/mall/goods). A nil pointer
// or empty string means "no filter on that field", mirroring v11's optional
// status/type/wd query keys.
type GoodsFilter struct {
	Status *int8  // nil = no filter; 0=off-shelf, 1=on-shelf (exact match)
	Type   string // "" = no filter; one of the four goods types
	Wd     string // "" = no filter; name contains this literal (SQL LIKE escaped)
}

// GoodsPage is a paginated goods list result.
type GoodsPage struct {
	Items []Goods
	Total int64
}

// Order is the mall_order row view returned by the list/detail/complete flows.
// Snapshot and Delivery are the decoded JSON columns (empty map when null/"").
type Order struct {
	ID          int64
	UserID      int64
	GoodsID     int64
	GoodsName   string
	GoodsType   string
	Points      int64
	Quantity    int
	Status      int8
	Snapshot    map[string]any
	Delivery    map[string]any
	Remarks     string
	CompletedAt *time.Time
	CreatedAt   time.Time
}

// OrderFilter is the admin order list filter (GET /admin/mall/orders). A nil
// Status or a zero UserID means "no filter on that field".
type OrderFilter struct {
	Status *int8 // nil = no filter; 0/1/2 exact match
	UserID int64 // 0 = no filter
}

// OrderPage is a paginated order list result.
type OrderPage struct {
	Items []Order
	Total int64
}

// Service-level sentinel errors, mapped from v11 ErrorCode machine names so
// the HTTP adapter can translate them 1:1. Store implementations return these
// (or wrap them) directly.
var (
	// ErrNotFound corresponds to v11 `not_found` (404): a goods id that does
	// not exist, or an order id that does not exist / belongs to another
	// member (showOwn merged semantics, same as v11).
	ErrNotFound = errors.New("malladmin: not_found")
	// ErrGoodsInUse corresponds to the task's `删除被引用商品 404`
	// counter-example: a mall_goods row that is still referenced by at least
	// one mall_order (goods_id) must not be hard-deleted, so the single delete
	// refuses it with a 404 (the same status as not-found, per the task's V
	// contract V38560 which admits only 404 as its failure code). v11's
	// MallGoodsService::delete is a plain hard delete without this guard; the
	// guard is this slice's Go-contract addition to avoid orphaning order rows.
	ErrGoodsInUse = errors.New("malladmin: mall_goods_in_use")
	// ErrOrderNotPending corresponds to the 422 the task pins for complete on
	// a row that is no longer status=0 (already completed or cancelled). v11's
	// `complete` is idempotent (returns the current row) but the Go contract
	// for this slice is `WHERE status=0 → 1` with 0 affected rows → 422,
	// mirroring cash's `cash_not_pending` mutual-exclusion gate.
	ErrOrderNotPending = errors.New("malladmin: mall_order_not_pending")
	// ErrValidationFailed corresponds to v11 `validation_failed` (422): a
	// shape/semantic validation failure (unknown key, bad type, invalid ext).
	ErrValidationFailed = errors.New("malladmin: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's sentinels.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrGoodsInUse):
		return "mall_goods_in_use"
	case errors.Is(err, ErrOrderNotPending):
		return "mall_order_not_pending"
	case errors.Is(err, ErrValidationFailed):
		return "validation_failed"
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (404/422), or 0 when err is
// not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrGoodsInUse):
		return 404
	case errors.Is(err, ErrOrderNotPending), errors.Is(err, ErrValidationFailed):
		return 422
	default:
		return 0
	}
}
