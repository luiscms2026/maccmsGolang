// Package couponadmin is the HTTP adapter for the D18 优惠券后台 CRUD slice
// (v11 app/admin/controller/Coupon.php, app/admin/route/route.php:784-794,
// reference/raw/trace.tsv V37554/V37632/V37666/V37712/V37753). It maps the
// already-implemented couponadmin.AdminService
// (service/points/couponadmin/admin.go — List/Detail/Create/Update/Delete/
// DeleteMany + PermissionPoints, S91800) to the /admin/coupons route family:
//
//	GET    /admin/coupons      List       (coupon.read)
//	POST   /admin/coupons      Create     (coupon.create) — 201
//	PUT    /admin/coupons/:id  Update     (coupon.update)
//	DELETE /admin/coupons/:id  Delete     (coupon.delete)
//	DELETE /admin/coupons      DeleteMany (coupon.delete, 批量 destroyBatch)
//
// v11 has no GET /admin/coupons/:id (show) route, so the service's Detail
// method is deliberately not routed here (it exists for the admin UI edit-form
// read and future wiring — service/points/couponadmin/admin.go documents this).
//
// Permission points follow v11 route.php:784-794 — coupon.read / coupon.create
// / coupon.update / coupon.delete. The canonical Casbin (path, method) actions
// for those points are declared here and enforced against the actor's
// permission set before any service call, mirroring v11 AdminPermission. The
// adapter maps the service's sentinel errors to the v11 machine codes:
//
//	validation_failed  → 422
//	not_found          → 404
//	coupon_in_use      → 422 (Go-side hardening: deleting a coupon still
//	                      referenced by coupon_user is rejected)
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the milestone/taskadmin admin slices. This file does
// not register routes into the global router (shared wiring stays with the
// integrator); InitCouponAdminRouter exposes the route group for mounting and
// tests. The coupon.* permission points are likewise registered into
// permissions.DefaultCatalog() by the integrator (couponadmin.PermissionPoints
// returns the entries); this adapter only declares and enforces them.
package couponadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	couponadminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/couponadmin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coupon.* permission points (v11 routes.tsv
// 784-794). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
var (
	couponListAction        = permissions.Action{Path: "/admin/coupons", Method: http.MethodGet}
	couponCreateAction      = permissions.Action{Path: "/admin/coupons", Method: http.MethodPost}
	couponUpdateAction      = permissions.Action{Path: "/admin/coupons/:id", Method: http.MethodPut}
	couponDeleteAction      = permissions.Action{Path: "/admin/coupons/:id", Method: http.MethodDelete}
	couponBatchDeleteAction = permissions.Action{Path: "/admin/coupons", Method: http.MethodDelete}
)

// couponIDMax mirrors v11 CouponIdsValidate (concerns strict_uint, same upper
// bound as `coupon.id` integer unsigned): each batch-delete id must lie in
// [1, 4294967295].
const couponIDMax = 4294967295

// CouponAdminService is the minimal slice of couponadminsvc.Service this adapter
// needs. A concrete *couponadminsvc.Service satisfies it; defining the interface
// here keeps the adapter decoupled from the service's full surface and lets
// tests inject a spy for the error path. Detail is part of the contract (the
// task maps the full AdminService surface) but is not routed: v11 has no
// GET /admin/coupons/:id, so the adapter never calls it.
type CouponAdminService interface {
	List(ctx context.Context, f couponadminsvc.ListFilter, page, perPage int) ([]couponadminsvc.AdminCoupon, int, error)
	Detail(ctx context.Context, id int64) (*couponadminsvc.AdminCoupon, error)
	Create(ctx context.Context, in couponadminsvc.WriteInput) (*couponadminsvc.AdminCoupon, error)
	Update(ctx context.Context, id int64, in couponadminsvc.WriteInput) (*couponadminsvc.AdminCoupon, error)
	Delete(ctx context.Context, id int64) error
	DeleteMany(ctx context.Context, ids []int64) (int, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// CouponAdminApi is the HTTP adapter for the /admin/coupons route family.
type CouponAdminApi struct {
	svc   CouponAdminService
	actor ActorResolver
}

// NewCouponAdminApi builds the adapter. svc and actor are required: a nil actor
// forces default deny (403), and a nil svc is a programming error surfaced as
// 500 on first use.
func NewCouponAdminApi(svc CouponAdminService, actor ActorResolver) *CouponAdminApi {
	return &CouponAdminApi{svc: svc, actor: actor}
}

// InitCouponAdminRouter mounts the /admin/coupons route family
// (reference/raw/routes.tsv 784-794) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream;
// the relative path is "coupons" so mounting under the shared "/admin" business
// group yields /admin/coupons. It does not touch the global router (shared
// wiring stays with the integrator).
func InitCouponAdminRouter(group *gin.RouterGroup, api *CouponAdminApi) {
	group.GET("coupons", api.List)
	group.POST("coupons", api.Create)
	group.PUT("coupons/:id", api.Update)
	group.DELETE("coupons/:id", api.Delete)
	group.DELETE("coupons", api.DeleteMany)
}

// couponDTO is the wire shape of one coupon row (v11 CouponService::format):
// id/name/type/value/min_price/scene/total/received/used/per_user/status plus
// target (the decoded coupon.target JSON — array/object or null) and the
// start_at/end_at/created_at datetime strings (or null). value/min_price are
// the decimal(10,2) column strings exactly as stored.
type couponDTO struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Value     string  `json:"value"`
	MinPrice  string  `json:"min_price"`
	Scene     string  `json:"scene"`
	Target    any     `json:"target"`
	Total     int64   `json:"total"`
	Received  int64   `json:"received"`
	Used      int64   `json:"used"`
	PerUser   int     `json:"per_user"`
	StartAt   *string `json:"start_at"`
	EndAt     *string `json:"end_at"`
	Status    int     `json:"status"`
	CreatedAt string  `json:"created_at"`
}

func toDTO(c couponadminsvc.AdminCoupon) couponDTO {
	return couponDTO{
		ID:        c.ID,
		Name:      c.Name,
		Type:      c.Type,
		Value:     c.Value,
		MinPrice:  c.MinPrice,
		Scene:     c.Scene,
		Target:    decodeTarget(c.Target),
		Total:     c.Total,
		Received:  c.Received,
		Used:      c.Used,
		PerUser:   c.PerUser,
		StartAt:   formatTime(c.StartAt),
		EndAt:     formatTime(c.EndAt),
		Status:    c.Status,
		CreatedAt: c.CreatedAt,
	}
}

// List handles GET /admin/coupons: paginated (id desc) with
// {items, pagination:{page, per_page, total, total_pages}}, optionally narrowed
// by status/scene/type/validity/wd (v11 Coupon::index). The query-key whitelist
// and per-field rules are enforced by the service's DecodeAdminCouponQuery: an
// unknown key or a bad field value is 422 validation_failed. Coarse point:
// coupon.read.
func (a *CouponAdminApi) List(c *gin.Context) {
	if !a.authorized(c, couponListAction) {
		return
	}
	q, err := couponadminsvc.DecodeAdminCouponQuery(queryParams(c))
	if err != nil {
		a.invalid(c)
		return
	}

	items, total, err := a.svc.List(c.Request.Context(), q.Filter, q.Page, q.PerPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	out := make([]couponDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toDTO(it))
	}
	a.writePaginated(c, out, q.Page, q.PerPage, total)
}

// Create handles POST /admin/coupons: create one coupon (whole-row). name/type/
// value are required; the service applies the v11 defaults for the optional
// fields (min_price "0.00", scene all, total 0, per_user forced to 1, status 1,
// start/end unbounded) and enforces the value rules. A violation is 422
// validation_failed. On success it returns 201 with the full row (v11
// Coupon::store). Coarse point: coupon.create.
func (a *CouponAdminApi) Create(c *gin.Context) {
	if !a.authorized(c, couponCreateAction) {
		return
	}
	in, ok := a.writeInput(c)
	if !ok {
		return
	}
	created, err := a.svc.Create(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{
		Code: response.SUCCESS,
		Data: toDTO(*created),
		Msg:  "成功",
	})
}

// Update handles PUT /admin/coupons/:id: a full replace (v11 CouponWriteValidate
// has no sceneUpdate), so name/type/value are required and the settable columns
// are rewritten. An invalid field is 422 (before the existence check, mirroring
// v11's validate-before-findOrFail order); a missing id with a valid payload is
// 404 not_found. received/used/created_at are server-maintained and preserved
// by the store. Coarse point: coupon.update.
func (a *CouponAdminApi) Update(c *gin.Context) {
	if !a.authorized(c, couponUpdateAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.writeInput(c)
	if !ok {
		return
	}
	updated, err := a.svc.Update(c.Request.Context(), id, in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toDTO(*updated), c)
}

// Delete handles DELETE /admin/coupons/:id. A missing id is 404 not_found and a
// still-referenced coupon (coupon_user rows exist) is 422 coupon_in_use
// (Go-side hardening; v11 deletes and leaves orphan coupon_user rows, but the
// task contract requires the guard). On success it returns an empty data object
// (v11 ApiResponse::ok((object) [])). Coarse point: coupon.delete.
func (a *CouponAdminApi) Delete(c *gin.Context) {
	if !a.authorized(c, couponDeleteAction) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.svc.Delete(c.Request.Context(), id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{}, c)
}

// DeleteMany handles DELETE /admin/coupons: a batch {ids: int[]} physical
// delete (deduped, 1..1000 positive ints in [1, 4294967295]) returning the
// deleted count as {deleted: n} (v11 Coupon::destroyBatch). Referenced ids are
// skipped (never orphaned); absent ids are skipped; the count only reflects rows
// actually deleted. Coarse point: coupon.delete.
func (a *CouponAdminApi) DeleteMany(c *gin.Context) {
	if !a.authorized(c, couponBatchDeleteAction) {
		return
	}
	ids, ok := a.deleteManyInput(c)
	if !ok {
		return
	}
	deleted, err := a.svc.DeleteMany(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *CouponAdminApi) authorized(c *gin.Context, action permissions.Action) bool {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// writeInput parses and type-checks the POST/PUT body (v11 CouponWriteValidate).
// Both operations are a full replace: name/type/value must be present, and each
// present field must be the right JSON type (string for the text fields, exact
// integer for total/per_user/status, string-or-number for the decimal value/
// min_price, array/object for target). The value rules (type ∈ {amount,discount},
// amount value>0, discount 0<ratio<1, scene ∈ {all,recharge,vip}, min_price ≥0,
// total ≥0, status ∈ {0,1}, the target shape, start_at<end_at) are enforced by
// the service; the adapter enforces the JSON shape and field types. per_user,
// when present, must be an integer ≥1 (v11 CouponWriteValidate) and is then
// ignored (v11 normalize hardcodes per_user to 1, issue #823).
func (a *CouponAdminApi) writeInput(c *gin.Context) (couponadminsvc.WriteInput, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return couponadminsvc.WriteInput{}, false
	}

	var in couponadminsvc.WriteInput

	if raw, present := body["name"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.Name = s
	} else {
		a.invalid(c)
		return couponadminsvc.WriteInput{}, false
	}

	if raw, present := body["type"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.Type = s
	} else {
		a.invalid(c)
		return couponadminsvc.WriteInput{}, false
	}

	if raw, present := body["value"]; present {
		s, ok := stringOrNumber(raw)
		if !ok {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.Value = s
	} else {
		a.invalid(c)
		return couponadminsvc.WriteInput{}, false
	}

	if raw, present := body["min_price"]; present {
		s, ok := stringOrNumber(raw)
		if !ok {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.MinPrice = s
	}
	if raw, present := body["scene"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.Scene = s
	}
	if raw, present := body["target"]; present {
		s, ok := targetField(raw)
		if !ok {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.Target = s
	}
	if raw, present := body["total"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.Total = n
	}
	// per_user is validated (v11 `integer|egt:1`) but discarded: the service
	// hardcodes per_user=1 on write (issue #823).
	if raw, present := body["per_user"]; present {
		n, isInt := intField(raw)
		if !isInt || n < 1 {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
	}
	if raw, present := body["start_at"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.StartAt = s
	}
	if raw, present := body["end_at"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		in.EndAt = s
	}
	if raw, present := body["status"]; present {
		n, isInt := intField(raw)
		if !isInt {
			a.invalid(c)
			return couponadminsvc.WriteInput{}, false
		}
		v := int(n)
		in.Status = &v
	}

	return in, true
}

// deleteManyInput parses the DELETE /admin/coupons body {ids: int[]}, enforcing
// v11 CouponIdsValidate: ids must be present, a JSON array (list, not object),
// 1..1000 elements, each an exact positive integer in [1, 4294967295]. The
// dedupe rule is applied by the service (DeleteMany dedupes ids).
func (a *CouponAdminApi) deleteManyInput(c *gin.Context) ([]int64, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 || len(arr) > 1000 {
		a.invalid(c)
		return nil, false
	}
	ids := make([]int64, 0, len(arr))
	for _, v := range arr {
		n, ok := v.(json.Number)
		if !ok {
			a.invalid(c)
			return nil, false
		}
		i, err := n.Int64()
		if err != nil || i < 1 || i > couponIDMax {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, i)
	}
	return ids, true
}

// pathID parses and validates the :id path parameter. v11 declares the route
// with pattern \d+, so a non-digit id does not match the route at all (404
// not_found, the framework 404 distinct from a missing row).
func (a *CouponAdminApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if raw == "" {
		a.notFound(c)
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			a.notFound(c)
			return 0, false
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.notFound(c)
		return 0, false
	}
	return n, true
}

// queryParams snapshots the request query into a single-valued map (the shape
// DecodeAdminCouponQuery expects: one value per key, url.Values.Get semantics),
// so the service enforces the /admin/coupons key whitelist and per-field rules.
func queryParams(c *gin.Context) map[string]string {
	q := c.Request.URL.Query()
	if len(q) == 0 {
		return nil
	}
	out := make(map[string]string, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer total/status/ids keep exactness). It returns (nil,
// false) for a malformed body or a non-object top level.
func decodeJSONObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// intField parses a JSON value as an exact integer (json.Number). ok=false when
// the value is not a JSON number or has a fractional part (v11 `integer` rule).
func intField(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}

// stringOrNumber parses a JSON value as a decimal string, mirroring v11's
// `float` rule + `(string)` cast: a JSON string passes through, a JSON number
// (json.Number) renders its exact literal ("10" → "10", "0.9" → "0.9"). Any
// other type (bool/null/object/array) is rejected.
func stringOrNumber(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	default:
		return "", false
	}
}

// targetField maps the request `target` to the service's raw-JSON-string form,
// mirroring v11 CouponService::normalize's `json_encode((array)$data['target'])`:
// null is the unlimited sentinel (""), an array/object is re-encoded to its JSON
// text, and any scalar (v11 `array` rule rejects it) is 422. The service's
// validateTarget enforces the scene-specific shape.
func targetField(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case []any, map[string]any:
		b, err := json.Marshal(x)
		if err != nil {
			return "", false
		}
		return string(b), true
	default:
		return "", false
	}
}

// decodeTarget decodes the raw coupon.target JSON string into an arbitrary JSON
// value (array/object), returning nil for an empty string or invalid JSON —
// matching v11 format()'s json_decode((string)$row['target'], true).
func decodeTarget(raw string) any {
	if raw == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil
	}
	return v
}

// formatTime renders a *time.Time as the v11 DATETIME string, or nil for null.
func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format("2006-01-02 15:04:05")
	return &s
}

// writePaginated emits the GVA success data shape
// {items, pagination:{page, per_page, total, total_pages}}.
func (a *CouponAdminApi) writePaginated(c *gin.Context, items any, page, perPage, total int) {
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// writeServiceError maps the coupon admin-service sentinel errors to the v11
// machine codes and HTTP statuses (validation_failed / coupon_in_use → 422,
// not_found → 404). Any other error (storage failure, programming error) falls
// through to 500.
func (a *CouponAdminApi) writeServiceError(c *gin.Context, err error) {
	switch code := couponadminsvc.AdminCode(err); code {
	case couponadminsvc.CodeAdminNotFound:
		a.writeError(c, http.StatusNotFound, code, "优惠券不存在")
	case couponadminsvc.CodeAdminValidation, couponadminsvc.CodeCouponInUse:
		a.writeError(c, http.StatusUnprocessableEntity, code, messageFor(code))
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries. coupon_in_use is Go-side
// hardening without a v11 entry.
func messageFor(code string) string {
	switch code {
	case couponadminsvc.CodeAdminValidation:
		return "参数校验失败"
	case couponadminsvc.CodeCouponInUse:
		return "该优惠券仍被领取记录引用，无法删除"
	default:
		return "内部错误"
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *CouponAdminApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, couponadminsvc.CodeAdminValidation, "参数校验失败")
}

// notFound writes the 404 not_found envelope (route mismatch / missing row).
func (a *CouponAdminApi) notFound(c *gin.Context) {
	a.writeError(c, http.StatusNotFound, couponadminsvc.CodeAdminNotFound, "优惠券不存在")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// milestone/taskadmin admin slices).
func (a *CouponAdminApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
