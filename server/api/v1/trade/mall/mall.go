// Package mall is the HTTP adapter for the D09 frontend points-mall endpoints
// (v11 app/api/controller/Mall.php, reference/raw/trace.tsv V38040 / V38082 /
// V38127 / V38168):
//
//	GET  /api/mall/goods        — public on-shelf goods list (no auth)
//	POST /api/mall/orders       — redeem (bearerAuth)
//	GET  /api/mall/orders       — own order list (bearerAuth)
//	GET  /api/mall/orders/{id}  — own order detail, foreign id → 404 (bearerAuth)
//
// It resolves the authenticated member identity, parses/validates the request
// against the v11 shape (query key whitelist page/per_page; body key whitelist
// goods_id/quantity), calls the already-implemented service slices —
// malladmin.GoodsService.ListForUser, mall.Service.Redeem and
// malladmin.OrderService.ListOwn/ShowOwn — and emits the frontend v11-native
// envelope {"status":"ok","data":…,"trace_id":"…"} (conventions.md §2), with a
// 201 for the redeem create and a paginated data shape for the two list
// endpoints (v11 ApiResponse::paginated).
//
// Authentication is required (bearerAuth) for the three order endpoints; GET
// /api/mall/goods is public (v11 route.php:512 has no UserAuth middleware, the
// comment there: "商品列表公开（游客也能看兑换需要什么）"). The UserResolver
// resolves the member identity; an absent/invalid/expired token, a
// pending/banned member, or a resolver reporting a non-positive id maps to 401
// unauthenticated, and a nil resolver denies everything (default deny). Member
// auth is a separate model from the admin JWT; the concrete resolver is wired
// by the integrator.
//
// The redeem response re-reads the just-committed order through the member-view
// path (OrderLister.ShowOwn) so it carries the same filtered snapshot.ext (the
// card delivery-rule keys card_mode/role_no/role_pwd are stripped, mirroring
// v11 MallOrderService::formatForUser + SNAPSHOT_EXT_HIDDEN) and the real
// created_at/completed_at column values as GET /api/mall/orders/{id}, matching
// v11 redeem() → formatForUser($order). This also keeps the POST and GET order
// shapes identical.
//
// Error mapping (v11 ErrorCode → HTTP): mall_goods_unavailable → 404,
// mall_stock_insufficient → 422, points_insufficient_balance → 422,
// mall_card_stock_empty → 422, validation_failed → 422, not_found → 404,
// unauthenticated → 401; anything else collapses to internal_error 500 and the
// underlying text is never echoed.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration (this file exposes InitMallRouter for the integrator's
// mounting), the real member token store (UserResolver), and the card_pwd
// delivery reveal (malladmin returns delivery verbatim — decryption is a later
// slice).
package mall

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	mallsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/mall"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/malladmin"
	"github.com/gin-gonic/gin"
)

// Frontend endpoint paths (v11 app/api/route/route.php:512-515). The order
// detail endpoint is OrdersPath + "/{id}".
const (
	GoodsPath  = "/api/mall/goods"
	OrdersPath = "/api/mall/orders"
)

// maxBodyBytes bounds the JSON request body read by the redeem handler. The
// real payload is two small scalar fields; the limit exists so a client cannot
// force an unbounded read.
const maxBodyBytes = 1 << 20 // 1 MiB

// pageMax is v11 Pagination::PAGE_MAX (1e9): a page above it is rejected as
// validation_failed, which also keeps (page-1)*per_page from overflowing.
const pageMax = 1000000000

// perPageMax is v11 Pagination's per_page upper bound.
const perPageMax = 100

// orderIDPattern mirrors the v11 route pattern for GET /api/mall/orders/:id
// (`id => \d+`, route.php:515): an id outside this shape never reaches the
// controller (framework 404), which this adapter reproduces as not_found 404.
var orderIDPattern = regexp.MustCompile(`^\d+$`)

// GoodsLister is the minimal slice of malladmin.GoodsService this adapter
// needs: the public on-shelf list. A concrete *malladmin.GoodsService
// satisfies it.
type GoodsLister interface {
	ListForUser(ctx context.Context, page, perPage int, typeFilter string) (*malladmin.GoodsPage, error)
}

// Redeemer is the minimal slice of mall.Service this adapter needs: the atomic
// redeem. A concrete *mall.Service satisfies it.
type Redeemer interface {
	Redeem(ctx context.Context, userID, goodsID int64, quantity int) (*mallsvc.Order, error)
}

