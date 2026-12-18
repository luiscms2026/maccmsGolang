// Package orderadmin implements the D09 recharge-order admin slice that the
// create/show-only `order` package deliberately left out of scope: the admin
// read-only list and detail (GET /admin/orders, GET /admin/orders/{id}) and
// the batch hard delete (DELETE /admin/orders). It mirrors v11
// PaymentAdminService::adminListOrders / adminShowOrder / adminDeleteOrders
// (app/common/service/trade/PaymentAdminService.php:40,55,95) and
// BatchDeleteTarget::parse/delete (app/common/util/BatchDeleteTarget.php).
//
// payment_order has no deleted_at column (migration
// 20260910000009_create_points_trade_tables.php), so the admin "delete" is a
// physical delete, with a partial-success count — missing ids are skipped, not
// an error, and rows outside the target are never touched. The permission
// checks (order.read / order.delete) are NOT in this slice: the HTTP adapter
// performs them before calling in, per the task contract.
//
// The package lives in its own directory (`orderadmin`) so it never collides
// with the recharge-creation slice owned by `server/service/trade/order`
// (CreateOrder/ShowOrder, POST /api/trade/orders). Nothing here touches
// user.points or the 18-domain ledger — it only reads and physically deletes
// payment_order rows through the Store interface.
//
// Out of scope here and left to the integrator / later slices:
//   - the HTTP adapter (route registration, bearer auth, order.read /
//     order.delete permission checks, the 401/403/404/422 envelope, and the
//     `{ids|all}` input-shape parse per BatchDeleteTarget);
//   - the member display-name join (v11 AdminUserDisplay::attach) — this slice
//     returns user_id only;
//   - the payment_callback_log endpoints (A02 不移植, 属入账侧).
package orderadmin

import (
	"errors"
	"time"
)

// payment_order.status values (0/1/2), mirroring the v11 migration comment.
const (
	StatusPending  int8 = 0 // 待支付
	StatusPaid     int8 = 1 // 已支付
	StatusCanceled int8 = 2 // 已取消(预留)
)

// List page-size bounds, mirroring v11 AdminOrdersListValidate
// (page.egt:1, per_page.between:1,100) and adminList's per_page default 20.
const (
	DefaultPerPage = 20
	MaxPerPage     = 100
)

// allChunk mirrors v11 BatchDeleteTarget::ALL_CHUNK (5000): the delete-all
// path removes rows in bounded batches so one statement never locks the whole
// table.
const allChunk = 5000

// Order is the payment_order admin view. It carries every column the admin
// detail must expose, including paid_at and remarks (the latter decoded from
// the v11 JSON column into a map; nil when the column is NULL or not a JSON
// object).
type Order struct {
	ID     int64
	UserID int64
	Status int8
	Code   string
	// Price is the raw payment_order.price decimal(12,2) as the fixed
	// two-decimal string ("10.00"); the HTTP adapter derives the v11
	// YuanAmount::normalize display form (whole yuan as int) from this value.
	Price   string
	Points  int64
	PayType string
	// PaidAt is the payment completion timestamp (NULL when unpaid, which is
	// every row written by the A02 create-only slice).
	PaidAt *time.Time
	// Remarks is the decoded payment_order.remarks JSON object (order snapshot
	// / callback message); nil when the column is NULL or non-object.
	Remarks map[string]any
	// CreatedAt is the row's insertion timestamp (payment_order.created_at).
	CreatedAt time.Time
}

// Filter is the GET /admin/orders filter set (v11 adminListOrders: status /
// pay_type / user_id / code / start_date+end_date). A nil Status, a zero
// UserID or an empty string means "no filter on that field". start_date /
// end_date must be both present or both absent, in Y-m-d form, with end not
// before start (assertDateRange) — the service validates this shape before
// the store reads.
type Filter struct {
	Status    *int8  // nil = no filter; 0/1/2 exact match
	PayType   string // "" = no filter; exact match
	UserID    int64  // 0 = no filter
	Code      string // "" = no filter; code LIKE %escaped% (fuzzy)
	StartDate string // "" = no filter; created_at >= StartDate 00:00:00
	EndDate   string // "" = no filter; created_at <= EndDate 23:59:59
}

// Page is a paginated admin order list result.
type Page struct {
	Items []Order
	Total int64
}

// Service-level sentinel errors, mapped from the v11 ErrorCode machine names
// so the HTTP adapter can translate them 1:1.
var (
	// ErrNotFound corresponds to v11 `not_found` (404): an order id that does
	// not exist (adminShowOrder's find-null path).
	ErrNotFound = errors.New("orderadmin: not_found")
	// ErrValidationFailed corresponds to v11 `validation_failed` (422): an
	// out-of-range page/per_page, an out-of-range status, or an ill-shaped
	// date range (only one of start/end, unparseable date, or end < start).
	ErrValidationFailed = errors.New("orderadmin: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's sentinels.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return "not_found"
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
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.Is(err, ErrValidationFailed):
		return 422
	default:
		return 0
	}
}
