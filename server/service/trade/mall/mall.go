// Package mall implements the D09 points-mall redemption slice
// (POST /api/mall/orders): the stock boundary (conditional decrement
// `WHERE stock >= ?` that turns a 0-row update into `mall_stock_insufficient`,
// the double line of defence against oversell) and the exchange boundary
// (quantity / on-shelf / card-quantity / points-price validation, the
// immutable order snapshot, the pending-vs-completed status decision and the
// rolled-back failure order). It mirrors v11
// MallOrderService::redeem / redeemInTransaction / recordFailedOrder
// (app/common/service/trade/MallOrderService.php).
//
// The package owns exactly the deterministic rules named above and nothing
// else. Persistence and the atomic four-step transaction (conditional stock
// decrement → order insert → points deduction → delivery) are expressed
// through the Store interface in service.go, and the points deduction goes
// through the 18-domain Ledger contract so this slice never touches
// user.points directly. Tests run against synthetic in-memory doubles only;
// no database, network or real data is involved.
//
// Out of scope here and left to the integrator / later slices:
//   - the GORM adapter that runs the Exchange transaction (conditional update
//     semantics, rollback, delivery for vip/card/download_quota/entity);
//   - the 18-domain PointsLedgerService wiring (contract only, see Ledger);
//   - card issuance (generate/assign), VIP extension and download-quota
//     accumulation (delivery internals, v11 deliver* methods);
//   - the mall goods dictionary CRUD (MallGoodsService), order listing,
//     showOwn, complete and the admin surface;
//   - the post-exchange site notification (notifyExchanged) and its failure
//     isolation.
package mall

import "errors"

// Goods status values (mall_goods.status).
const (
	StatusOffShelf int8 = 0
	StatusOnShelf  int8 = 1
)

// Goods type values (mall_goods.type).
const (
	TypeVip           = "vip"
	TypeCard          = "card"
	TypeDownloadQuota = "download_quota"
	TypeEntity        = "entity"
)

// Order status values (mall_order.status): 0=待发放 1=已完成 2=已取消(失败订单).
const (
	OrderPending   int8 = 0
	OrderCompleted int8 = 1
	OrderFailed    int8 = 2
)

// Goods is the minimal view of a mall_goods row the redeem flow needs.
type Goods struct {
	ID     int64
	Name   string
	Type   string
	Points int64
	Stock  int64
	Status int8
	// Ext is the decoded mall_goods.ext JSON map (already decoded by the
	// adapter, mirroring v11 decodeJsonMap: invalid/empty JSON yields an empty
	// map, never nil in a validated Goods).
	Ext map[string]any
}

// Snapshot is the immutable goods snapshot captured at order time
// (mall_order.snapshot). Later edits to the goods row must not change what a
// historical order displays or has already delivered.
type Snapshot struct {
	GoodsID int64          `json:"goods_id"`
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Points  int64          `json:"points"`
	Ext     map[string]any `json:"ext"`
}

// Order is the persisted mall_order view returned by an exchange. Status is
// 0/1/2; Delivery is nil for entity goods (pending) and non-nil once
// auto-delivered.
type Order struct {
	ID        int64
	UserID    int64
	GoodsID   int64
	GoodsName string
	GoodsType string
	Points    int64
	Quantity  int
	Status    int8
	Snapshot  Snapshot
	Delivery  map[string]any
	Remarks   string
}

// Sentinels carried by this package, matching the v11 ErrorCode strings so the
// HTTP adapter can map them 1:1 to a response. ErrCardStockEmpty is produced
// by the card-assign delivery path inside the adapter's Exchange transaction,
// not by the validation rules.
var (
	ErrInvalidQuantity    = errors.New("mall: quantity must be >= 1")
	ErrInvalidPoints      = errors.New("mall: goods points must be >= 1")
	ErrGoodsUnavailable   = errors.New("mall: goods not found or off-shelf")
	ErrStockInsufficient  = errors.New("mall: stock insufficient")
	ErrPointsInsufficient = errors.New("mall: points insufficient balance")
	ErrCardStockEmpty     = errors.New("mall: card stock empty")
)

// Code returns the v11 machine code for err (e.g. "mall_stock_insufficient"),
// or "" when err is not one of this package's sentinels. Validation failures
// (quantity < 1, card quantity != 1, points < 1) all map to the shared
// "validation_failed" code, exactly as v11 does.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrGoodsUnavailable):
		return "mall_goods_unavailable"
	case errors.Is(err, ErrStockInsufficient):
		return "mall_stock_insufficient"
	case errors.Is(err, ErrPointsInsufficient):
		return "points_insufficient_balance"
	case errors.Is(err, ErrCardStockEmpty):
		return "mall_card_stock_empty"
	case errors.Is(err, ErrInvalidQuantity), errors.Is(err, ErrInvalidPoints):
		return "validation_failed"
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (404/422), or 0 when err is
// not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrGoodsUnavailable):
		return 404
	case errors.Is(err, ErrStockInsufficient),
		errors.Is(err, ErrPointsInsufficient),
		errors.Is(err, ErrCardStockEmpty),
		errors.Is(err, ErrInvalidQuantity),
		errors.Is(err, ErrInvalidPoints):
		return 422
	default:
		return 0
	}
}