// OrderLister is the minimal slice of malladmin.OrderService this adapter
// needs: the member's own order list and the owner-scoped detail. A concrete
// *malladmin.OrderService satisfies it.
type OrderLister interface {
	ListOwn(ctx context.Context, userID int64, page, perPage int) (*malladmin.OrderPage, error)
	ShowOwn(ctx context.Context, userID, id int64) (*malladmin.Order, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// MallApi is the HTTP adapter for the four frontend points-mall endpoints.
type MallApi struct {
	goods  GoodsLister
	redeem Redeemer
	orders OrderLister
	users  UserResolver
}

// NewMallApi builds the adapter. users may be nil to deny every authenticated
// request (401); a nil goods/redeem/orders is a programming error and panics
// immediately — the endpoints are never usable without the service.
func NewMallApi(goods GoodsLister, redeem Redeemer, orders OrderLister, users UserResolver) *MallApi {
	if goods == nil {
		panic("mall: nil goods service")
	}
	if redeem == nil {
		panic("mall: nil redeem service")
	}
	if orders == nil {
		panic("mall: nil order service")
	}
	return &MallApi{goods: goods, redeem: redeem, orders: orders, users: users}
}

// InitMallRouter mounts the four frontend mall endpoints onto the given router
// group. The caller owns the group prefix (normally /api) and any upstream
// middleware (the bearer token extraction + member resolution is the
// integrator's wiring); this adapter performs no token parsing of its own.
func InitMallRouter(group *gin.RouterGroup, api *MallApi) {
	group.GET("mall/goods", api.Goods)
	group.POST("mall/orders", api.CreateOrder)
	group.GET("mall/orders", api.Orders)
	group.GET("mall/orders/:id", api.ShowOrder)
}

// goodsResponse is the frontend goods shape (v11 MallGoodsService::format):
// id/name/type/points/stock/sort/status/ext/created_at/updated_at, with ext
// already whitelist-filtered by the service (ListForUser).
type goodsResponse struct {
	ID        int64          `json:"id"`
	Name      string         `json:"name"`
	Type      string         `json:"type"`
	Points    int64          `json:"points"`
	Stock     int64          `json:"stock"`
	Sort      int64          `json:"sort"`
	Status    int8           `json:"status"`
	Ext       map[string]any `json:"ext"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
}

// orderResponse is the frontend order shape (v11 MallOrderService::format plus
// formatForUser's remarks). The snapshot ext delivery-rule keys are stripped
// by malladmin.OrderService (ListOwn/ShowOwn) and, for the redeem create, by
// the ShowOwn re-read below.
type orderResponse struct {
	ID          int64          `json:"id"`
	UserID      int64          `json:"user_id"`
	GoodsID     int64          `json:"goods_id"`
	GoodsName   string         `json:"goods_name"`
	GoodsType   string         `json:"goods_type"`
	Points      int64          `json:"points"`
	Quantity    int            `json:"quantity"`
	Status      int8           `json:"status"`
	Snapshot    map[string]any `json:"snapshot"`
	Delivery    map[string]any `json:"delivery"`
	Remarks     string         `json:"remarks"`
	CompletedAt *string        `json:"completed_at"`
	CreatedAt   string         `json:"created_at"`
}

// Goods handles GET /api/mall/goods (public). It validates the query against
// the page/per_page whitelist (validation_failed 422 for extra keys or
// out-of-range values), delegates to ListForUser with no type filter (the v11
// controller passes only page/per_page) and emits the paginated envelope.
func (a *MallApi) Goods(c *gin.Context) {
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}

	result, err := a.goods.ListForUser(c.Request.Context(), page, perPage, "")
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]goodsResponse, len(result.Items))
	for i := range result.Items {
		items[i] = fromGoods(result.Items[i])
	}
	a.writePaginated(c, items, page, perPage, result.Total)
}

// CreateOrder handles POST /api/mall/orders. It resolves the member identity
// (401 when unauthenticated), binds and validates the body against the
// goods_id/quantity whitelist (validation_failed 422 for extra keys, a
// missing/invalid goods_id or an invalid quantity), delegates the atomic
// redeem to the service, re-reads the committed order through the member-view
// path and emits a 201 with the formatted order.
func (a *MallApi) CreateOrder(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	req, err := bindRedeemRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	o, err := a.redeem.Redeem(c.Request.Context(), userID, req.GoodsID, req.Quantity)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	// Re-read the committed order through the member-view path so the redeem
	// response matches v11 redeem() → formatForUser($order): the snapshot.ext
	// delivery-rule keys (card_mode/role_no/role_pwd) are stripped and
	// created_at/completed_at are the real column values (mall.Service.Redeem's
	// domain Order type carries neither the filtered snapshot nor timestamps).
	saved, err := a.orders.ShowOwn(c.Request.Context(), userID, o.ID)
	if err != nil {
		// The redeem committed but the member-view read-back failed — a
		// data-consistency fault, not a 404. Surface a generic error rather
		// than misleading the caller about an order that was just created.
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	a.writeCreated(c, fromAdminOrder(saved))
}

// Orders handles GET /api/mall/orders. It resolves the member identity (401
// when unauthenticated), validates the page/per_page query, delegates to
// ListOwn and emits the paginated envelope.
func (a *MallApi) Orders(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}

	result, err := a.orders.ListOwn(c.Request.Context(), userID, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]orderResponse, len(result.Items))
	for i := range result.Items {
		items[i] = fromAdminOrder(&result.Items[i])
	}
	a.writePaginated(c, items, page, perPage, result.Total)
}

// ShowOrder handles GET /api/mall/orders/{id}. It resolves the member identity
// (401 when unauthenticated), rejects an id outside the v11 route shape
// (404 not_found), delegates the owner-scoped lookup to the service and maps a
// missing or foreign order to not_found 404.
func (a *MallApi) ShowOrder(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	id, ok := a.orderID(c)
	if !ok {
		return
	}

	o, err := a.orders.ShowOwn(c.Request.Context(), userID, id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, fromAdminOrder(o))
}

// resolveUser resolves the member identity through the wired resolver. A nil
// resolver, a resolver reporting !ok, or a resolver reporting a non-positive id
// (a zero-value member) is default deny.
func (a *MallApi) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		return 0, false
	}
	userID, ok := a.users.ResolveUser(c)
	if !ok || userID <= 0 {
		return 0, false
	}
	return userID, true
}

// orderID parses the :id path parameter. The v11 route constrains it to \d+
// (route.php:515), so a non-digit id never reaches the controller and is
// reproduced as not_found 404, mirroring the adapter's own route shape check.
func (a *MallApi) orderID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if !orderIDPattern.MatchString(raw) {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found")
		return 0, false
	}
	return n, true
}

// pageParams reads and validates the optional page/per_page query params
// (defaults 1/20), mirroring v11 Pagination plus the controller's
// array_diff_key check: only page/per_page are accepted keys (anything else is
// validation_failed 422), page in [1, 1e9], per_page in [1, 100]. A present-but
// empty value (e.g. "?page=") is rejected as validation_failed, matching v11
// where array_key_exists sees the key and the integer rule fails on the empty
// string (no silent default).
func (a *MallApi) pageParams(c *gin.Context) (int, int, bool) {
	q := c.Request.URL.Query()
	for key := range q {
		if key != "page" && key != "per_page" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false
		}
	}

	page, perPage := 1, 20
	if v, present := firstQueryValue(q, "page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false
		}
		page = n
	}
	if v, present := firstQueryValue(q, "per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// firstQueryValue reports whether a query key is present (v11 array_key_exists
// semantics) and, if so, its first value. A present-but-empty value reports
// present=true with v=""; the caller treats that as a validation failure, so
// "?page=" is 422 rather than a silent default.
func firstQueryValue(q url.Values, key string) (string, bool) {
	vals, present := q[key]
	if !present {
		return "", false
	}
	if len(vals) == 0 {
		return "", true
	}
	return vals[0], true
}

// redeemRequest is the decoded POST /api/mall/orders body: the two-key
// whitelist goods_id / quantity.
type redeemRequest struct {
	GoodsID  int64
	Quantity int
}

// bindRedeemRequest decodes the JSON body into a map (UseNumber so ids never
// round-trip through float64) and validates the two-key whitelist mirroring
// v11 MallRedeemValidate + the controller's array_diff_key:
//
//   - any key beyond goods_id/quantity is validation_failed;
//   - goods_id is required, an integer >= 1 (require|integer|egt:1);
//   - quantity is optional (default 1) and, when present, an integer >= 1.
//
// A body over maxBodyBytes, a non-object body, or a trailing second JSON
// document are all rejected, collapsing into validation_failed 422.
func bindRedeemRequest(c *gin.Context) (redeemRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		return redeemRequest{}, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return redeemRequest{}, errors.New("mall: trailing data")
	}

	for k := range body {
		if k != "goods_id" && k != "quantity" {
			return redeemRequest{}, errors.New("mall: extra key")
		}
	}

	req := redeemRequest{Quantity: 1}

	raw, ok := body["goods_id"]
	if !ok {
		return redeemRequest{}, errors.New("mall: missing goods_id")
	}
	goodsID, ok := asInt(raw)
	if !ok || goodsID < 1 {
		return redeemRequest{}, errors.New("mall: invalid goods_id")
	}
	req.GoodsID = goodsID

	if raw, ok := body["quantity"]; ok {
		q, ok := asInt(raw)
		if !ok || q < 1 {
			return redeemRequest{}, errors.New("mall: invalid quantity")
		}
		req.Quantity = int(q)
	}

	return req, nil
}

// asInt coerces a JSON number / Go integer to int64, mirroring the v11 integer
// shape rule: integral values only, no fractional floats and no strings.
func asInt(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case int:
		return int64(t), true
	case int64:
		return t, true
	case float64:
		if t != math.Trunc(t) || t < math.MinInt64 || t > math.MaxInt64 {
			return 0, false
		}
		return int64(t), true
	default:
		return 0, false
	}
}

// fromGoods maps a malladmin.Goods to the frontend goods shape.
func fromGoods(g malladmin.Goods) goodsResponse {
	return goodsResponse{
		ID:        g.ID,
		Name:      g.Name,
		Type:      g.Type,
		Points:    g.Points,
		Stock:     g.Stock,
		Sort:      g.Sort,
		Status:    g.Status,
		Ext:       g.Ext,
		CreatedAt: formatTime(g.CreatedAt),
		UpdatedAt: formatTime(g.UpdatedAt),
	}
}

// fromAdminOrder maps a malladmin.Order (list/show/redeem read-back result) to
// the frontend order shape. Snapshot/Delivery are already the decoded maps; the
// snapshot ext delivery-rule keys have been stripped by the service.
func fromAdminOrder(o *malladmin.Order) orderResponse {
	return orderResponse{
		ID:          o.ID,
		UserID:      o.UserID,
		GoodsID:     o.GoodsID,
		GoodsName:   o.GoodsName,
		GoodsType:   o.GoodsType,
		Points:      o.Points,
		Quantity:    o.Quantity,
		Status:      o.Status,
		Snapshot:    o.Snapshot,
		Delivery:    o.Delivery,
		Remarks:     o.Remarks,
		CompletedAt: formatTimePtr(o.CompletedAt),
		CreatedAt:   formatTime(o.CreatedAt),
	}
}

// timeLayout is the v11 raw datetime column format (date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

func formatTime(t time.Time) string {
	return t.Format(timeLayout)
}

func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(timeLayout)
	return &s
}

// writeServiceError maps the mall and malladmin sentinel errors to v11 machine
// codes and HTTP statuses. The mall package's sentinels (redeem path) take
// precedence, then malladmin's (list/show path); any other error falls back to
// a generic internal_error — the underlying error text is never echoed.
func (a *MallApi) writeServiceError(c *gin.Context, err error) {
	if code := mallsvc.Code(err); code != "" {
		a.writeError(c, mallsvc.HTTPStatus(err), code)
		return
	}
	if code := malladmin.Code(err); code != "" {
		a.writeError(c, malladmin.HTTPStatus(err), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/.
var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id (16 random bytes) is generated, mirroring
// v11 TraceId::resolve/generate.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDPattern.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the frontend success envelope with HTTP 200.
func (a *MallApi) writeOK(c *gin.Context, data any) {
	a.writeJSON(c, http.StatusOK, data)
}

// writeCreated emits the frontend success envelope with HTTP 201 (the v11
// redeem create status, ApiResponse::ok($result, $traceId, 201)).
func (a *MallApi) writeCreated(c *gin.Context, data any) {
	a.writeJSON(c, http.StatusCreated, data)
}

// writePaginated emits the v11 ApiResponse::paginated data shape inside the
// success envelope: {"items":…,"pagination":{"page","per_page","total",
// "total_pages"}}.
func (a *MallApi) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	a.writeJSON(c, http.StatusOK, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

// writeJSON emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the given HTTP status and the
// X-Trace-Id response header.
func (a *MallApi) writeJSON(c *gin.Context, httpStatus int, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(httpStatus, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *MallApi) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer is out
// of scope for this slice.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "not_found":
		return "请求的资源不存在"
	case "mall_goods_unavailable":
		return "商品不存在或已下架"
	case "mall_stock_insufficient":
		return "库存不足"
	case "mall_card_stock_empty":
		return "没有符合条件的未售出卡密库存"
	case "points_insufficient_balance":
		return "积分余额不足"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
