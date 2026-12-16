// Package mall is the HTTP adapter for the D09 后台商城 slice: the admin mall
// goods dictionary CRUD and the mall order listing / physical-delivery-complete
// flows (v11 app/admin/controller/MallGoods.php / MallOrder.php,
// reference/raw/routes.tsv 382–388).
//
// It maps the already-implemented service slices (service/trade/malladmin
// GoodsService / OrderService) to the /admin/mall route family:
//
//	GET    /admin/mall/goods              ListGoods        (mall.read)         — paginated, status/type/wd filters
//	POST   /admin/mall/goods              CreateGoods      (mall.create)       — 201, validated create
//	PUT    /admin/mall/goods/:id          UpdateGoods      (mall.update)       — full-replace, 404 not_found
//	DELETE /admin/mall/goods              DeleteGoodsBatch (mall.delete)       — {deleted:n}, missing ids ignored
//	DELETE /admin/mall/goods/:id          DeleteGoods      (mall.delete)       — 404 not_found / mall_goods_in_use
//	GET    /admin/mall/orders             ListOrders       (mall.order.read)   — paginated, status/user_id filters
//	POST   /admin/mall/orders/:id/complete CompleteOrder    (mall.order.manage) — status=0→1, 0 rows 422
//
// The mall.* permission points are enforced here BEFORE any Store access,
// mirroring v11 AdminPermission: the adapter resolves the actor's Casbin
// permission set (service/cmsadmin/permissions.Set) and requires the specific
// (path, method) action for the endpoint. The service slices are pure CRUD with
// no authorization boundary, so this adapter is the single gate.
//
// The complete endpoint follows this slice's Go contract (not v11's idempotent
// re-read): `WHERE status=0 → 1` with 0 affected rows returning 422
// mall_order_not_pending, mirroring cash's cash_not_pending mutual-exclusion
// gate. The single goods delete refuses a row still referenced by a mall_order
// with 404 mall_goods_in_use (the task's 删除被引用商品 404 counter-example).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitMallRouter exposes the route group for
// mounting and tests.
package mall

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/malladmin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the mall.* permission points (routes.tsv
// 382–388). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
// The integrator registers these same (path, method) pairs when seeding the
// mall.read/mall.create/mall.update/mall.delete/mall.order.read/
// mall.order.manage points.
var (
	mallActionGoodsList     = permissions.Action{Path: "/admin/mall/goods", Method: http.MethodGet}
	mallActionGoodsCreate   = permissions.Action{Path: "/admin/mall/goods", Method: http.MethodPost}
	mallActionGoodsUpdate   = permissions.Action{Path: "/admin/mall/goods/:id", Method: http.MethodPut}
	mallActionGoodsDelete   = permissions.Action{Path: "/admin/mall/goods/:id", Method: http.MethodDelete}
	mallActionGoodsBatch    = permissions.Action{Path: "/admin/mall/goods", Method: http.MethodDelete}
	mallActionOrdersList    = permissions.Action{Path: "/admin/mall/orders", Method: http.MethodGet}
	mallActionOrderComplete = permissions.Action{Path: "/admin/mall/orders/:id/complete", Method: http.MethodPost}
)

// timeLayout is v11 date('Y-m-d H:i:s'), used to render created_at /
// updated_at / completed_at.
const timeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// GoodsService is the minimal slice of malladmin.GoodsService this adapter
// needs (admin CRUD + list). A concrete *malladmin.GoodsService satisfies it.
type GoodsService interface {
	AdminList(ctx context.Context, f malladmin.GoodsFilter, page, perPage int) (*malladmin.GoodsPage, error)
	Create(ctx context.Context, in malladmin.GoodsInput) (*malladmin.Goods, error)
	Update(ctx context.Context, id int64, in malladmin.GoodsInput) (*malladmin.Goods, error)
	Delete(ctx context.Context, id int64) error
	DeleteMany(ctx context.Context, ids []int64) (int64, error)
}

// OrderService is the minimal slice of malladmin.OrderService this adapter
// needs (admin list + complete). A concrete *malladmin.OrderService satisfies
// it.
type OrderService interface {
	AdminList(ctx context.Context, f malladmin.OrderFilter, page, perPage int) (*malladmin.OrderPage, error)
	Complete(ctx context.Context, id int64, delivery map[string]any) (*malladmin.Order, error)
}

// MallApi is the HTTP adapter for the /admin/mall route family.
type MallApi struct {
	goods  GoodsService
	orders OrderService
	actor  ActorResolver
}

// NewMallApi builds the adapter. actor may be nil to force default deny (403);
// nil goods/orders services are programming errors (the adapter is never
// usable without them) and will panic on first use.
func NewMallApi(goods GoodsService, orders OrderService, actor ActorResolver) *MallApi {
	return &MallApi{goods: goods, orders: orders, actor: actor}
}

// InitMallRouter mounts the /admin/mall route family (reference/raw/
// routes.tsv 382–388) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitMallRouter(group *gin.RouterGroup, api *MallApi) {
	group.GET("mall/goods", api.ListGoods)
	group.POST("mall/goods", api.CreateGoods)
	group.PUT("mall/goods/:id", api.UpdateGoods)
	group.DELETE("mall/goods", api.DeleteGoodsBatch)
	group.DELETE("mall/goods/:id", api.DeleteGoods)
	group.GET("mall/orders", api.ListOrders)
	group.POST("mall/orders/:id/complete", api.CompleteOrder)
}

