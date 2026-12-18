// Package orders is the HTTP adapter for the D09 储值订单后台 slice (v11
// app/admin/controller/Order.php, reference/raw/routes.tsv 645-647). It maps
// the already-implemented orderadmin service (service/trade/orderadmin) to the
// /admin/orders route family:
//
//	GET    /admin/orders     List        (order.read)   — paginated, id DESC, filtered
//	GET    /admin/orders/:id Detail      (order.read)   — 404 not_found
//	DELETE /admin/orders     BatchDelete (order.delete) — {ids} or {all:true}, {deleted:n}
//
// Permission points follow v11 route.php:1449-1456 — order.read gates the list
// and detail, order.delete gates the physical delete. The orderadmin service
// carries no authorization boundary, so this adapter is the single gate: it
// resolves the actor (identity + permission set) and applies the coarse
// permission-point check BEFORE any validation and any store access, then maps
// the service's DTOs and sentinel errors to the GVA envelope.
//
// The list wire shape mirrors v11 PaymentAdminService::adminListOrders +
// AdminUserDisplay::attach: the price decimal(12,2) string is normalized to the
// v11 YuanAmount::normalize display form (whole yuan as an int, fractional yuan
// as a float), and each row carries the attached user_name. The v11 formatOrder
// deliberately does NOT surface the payment_order.remarks column, so the adapter
// omits it even though the orderadmin service carries it — faithful to v11.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitOrdersRouter exposes the route group for
// mounting and tests.
package orders

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/orderadmin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the order.* permission points (v11 route.php
// 1449-1456). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
var (
	orderActionList   = permissions.Action{Path: "/admin/orders", Method: http.MethodGet}
	orderActionDetail = permissions.Action{Path: "/admin/orders/:id", Method: http.MethodGet}
	orderActionDelete = permissions.Action{Path: "/admin/orders", Method: http.MethodDelete}
)

// perPageMax is v11 AdminOrdersListValidate per_page upper bound (100).
const perPageMax = 100

// maxIDs is v11 BatchDeleteTarget::MAX_IDS (1000).
const maxIDs = 1000

// codeMax / payTypeMax / dateMax are the v11 AdminOrdersListValidate string
// length bounds (code 30, pay_type 20, start_date/end_date 32).
const (
	codeMax    = 30
	payTypeMax = 20
	dateMax    = 32
)

// timeLayout is v11 date('Y-m-d H:i:s'), used to render paid_at/created_at.
const timeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// OrdersService is the minimal slice of orderadmin.Service this adapter needs.
// A concrete *orderadmin.Service satisfies it; defining the interface here
// keeps the adapter decoupled from the service's full surface.
type OrdersService interface {
	List(ctx context.Context, f orderadmin.Filter, page, perPage int) (*orderadmin.Page, error)
	Detail(ctx context.Context, id int64) (*orderadmin.Order, error)
	BatchDelete(ctx context.Context, ids []int64, all bool) (int64, error)
}

// UserNameResolver resolves member display names for a page of user ids, the Go
// equivalent of v11 AdminUserDisplay::attach(items, 'user_id', 'user_name')
// (nick_name preferred over name, empty for a missing member). The integrator
// wires it against the 08-domain member user table; a nil resolver yields empty
// names so the slice stays testable without the member dependency.
type UserNameResolver interface {
	ResolveNames(ctx context.Context, userIDs []int64) (map[int64]string, error)
}

// OrdersApi is the HTTP adapter for the /admin/orders route family.
type OrdersApi struct {
	svc   OrdersService
	actor ActorResolver
	names UserNameResolver
}

// NewOrdersApi builds the adapter. svc and actor are required: a nil actor
// forces default deny (403), and a nil service is a programming error surfaced
// as 500 on first use. names may be nil to leave user_name empty (待联调 of the
// member display-name lookup).
func NewOrdersApi(svc OrdersService, actor ActorResolver, names UserNameResolver) *OrdersApi {
	return &OrdersApi{svc: svc, actor: actor, names: names}
}

// InitOrdersRouter mounts the /admin/orders route family (reference/raw/
// routes.tsv 645-647) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitOrdersRouter(group *gin.RouterGroup, api *OrdersApi) {
	group.GET("orders", api.List)
	group.GET("orders/:id", api.Detail)
	group.DELETE("orders", api.Delete)
}