// ValidateRedeem applies the four pre-transaction validation rules of v11
// redeem(), in source order:
//
//  1. quantity < 1                              → validation_failed
//  2. goods not on shelf (status != 1)          → mall_goods_unavailable (404)
//  3. type == card && quantity != 1             → validation_failed
//  4. goods.points < 1                          → validation_failed
//
// The goods-not-found case (DB miss) is reported by Store.Goods as
// ErrGoodsUnavailable and never reaches this function with a zero Goods; the
// status check here covers the "exists but off-shelf" branch. v11 deliberately
// merges "not found" and "off-shelf" into one code.
func ValidateRedeem(g Goods, quantity int) error {
	if quantity < 1 {
		return ErrInvalidQuantity
	}
	if g.Status != StatusOnShelf {
		return ErrGoodsUnavailable
	}
	if g.Type == TypeCard && quantity != 1 {
		return ErrInvalidQuantity
	}
	if g.Points < 1 {
		return ErrInvalidPoints
	}
	return nil
}

// TotalPoints computes the exact points cost of a redeem as goods points ×
// quantity, in integer arithmetic (no float), mirroring v11
// `(int) $goods['points'] * $quantity`. The pre-transaction balance pre-check
// compares this against user.points; the in-transaction ledger deduction uses
// the same value.
func TotalPoints(points int64, quantity int) int64 {
	return points * int64(quantity)
}

// BuildSnapshot captures the immutable goods snapshot stored on the order at
// redeem time (v11 redeemInTransaction). A nil Ext is stored as an empty map,
// mirroring decodeJsonMap returning [] for an empty/invalid ext column. The
// Ext map is deep-copied so the snapshot never shares a reference with the
// live goods row: v11 json_encodes the snapshot at order time, so a later edit
// to the goods ext must not change what a historical order displays or has
// already delivered.
func BuildSnapshot(g Goods) Snapshot {
	return Snapshot{GoodsID: g.ID, Name: g.Name, Type: g.Type, Points: g.Points, Ext: cloneExt(g.Ext)}
}

// cloneExt deep-copies a decoded mall_goods.ext JSON map (map[string]any with
// scalar / nested-map / slice values). Scalars are immutable by value and are
// returned as-is; only the containers are cloned.
func cloneExt(ext map[string]any) map[string]any {
	out := make(map[string]any, len(ext))
	for k, v := range ext {
		out[k] = cloneExtValue(v)
	}
	return out
}

func cloneExtValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneExt(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = cloneExtValue(e)
		}
		return out
	default:
		return v
	}
}

// DeliveryStatus maps a delivery result to the order status: a nil delivery
// (entity goods, no auto-delivery) leaves the order pending (0); any non-nil
// delivery (vip/card/download_quota) marks it completed (1). This mirrors v11
// `if ($delivery !== null) { status = 1 }`.
func DeliveryStatus(delivery map[string]any) int8 {
	if delivery == nil {
		return OrderPending
	}
	return OrderCompleted
}

// DecrementStock expresses the stock conditional update
// `SET stock = stock - quantity WHERE id = ? AND stock >= quantity`. It returns
// the post-decrement stock and ok=true when quantity can be satisfied, or the
// unchanged stock and ok=false (0 rows affected → ErrStockInsufficient) when it
// cannot. The adapter must perform this atomically inside the Exchange
// transaction; this function owns the pure boundary condition so the
// "exactly one of two concurrent requests wins the last unit" rule is
// testable without storage.
func DecrementStock(stock, quantity int64) (int64, bool) {
	if stock < quantity {
		return stock, false
	}
	return stock - quantity, true
}

// remarksMax is mall_order.remarks column width (varchar 255, v11 REMARKS_MAX).
const remarksMax = 255

// TruncateRemarks builds the failure reason for a status=2 order, mirroring
// v11 recordFailedOrder: an empty reason becomes "exchange failed", and the
// result is truncated to 255 characters (runes, matching mb_substr).
func TruncateRemarks(reason string) string {
	if reason == "" {
		return "exchange failed"
	}
	r := []rune(reason)
	if len(r) > remarksMax {
		return string(r[:remarksMax])
	}
	return reason
}