// goodsView is the wire shape of a mall_goods row for the admin endpoints
// (v11 MallGoodsService::format). Times are v11 datetime strings; ext is the
// decoded JSON map.
type goodsView struct {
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

// toGoodsView projects a service Goods into the wire view. A nil Ext renders
// as an empty map (never null).
func toGoodsView(g *malladmin.Goods) goodsView {
	if g == nil {
		return goodsView{Ext: map[string]any{}}
	}
	ext := g.Ext
	if ext == nil {
		ext = map[string]any{}
	}
	return goodsView{
		ID:        g.ID,
		Name:      g.Name,
		Type:      g.Type,
		Points:    g.Points,
		Stock:     g.Stock,
		Sort:      g.Sort,
		Status:    g.Status,
		Ext:       ext,
		CreatedAt: g.CreatedAt.Format(timeLayout),
		UpdatedAt: g.UpdatedAt.Format(timeLayout),
	}
}

// orderView is the wire shape of a mall_order row for the admin endpoints
// (v11 MallOrderService::format). completed_at is null until the order is
// completed; snapshot/delivery are the decoded JSON maps.
type orderView struct {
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
	CompletedAt *string        `json:"completed_at"`
	CreatedAt   string         `json:"created_at"`
}

// toOrderView projects a service Order into the wire view.
func toOrderView(o *malladmin.Order) orderView {
	if o == nil {
		return orderView{Snapshot: map[string]any{}, Delivery: map[string]any{}}
	}
	snapshot := o.Snapshot
	if snapshot == nil {
		snapshot = map[string]any{}
	}
	delivery := o.Delivery
	if delivery == nil {
		delivery = map[string]any{}
	}
	v := orderView{
		ID:        o.ID,
		UserID:    o.UserID,
		GoodsID:   o.GoodsID,
		GoodsName: o.GoodsName,
		GoodsType: o.GoodsType,
		Points:    o.Points,
		Quantity:  o.Quantity,
		Status:    o.Status,
		Snapshot:  snapshot,
		Delivery:  delivery,
		CreatedAt: o.CreatedAt.Format(timeLayout),
	}
	if o.CompletedAt != nil {
		s := o.CompletedAt.Format(timeLayout)
		v.CompletedAt = &s
	}
	return v
}

// paginationView is the v11 ApiResponse::paginated pagination object.
type paginationView struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

func pagination(page, perPage int, total int64) paginationView {
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	return paginationView{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages}
}

// ListGoods handles GET /admin/mall/goods. Coarse point: mall.read. Query keys
// are whitelisted to status/type/wd/page/per_page (unknown key 422), mirroring
// v11 MallGoods::index + MallGoodsListValidate.
func (a *MallApi) ListGoods(c *gin.Context) {
	if _, ok := a.authorized(c, mallActionGoodsList); !ok {
		return
	}
	f, page, perPage, ok := a.goodsListQuery(c)
	if !ok {
		return
	}
	pageRes, err := a.goods.AdminList(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]goodsView, 0, len(pageRes.Items))
	for i := range pageRes.Items {
		items = append(items, toGoodsView(&pageRes.Items[i]))
	}
	a.writePaginated(c, items, page, perPage, pageRes.Total)
}

// CreateGoods handles POST /admin/mall/goods. Coarse point: mall.create. The
// body is validated through malladmin.ParseGoodsBody (seven-key whitelist +
// type coercion) and the service's semantic validation; success returns the
// created goods with HTTP 201 (v11 MallGoods::store).
func (a *MallApi) CreateGoods(c *gin.Context) {
	if _, ok := a.authorized(c, mallActionGoodsCreate); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	in, err := malladmin.ParseGoodsBody(body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	created, err := a.goods.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toGoodsView(created), Msg: "成功"})
}

