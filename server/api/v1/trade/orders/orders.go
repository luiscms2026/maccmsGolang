// Package orders is the HTTP adapter for the D09 frontend recharge-order
// endpoints `POST /api/trade/orders` (create) and `GET /api/trade/orders/{code}`
// (show, owner-scoped), mirroring v11 app/api/controller/Trade::createOrder /
// ::showOrder (app/api/controller/Trade.php:87,117; reference/raw/trace.tsv
// V36755 / V36803). It resolves the authenticated member identity, parses and
// validates the request body against the four-key whitelist, calls the
// already-implemented service/trade/order.Service.CreateOrder/ShowOrder and
// emits the frontend v11-native envelope
// {"status":"ok","data":…,"trace_id":"…"} (conventions.md §2).
//
// Request contract (v11 TradeCreateOrderValidate + Trade::createOrder):
//
//   - the body white-list is exactly amount / coupon_id / pay_type / payment —
//     any extra key is 422 validation_failed (array_diff_key);
//   - amount is required and converts to a positive whole number of cents
//     (service ParseRequest); a missing/non-numeric/non-positive amount is 422
//     validation_failed;
//   - a present coupon_id below 1 is 422 validation_failed (v11 `integer|egt:1`);
//   - pay_type (sub-channel, max 32) and payment (channel, max 30) are optional
//     strings; a wrong JSON type or over-length value is 422 validation_failed;
//   - a below-minimum amount or a closed/unknown payment channel surfaces as
//     validation_failed / pay_driver_not_supported 422 from the service, with
//     no write;
//   - a coupon pricing failure surfaces as coupon_not_found (404) /
//     coupon_not_applicable / coupon_already_used (422) from the injected
//     CouponPricer, propagated verbatim.
//
// Authentication is required (bearerAuth). The UserResolver resolves the member
// identity; an absent/invalid/expired token or a pending/banned member maps to
// 401 unauthenticated. A nil resolver denies everything (default deny).
//
// A02 red line: the adapter only writes a status=0 payment_order row through
// CreateOrder; it never constructs a payment driver and never emits a pay_url
// (the create response has no pay_url field). The owner-scoped read merges
// "code does not exist" and "code belongs to another member" into one
// not_found 404, exactly like v11 OrderService::showOrder.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration (this file exposes InitOrdersRouter for the integrator's
// mounting), the scene=recharge CouponPricer wiring (the coupon cash discount
// is a D18 slice; a nil pricer makes any coupon_id surface validation_failed),
// and the real member token store (UserResolver is wired by the integrator;
// member auth is a separate model from the admin JWT).
package orders

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/coupon"
	ordersvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/order"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/quote"
	"github.com/gin-gonic/gin"
)

// OrdersPath is the frontend create-order endpoint path (v11 route.php:442).
// The show endpoint is OrdersPath + "/{code}".
const OrdersPath = "/api/trade/orders"

// maxOrderBodyBytes bounds the JSON request body read by the create handler.
// The real payload is four small scalar fields; the limit exists so a client
// cannot force an unbounded read.
const maxOrderBodyBytes = 1 << 20 // 1 MiB

// orderCodePattern mirrors the v11 route pattern for GET /api/trade/orders/:code
// (`code => [0-9A-Za-z]{1,30}`, route.php:443): a code outside this shape never
// reaches the controller (framework 404), which this adapter reproduces as
// not_found 404.
var orderCodePattern = regexp.MustCompile(`^[0-9A-Za-z]{1,30}$`)

// Service is the minimal slice of order.Service this adapter needs: the
// recharge-order create and the owner-scoped show. A concrete *order.Service
// satisfies it; exposing only these two methods keeps the adapter structurally
// unable to reach the pricing or persistence internals.
type Service interface {
	CreateOrder(ctx context.Context, uid uint, amountCents int64, couponID *uint, payType, payment string) (*ordersvc.Order, error)
	ShowOrder(ctx context.Context, uid uint, code string) (*ordersvc.Order, error)
}

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check, auth.Service.ResolveUser) is wired by the integrator;
// member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID int64, ok bool)
}

// OrdersApi is the HTTP adapter for POST /api/trade/orders and
// GET /api/trade/orders/{code}.
type OrdersApi struct {
	svc   Service
	users UserResolver
}

// NewOrdersApi builds the adapter. users may be nil to deny every request
// (401); a nil svc is a programming error and panics immediately — the
// endpoints are never usable without the service.
func NewOrdersApi(svc Service, users UserResolver) *OrdersApi {
	if svc == nil {
		panic("orders: nil service")
	}
	return &OrdersApi{svc: svc, users: users}
}

// InitOrdersRouter mounts POST /api/trade/orders and GET /api/trade/orders/:code
// onto the given router group. The caller owns the group prefix (normally /api)
// and any upstream middleware (the bearer token extraction + member resolution
// is the integrator's wiring); this adapter performs no token parsing of its
// own.
func InitOrdersRouter(group *gin.RouterGroup, api *OrdersApi) {
	group.POST("trade/orders", api.CreateOrder)
	group.GET("trade/orders/:code", api.ShowOrder)
}

// createOrderResponse is the frontend create response data (v11 createOrder()
// return minus the out-of-scope pay_url): {id, code, price, points, pay_type,
// status}. price is the normalized yuan string (YuanAmount::normalize: whole
// yuan renders as a bare integer, otherwise no trailing zero).
type createOrderResponse struct {
	ID      int64  `json:"id"`
	Code    string `json:"code"`
	Price   string `json:"price"`
	Points  int64  `json:"points"`
	PayType string `json:"pay_type"`
	Status  int8   `json:"status"`
}