// orderView is the wire shape of one payment_order row (v11
// PaymentAdminService::formatOrder). price is normalized to the v11
// YuanAmount::normalize display form (whole yuan as int, fractional yuan as
// float); paid_at is null while the row is still unpaid. remarks is NOT
// exposed (v11 formatOrder omits it).
type orderView struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	Code      string  `json:"code"`
	Price     any     `json:"price"`
	Points    int64   `json:"points"`
	PayType   string  `json:"pay_type"`
	Status    int8    `json:"status"`
	PaidAt    *string `json:"paid_at"`
	CreatedAt string  `json:"created_at"`
}

// orderListItem is the admin-list row: the order view plus the attached
// user_name (v11 AdminUserDisplay::attach with 'user_id' -> 'user_name',
// always present, empty for a missing member).
type orderListItem struct {
	orderView
	UserName string `json:"user_name"`
}

// toView projects a service Order into the wire view. Times follow v11
// date('Y-m-d H:i:s'); paid_at is null when the row is unpaid.
func toView(o *orderadmin.Order) orderView {
	if o == nil {
		return orderView{}
	}
	var paidAt *string
	if o.PaidAt != nil {
		s := o.PaidAt.Format(timeLayout)
		paidAt = &s
	}
	return orderView{
		ID:        o.ID,
		UserID:    o.UserID,
		Code:      o.Code,
		Price:     normalizePrice(o.Price),
		Points:    o.Points,
		PayType:   o.PayType,
		Status:    o.Status,
		PaidAt:    paidAt,
		CreatedAt: o.CreatedAt.Format(timeLayout),
	}
}

// List handles GET /admin/orders: paginated (id DESC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated), filtered by status/pay_type/user_id/code/
// start_date/end_date. Coarse point: order.read.
func (a *OrdersApi) List(c *gin.Context) {
	if _, _, ok := a.authorized(c, orderActionList); !ok {
		return
	}
	f, page, perPage, ok := a.listQuery(c)
	if !ok {
		return
	}
	pageRes, err := a.svc.List(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]orderListItem, 0, len(pageRes.Items))
	userIDs := make([]int64, 0, len(pageRes.Items))
	for i := range pageRes.Items {
		items = append(items, orderListItem{orderView: toView(&pageRes.Items[i])})
		userIDs = append(userIDs, pageRes.Items[i].UserID)
	}
	names := map[int64]string{}
	if a.names != nil && len(userIDs) > 0 {
		names, err = a.names.ResolveNames(c.Request.Context(), userIDs)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
	}
	for i := range items {
		items[i].UserName = names[userIDs[i]]
	}

	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (pageRes.Total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       pageRes.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Detail handles GET /admin/orders/:id: one order (admin view). A missing id is
// 404 not_found. Coarse point: order.read.
func (a *OrdersApi) Detail(c *gin.Context) {
	if _, _, ok := a.authorized(c, orderActionDetail); !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	o, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toView(o), c)
}