// UpdateGoods handles PUT /admin/mall/goods/:id (full-replace). Coarse point:
// mall.update. A missing id returns 404 not_found; a malformed body returns
// 422 validation_failed.
func (a *MallApi) UpdateGoods(c *gin.Context) {
	if _, ok := a.authorized(c, mallActionGoodsUpdate); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	in, err := malladmin.ParseGoodsBody(body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	updated, err := a.goods.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toGoodsView(updated), c)
}

// DeleteGoods handles DELETE /admin/mall/goods/:id. Coarse point: mall.delete.
// A missing id returns 404 not_found; a row still referenced by a mall_order
// returns 404 mall_goods_in_use (the task's 删除被引用商品 404 counter-example).
func (a *MallApi) DeleteGoods(c *gin.Context) {
	if _, ok := a.authorized(c, mallActionGoodsDelete); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	if err := a.goods.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// DeleteGoodsBatch handles DELETE /admin/mall/goods (batch by ids). Coarse
// point: mall.delete. The body must be exactly {"ids":[...]} (1..1000 positive
// integers, unknown key / bad shape 422); missing ids are ignored (no 404) and
// the response is {deleted:n} (v11 MallGoods::batchDestroy).
func (a *MallApi) DeleteGoodsBatch(c *gin.Context) {
	if _, ok := a.authorized(c, mallActionGoodsBatch); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	ids, ok := a.parseDeleteIDs(body)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	n, err := a.goods.DeleteMany(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": n}, c)
}

// ListOrders handles GET /admin/mall/orders. Coarse point: mall.order.read.
// Query keys are whitelisted to status/user_id/page/per_page (unknown key
// 422), mirroring v11 MallOrder::index + AdminMallOrderListValidate.
func (a *MallApi) ListOrders(c *gin.Context) {
	if _, ok := a.authorized(c, mallActionOrdersList); !ok {
		return
	}
	f, page, perPage, ok := a.ordersListQuery(c)
	if !ok {
		return
	}
	pageRes, err := a.orders.AdminList(c.Request.Context(), f, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	items := make([]orderView, 0, len(pageRes.Items))
	for i := range pageRes.Items {
		items = append(items, toOrderView(&pageRes.Items[i]))
	}
	a.writePaginated(c, items, page, perPage, pageRes.Total)
}

// CompleteOrder handles POST /admin/mall/orders/:id/complete. Coarse point:
// mall.order.manage. The body is validated through malladmin.ParseCompleteBody
// (single-key delivery whitelist). This slice's Go contract is a conditional
// update `WHERE status=0 → 1`: a missing id returns 404 not_found, and a row
// no longer status=0 (already completed / cancelled) returns 422
// mall_order_not_pending (0 affected rows).
func (a *MallApi) CompleteOrder(c *gin.Context) {
	if _, ok := a.authorized(c, mallActionOrderComplete); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	delivery, err := malladmin.ParseCompleteBody(body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	done, err := a.orders.Complete(c.Request.Context(), id, delivery)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toOrderView(done), c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the set,
// or writes the failure response (401 unauthorized / 403 forbidden) and returns
// ok=false. It runs before any validation and before any Store access.
func (a *MallApi) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// goodsListQuery parses the whitelisted goods list query keys, mirroring v11
// MallGoods::index + MallGoodsListValidate: unknown keys 422, status ∈ {0,1},
// type ∈ {vip,card,download_quota,entity}, wd ≤ 100 runes, page ≥ 1,
// per_page ∈ [1,100].
func (a *MallApi) goodsListQuery(c *gin.Context) (malladmin.GoodsFilter, int, int, bool) {
	var f malladmin.GoodsFilter
	if !a.onlyQueryKeys(c, "status", "type", "wd", "page", "per_page") {
		return f, 0, 0, false
	}

	if v, present := c.GetQuery("status"); present {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 0 && n != 1) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		s := int8(n)
		f.Status = &s
	}
	if v, present := c.GetQuery("type"); present {
		if !isGoodsType(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Type = v
	}
	if v, present := c.GetQuery("wd"); present {
		if utf8.RuneCountInString(v) > 100 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.Wd = v
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return f, 0, 0, false
	}
	return f, page, perPage, true
}

// ordersListQuery parses the whitelisted order list query keys, mirroring v11
// MallOrder::index + AdminMallOrderListValidate: unknown keys 422,
// status ∈ {0,1,2}, user_id > 0, page ≥ 1, per_page ∈ [1,100].
func (a *MallApi) ordersListQuery(c *gin.Context) (malladmin.OrderFilter, int, int, bool) {
	var f malladmin.OrderFilter
	if !a.onlyQueryKeys(c, "status", "user_id", "page", "per_page") {
		return f, 0, 0, false
	}

	if v, present := c.GetQuery("status"); present {
		n, err := strconv.Atoi(v)
		if err != nil || (n < 0 || n > 2) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		s := int8(n)
		f.Status = &s
	}
	if v, present := c.GetQuery("user_id"); present {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return f, 0, 0, false
		}
		f.UserID = n
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return f, 0, 0, false
	}
	return f, page, perPage, true
}

// onlyQueryKeys rejects any query parameter outside the allowed set (v11
// array_diff_key → 422 validation_failed). It returns false after writing the
// failure response.
func (a *MallApi) onlyQueryKeys(c *gin.Context, allowed ...string) bool {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, k := range allowed {
		allowedSet[k] = struct{}{}
	}
	for k := range c.Request.URL.Query() {
		if _, ok := allowedSet[k]; !ok {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return false
		}
	}
	return true
}

// pageParams parses the optional page/per_page query params (defaults 1/20),
// mirroring v11 Pagination bounds: page ≥ 1, per_page ∈ [1,100]; anything else
// is 422 validation_failed.
func (a *MallApi) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// idParam parses the :id path parameter. The v11 routes constrain :id to
// `\d+`, so a non-numeric / empty / overflowing id never matches a route and
// is surfaced as 404 not_found (not 422) — matching V38519/V38560/V38641's
// 404-only id handling.
func (a *MallApi) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return int64(n), true
}

// decodeObject reads the JSON request body into a map with json.Number
// preservation (so int64 ids/points never lose precision). A malformed JSON
// body or a non-object body yields 422 validation_failed.
func (a *MallApi) decodeObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	if raw == nil {
		raw = map[string]any{}
	}
	return raw, true
}

// parseDeleteIDs validates the batch-delete body shape (v11
// MallGoodsIdsValidate + the controller's ids-only array_diff_key): the body
// must contain exactly the "ids" key whose value is a non-empty list of 1..1000
// strictly-positive integers. It returns the id slice, or false.
func (a *MallApi) parseDeleteIDs(body map[string]any) ([]int64, bool) {
	for k := range body {
		if k != "ids" {
			return nil, false
		}
	}
	raw, present := body["ids"]
	if !present {
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 || len(arr) > 1000 {
		return nil, false
	}
	ids := make([]int64, 0, len(arr))
	for _, v := range arr {
		n, ok := idsElement(v)
		if !ok || n <= 0 {
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// idsElement coerces a single ids array element to a positive-capable int64.
// json.Number (from UseNumber decoding) and Go integer types are accepted;
// strings and fractional numbers are rejected (v11 strict_pos_int).
func idsElement(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case int:
		return int64(t), true
	case int64:
		return t, true
	case float64:
		if t != float64(int64(t)) {
			return 0, false
		}
		return int64(t), true
	default:
		return 0, false
	}
}

func isGoodsType(s string) bool {
	switch s {
	case malladmin.TypeVip, malladmin.TypeCard, malladmin.TypeDownloadQuota, malladmin.TypeEntity:
		return true
	default:
		return false
	}
}

// writePaginated emits the v11 ApiResponse::paginated shape
// {items, pagination:{page, per_page, total, total_pages}} in the GVA success
// envelope.
func (a *MallApi) writePaginated(c *gin.Context, items any, page, perPage int, total int64) {
	response.OkWithData(gin.H{
		"items":      items,
		"pagination": pagination(page, perPage, total),
	}, c)
}

// writeServiceError maps the malladmin sentinel errors to v11 machine codes and
// HTTP statuses via malladmin.Code / malladmin.HTTPStatus, then emits the GVA
// code/data/msg envelope.
func (a *MallApi) writeServiceError(c *gin.Context, err error) {
	switch code := malladmin.Code(err); code {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case "mall_goods_in_use":
		a.writeError(c, http.StatusNotFound, "mall_goods_in_use", "商品仍被订单引用")
	case "mall_order_not_pending":
		a.writeError(c, http.StatusUnprocessableEntity, "mall_order_not_pending", "订单已非待发放状态")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *MallApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