// showOrderResponse is the frontend show response data (v11 showOrder()
// return): {code, price, points, pay_type, status, paid_at}. paid_at is the
// raw column value (nil under A02, where no payment callback writes it).
type showOrderResponse struct {
	Code    string  `json:"code"`
	Price   string  `json:"price"`
	Points  int64   `json:"points"`
	PayType string  `json:"pay_type"`
	Status  int8    `json:"status"`
	PaidAt  *string `json:"paid_at"`
}

// CreateOrder handles POST /api/trade/orders. It resolves the member identity
// (401 when unauthenticated), binds and validates the body against the four-key
// whitelist (validation_failed 422 for unknown keys, wrong types, a missing/
// invalid amount or an out-of-range coupon_id), delegates the atomic insert to
// the service and maps the service/coupon sentinel errors to the v11 machine
// codes.
func (a *OrdersApi) CreateOrder(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	req, err := bindOrderRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}

	o, err := a.svc.CreateOrder(c.Request.Context(), uint(userID), req.AmountCents, req.CouponID, req.PayType, req.Payment)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, createOrderResponse{
		ID:      o.ID,
		Code:    o.Code,
		Price:   normalizePrice(o.Price),
		Points:  o.Points,
		PayType: o.PayType,
		Status:  o.Status,
	})
}

// ShowOrder handles GET /api/trade/orders/{code}. It resolves the member
// identity (401 when unauthenticated), rejects a code outside the v11 route
// shape (404 not_found), delegates the owner-scoped lookup to the service and
// maps a missing or foreign order to not_found 404.
func (a *OrdersApi) ShowOrder(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}

	code := c.Param("code")
	if !orderCodePattern.MatchString(code) {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	o, err := a.svc.ShowOrder(c.Request.Context(), uint(userID), code)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, showOrderResponse{
		Code:    o.Code,
		Price:   normalizePrice(o.Price),
		Points:  o.Points,
		PayType: o.PayType,
		Status:  o.Status,
		PaidAt:  formatPaidAt(o.PaidAt),
	})
}

// resolveUser resolves the member identity through the wired resolver. A nil
// resolver (or a resolver reporting !ok) is default deny.
func (a *OrdersApi) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		return 0, false
	}
	return a.users.ResolveUser(c)
}

// bindOrderRequest decodes the request body into a map (with UseNumber so
// amounts never round-trip through float64) and delegates the four-key
// whitelist + shape validation to the service's ParseRequest — the single
// source of truth shared with the service-level contract. A body over
// maxOrderBodyBytes, a non-object body, or a trailing second JSON document are
// all rejected, collapsing into validation_failed 422 exactly like v11.
func bindOrderRequest(c *gin.Context) (ordersvc.Request, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxOrderBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		return ordersvc.Request{}, err
	}
	// Reject a second JSON value / trailing garbage (v11 reads exactly one
	// body object; io.EOF means the body is fully consumed).
	if err := dec.Decode(new(any)); err != io.EOF {
		return ordersvc.Request{}, errors.New("orders: trailing data")
	}
	return ordersvc.ParseRequest(body)
}

// normalizePrice renders a payment_order.price fixed two-decimal string the way
// v11 YuanAmount::normalize does for the API: whole yuan → bare integer
// ("10.00" → "10"), otherwise no trailing zero ("10.50" → "10.5"). The stored
// price is always valid, so a parse failure falls back to the raw value.
func normalizePrice(price string) string {
	if v, err := quote.Normalize(price); err == nil {
		return v
	}
	return price
}

// paidAtLayout is the v11 raw payment_order.paid_at column format.
const paidAtLayout = "2006-01-02 15:04:05"

// formatPaidAt renders a non-nil PaidAt as the v11 raw column string; nil
// (always under A02) stays nil so the JSON emits null.
func formatPaidAt(paidAt *time.Time) *string {
	if paidAt == nil {
		return nil
	}
	s := paidAt.Format(paidAtLayout)
	return &s
}

// writeServiceError maps the service/coupon sentinel errors to v11 machine
// codes and HTTP statuses. The order package's own sentinels take precedence
// (validation_failed/pay_driver_not_supported 422, not_found 404,
// internal_error 500), then the 18-domain coupon codes (coupon_not_found 404,
// coupon_not_applicable/coupon_not_available/coupon_limit_exceeded 422), and
// any other error falls back to a generic internal_error — the underlying error
// text is never echoed.
func (a *OrdersApi) writeServiceError(c *gin.Context, err error) {
	if code := ordersvc.Code(err); code != "" {
		a.writeError(c, ordersvc.HTTPStatus(err), code)
		return
	}
	if code := coupon.Code(err); code != "" {
		a.writeError(c, couponHTTPStatus(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// couponHTTPStatus maps the 18-domain coupon machine codes that can surface
// through the recharge pricing path to their v11 HTTP statuses.
func couponHTTPStatus(code string) int {
	switch code {
	case "coupon_not_found":
		return http.StatusNotFound
	default:
		return http.StatusUnprocessableEntity
	}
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

// writeOK emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *OrdersApi) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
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
func (a *OrdersApi) writeError(c *gin.Context, httpStatus int, code string) {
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
	case "pay_driver_not_supported":
		return "不支持的支付驱动"
	case "coupon_not_found":
		return "优惠券不存在"
	case "coupon_not_available":
		return "优惠券当前不可领取"
	case "coupon_limit_exceeded":
		return "已达到该优惠券的限领数量"
	case "coupon_already_used":
		return "优惠券已被使用"
	case "coupon_not_applicable":
		return "优惠券不适用于本次下单"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