// Delete handles DELETE /admin/orders: physical delete of {ids} or {all:true}
// (v11 BatchDeleteTarget::parse). Missing ids are skipped (no 404) and the
// response is {deleted:n} with the actual number of removed rows — rows outside
// the target are never touched. Coarse point: order.delete.
func (a *OrdersApi) Delete(c *gin.Context) {
	if _, _, ok := a.authorized(c, orderActionDelete); !ok {
		return
	}
	ids, all, ok := a.deleteTarget(c)
	if !ok {
		return
	}
	deleted, err := a.svc.BatchDelete(c.Request.Context(), ids, all)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the actor
// id and set, or writes the failure response (401 unauthorized / 403 forbidden)
// and returns ok=false. It runs before any validation and before any service
// access.
func (a *OrdersApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	return id, set, true
}

// listQuery parses the whitelisted query keys status/pay_type/user_id/code/
// start_date/end_date/page/per_page, mirroring v11 Order::index +
// AdminOrdersListValidate + the controller's array_diff_key guard. Any unknown
// key, or a present-but-invalid value, is 422 validation_failed. The date range
// shape (both-or-neither, Y-m-d, end >= start) is validated by the service's
// validateFilter, which the adapter feeds with the raw values.
func (a *OrdersApi) listQuery(c *gin.Context) (f orderadmin.Filter, page, perPage int, ok bool) {
	page, perPage = 1, 20
	for key := range c.Request.URL.Query() {
		switch key {
		case "status", "pay_type", "user_id", "code", "start_date", "end_date", "page", "per_page":
		default:
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
	}
	if v, present := c.GetQuery("status"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 2 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		st := int8(n)
		f.Status = &st
	}
	if v, present := c.GetQuery("pay_type"); present {
		if utf8.RuneCountInString(v) > payTypeMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.PayType = v
	}
	if v, present := c.GetQuery("user_id"); present {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.UserID = n
	}
	if v, present := c.GetQuery("code"); present {
		if utf8.RuneCountInString(v) > codeMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Code = v
	}
	if v, present := c.GetQuery("start_date"); present {
		if utf8.RuneCountInString(v) > dateMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.StartDate = v
	}
	if v, present := c.GetQuery("end_date"); present {
		if utf8.RuneCountInString(v) > dateMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.EndDate = v
	}
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		perPage = n
	}
	return f, page, perPage, true
}

// deleteTarget parses the DELETE body, mirroring v11 BatchDeleteTarget::parse:
// exactly one of {ids} / {all:true}, no unknown keys, ids 1-1000 strict
// positive ints (a JSON list, not an object), all must be true. It returns
// (ids, all, ok).
func (a *OrdersApi) deleteTarget(c *gin.Context) (ids []int64, all, ok bool) {
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false, false
	}
	for key := range raw {
		if key != "ids" && key != "all" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false, false
		}
	}
	_, hasIDs := raw["ids"]
	_, hasAll := raw["all"]
	if hasIDs == hasAll { // both or neither
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false, false
	}
	if hasAll {
		var v bool
		if err := json.Unmarshal(raw["all"], &v); err != nil || !v {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false, false
		}
		return nil, true, true
	}
	parsed, ok := a.parseIDList(raw["ids"])
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false, false
	}
	return parsed, false, true
}

// parseIDList validates a JSON array of strict positive ints (v11 is_list +
// strict_pos_int, 1-1000 items) and returns the ids in input order with
// duplicates collapsed (matching BatchDeleteTarget::parse's array_unique).
func (a *OrdersApi) parseIDList(raw json.RawMessage) ([]int64, bool) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, false
	}
	if len(list) == 0 || len(list) > maxIDs {
		return nil, false
	}
	ids := make([]int64, 0, len(list))
	seen := make(map[int64]struct{}, len(list))
	for _, item := range list {
		var n int64
		if err := json.Unmarshal(item, &n); err != nil || n < 1 {
			return nil, false
		}
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		ids = append(ids, n)
	}
	return ids, true
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so id=0 matches and reaches the service (which then maps a
// missing row to 404 not_found); a non-digit id does not match the route at all
// and is also 404.
func (a *OrdersApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.writeError(c, http.StatusNotFound, "not_found", "订单不存在")
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.writeError(c, http.StatusNotFound, "not_found", "订单不存在")
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "订单不存在")
		return 0, false
	}
	return n, true
}

// writeServiceError maps the orderadmin sentinel errors to v11 machine codes
// and HTTP statuses via the service's own Code/HTTPStatus (not_found -> 404,
// validation_failed -> 422). Unknown errors fall through to 500 internal_error.
func (a *OrdersApi) writeServiceError(c *gin.Context, err error) {
	if status := orderadmin.HTTPStatus(err); status != 0 {
		a.writeError(c, status, orderadmin.Code(err), errMessage(orderadmin.Code(err)))
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
}

// errMessage maps a v11 machine code to the human-readable text kept in the GVA
// envelope's Msg field.
func errMessage(code string) string {
	switch code {
	case "not_found":
		return "订单不存在"
	case "validation_failed":
		return "参数校验失败"
	default:
		return "内部错误"
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *OrdersApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// normalizePrice converts the v11 payment_order.price decimal(12,2) string to
// the YuanAmount::normalize display form: whole yuan as an int64 (10), and
// fractional yuan as a float64 (10.5). It mirrors v11's
// round(float*100) -> fromCents: 1000 cents -> int 10, 1050 cents -> float 10.5.
func normalizePrice(price string) any {
	cents := priceToCents(price)
	if cents%100 == 0 {
		return cents / 100
	}
	return float64(cents) / 100
}

// priceToCents mirrors v11 YuanAmount::toCents: round(float(yuan) * 100). The
// column is decimal(12,2) so at most two decimal places occur; a malformed
// value degrades to 0 cents (defensive, never expected from the store).
func priceToCents(s string) int64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int64(math.Round(f * 100))
}
