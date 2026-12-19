// Package ledgeradmin is the HTTP adapter for the D18 积分台账后台 read/adjust/
// delete slice (v11 app/admin/controller/Points.php:39,67,94,122,
// reference/raw/routes.tsv 555-558, trace.tsv V34642/V34702/V34787/V34849). It
// maps the already-implemented ledgeradmin service
// (service/points/ledgeradmin — AdminLedger / AdminDeleteLedger) and the ledger
// service's AdminAdjust (service/points/ledger/service.go:181) to the /admin
// route family:
//
//	GET    /admin/users/:id/points/ledger  UserLedger  (points.read)   — V34642
//	POST   /admin/users/:id/points/adjust  Adjust      (points.update) — V34702
//	GET    /admin/points/ledger            Ledger      (points.read)   — V34787
//	DELETE /admin/points/ledger            DeleteLedger(points.delete) — V34849
//
// Permission points follow v11 route.php:737,739,741,1457 — points.read /
// points.update / points.delete. The canonical Casbin (path, method) actions
// for those points are declared here and enforced against the actor's
// permission set BEFORE any service access (权限前置), mirroring v11
// AdminPermission and the sibling taskadmin/milestone/live admin slices. The
// adapter maps the two service layers' sentinel errors to the v11 machine
// codes:
//
//	forbidden                     → 403 (points.read/update/delete missing)
//	validation_failed             → 422 (shape rule, delta out of bound, …)
//	not_found                     → 404 (target member does not exist)
//	too_many_requests             → 429 (admin-adjust rate limit exceeded)
//	points_insufficient_balance   → 422
//
// The response envelope is the admin-side GVA envelope (code/data/msg), matching
// cmsadmin.ConfigApi and the taskadmin/milestone/live admin slices. This file
// does not register routes into the global router (shared wiring stays with the
// integrator); InitAdminRouter exposes the route group for mounting and tests.
//
// # Permission-point ownership
//
// This adapter is the single source for the three points the four endpoints
// consume: PermissionPoints() below returns the complete points.read /
// points.update / points.delete name→actions mapping, and the integrator
// registers it into permissions.DefaultCatalog() alongside the sibling admin
// slices. The service slice's own PermissionPoints()
// (service/points/ledgeradmin/admin.go) only declares points.read /
// points.delete — it deliberately leaves points.update out because it is owned
// by ledger.Service.AdminAdjust (the adjust endpoint this adapter mounts), and
// the ledger service declares no permission points of its own. The integrator
// must therefore register this adapter's PermissionPoints() (the complete set)
// rather than the service slice's partial one, so a non-super-admin role can
// actually be granted points.update. This adapter only declares and enforces
// the points; it never mutates the shared catalog, menus or routes.
package ledgeradmin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	ledgersvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	ledgeradminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/points/ledgeradmin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the points.read / points.update / points.delete
// permission points (v11 route.php 737,739,741,1457). A role holding a point
// carries exactly these (path, method) policies; the super-admin Wildcard
// authorizes all of them via Set.Allows. PermissionPoints() below reuses these
// same values, so the point catalog and the runtime check can never drift
// apart.
var (
	userLedgerAction   = permissions.Action{Path: "/admin/users/:id/points/ledger", Method: http.MethodGet}
	adjustAction       = permissions.Action{Path: "/admin/users/:id/points/adjust", Method: http.MethodPost}
	ledgerListAction   = permissions.Action{Path: "/admin/points/ledger", Method: http.MethodGet}
	ledgerDeleteAction = permissions.Action{Path: "/admin/points/ledger", Method: http.MethodDelete}
)

// PermissionPoints returns the points.read / points.update / points.delete
// permission-catalog entries (D01 permissions.Point) for the four endpoints
// this adapter mounts. It is the complete mapping the integrator registers
// into permissions.DefaultCatalog(); the service slice's
// service/points/ledgeradmin.PermissionPoints() omits points.update and is
// superseded by this list. Group is "points" (mirroring the service slice and
// v11 AdminPermissionCatalogService). Menu is left empty: the GVA menu that
// gates the admin points page is not seeded yet, so these points grant API
// actions without controlling a menu until the menu wiring lands. The returned
// slice is freshly allocated; callers may not share it across mutation.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  "points.read",
			Group: "points",
			Actions: []permissions.Action{
				userLedgerAction,
				ledgerListAction,
			},
		},
		{
			Name:    "points.update",
			Group:   "points",
			Actions: []permissions.Action{adjustAction},
		},
		{
			Name:    "points.delete",
			Group:   "points",
			Actions: []permissions.Action{ledgerDeleteAction},
		},
	}
}

// remarkMax / idempotencyKeyMax are the v11 AdminPointsAdjustValidate shape
// bounds: remark is an optional string of at most 100 characters, and
// idempotency_key is a required non-empty string of at most 120 characters
// (character count, matching ThinkPHP's mb_strlen-based `max` rule —
// utf8.RuneCount). The `require` rule rejects an empty idempotency_key with
// 422 before any ledger write.
const (
	remarkMax         = 100
	idempotencyKeyMax = 120
)

// LedgerAdminService is the minimal slice of ledgeradminsvc.Service this
// adapter needs for the two read/delete endpoints. A concrete
// *ledgeradminsvc.Service satisfies it; defining the interface here keeps the
// adapter decoupled from the service's full surface and lets tests inject a
// fake for the error paths.
type LedgerAdminService interface {
	AdminLedger(ctx context.Context, f ledgeradminsvc.Filter) (*ledgeradminsvc.AdminLedgerPage, error)
	AdminDeleteLedger(ctx context.Context, target ledgeradminsvc.DeleteTarget) (int64, error)
}

// AdjustService is the minimal slice of ledgersvc.Service this adapter needs
// for the manual-adjust endpoint. A concrete *ledgersvc.Service satisfies it.
type AdjustService interface {
	AdminAdjust(ctx context.Context, adminID, targetUID, delta int64, remark, idempotencyKey string) (*ledgersvc.Entry, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// AdminApi is the HTTP adapter for the /admin/users/:id/points/* and
// /admin/points/ledger route families.
type AdminApi struct {
	ledger LedgerAdminService
	adjust AdjustService
	actor  ActorResolver
}

// NewAdminApi builds the adapter. ledger and adjust are required (a nil value
// is a programming error surfaced as 500 on first authorized use); actor may
// be nil to deny every request (403, default deny).
func NewAdminApi(ledger LedgerAdminService, adjust AdjustService, actor ActorResolver) *AdminApi {
	return &AdminApi{ledger: ledger, adjust: adjust, actor: actor}
}

// InitAdminRouter mounts the four endpoints (reference/raw/routes.tsv 555-558)
// onto the given router group. The caller owns the group prefix (/admin) and
// the JWT + permission middleware upstream; the relative paths are
// "users/:id/points/ledger", "users/:id/points/adjust" and "points/ledger" so
// mounting under the shared "/admin" business group yields the v11 paths. It
// does not touch the global router (shared wiring stays with the integrator).
func InitAdminRouter(group *gin.RouterGroup, api *AdminApi) {
	group.GET("users/:id/points/ledger", api.UserLedger)
	group.POST("users/:id/points/adjust", api.Adjust)
	group.GET("points/ledger", api.Ledger)
	group.DELETE("points/ledger", api.DeleteLedger)
}

// ledgerItemDTO is the wire shape of one admin points_log row (v11
// PointsLedgerService::formatRow plus the admin commission_level, issue #822).
// commission_level is always emitted (null for non-commission rows) because v11
// sets it unconditionally in adminLedger; user_name is the cross-domain 08
// member join the ledgeradmin service deliberately left out (this slice returns
// user_id only — see service/points/ledgeradmin/admin.go "Out of scope").
type ledgerItemDTO struct {
	ID              int64  `json:"id"`
	UserID          int64  `json:"user_id"`
	Delta           int64  `json:"delta"`
	BalanceAfter    int64  `json:"balance_after"`
	BizType         string `json:"biz_type"`
	BizID           string `json:"biz_id"`
	Remark          string `json:"remark"`
	CommissionLevel *int   `json:"commission_level"`
	CreatedAt       string `json:"created_at"`
}

func toLedgerItemDTO(it ledgeradminsvc.AdminLedgerItem) ledgerItemDTO {
	return ledgerItemDTO{
		ID:              it.ID,
		UserID:          it.UserID,
		Delta:           it.Delta,
		BalanceAfter:    it.BalanceAfter,
		BizType:         it.BizType,
		BizID:           it.BizID,
		Remark:          it.Remark,
		CommissionLevel: it.CommissionLevel,
		CreatedAt:       it.CreatedAt,
	}
}

// adjustDTO is the wire shape of a manual-adjust result (v11
// PointsLedgerService::format — the write path, so it carries
// idempotent_replay). The flag is always emitted (v11 format() sets it
// unconditionally), so it must not use omitempty.
type adjustDTO struct {
	ID               int64  `json:"id"`
	UserID           int64  `json:"user_id"`
	Delta            int64  `json:"delta"`
	BalanceAfter     int64  `json:"balance_after"`
	BizType          string `json:"biz_type"`
	BizID            string `json:"biz_id"`
	Remark           string `json:"remark"`
	CreatedAt        string `json:"created_at"`
	IdempotentReplay bool   `json:"idempotent_replay"`
}

func toAdjustDTO(e ledgersvc.Entry) adjustDTO {
	return adjustDTO{
		ID:               e.ID,
		UserID:           e.UserID,
		Delta:            e.Delta,
		BalanceAfter:     e.BalanceAfter,
		BizType:          e.BizType,
		BizID:            e.BizID,
		Remark:           e.Remark,
		CreatedAt:        e.CreatedAt,
		IdempotentReplay: e.IdempotentReplay,
	}
}

// UserLedger handles GET /admin/users/:id/points/ledger: one member's ledger,
// read-only, filtered by the optional biz_type / start_date / end_date keys and
// paginated. The user_id is pinned from the path (v11 Points::userLedger, which
// passes user_id = id into adminLedger); only biz_type/start_date/end_date/
// page/per_page are accepted as query keys (v11 PointsLedgerListValidate +
// array_diff_key). Coarse point: points.read.
func (a *AdminApi) UserLedger(c *gin.Context) {
	if _, _, ok := a.authorized(c, userLedgerAction); !ok {
		return
	}
	uid, ok := a.pathID(c)
	if !ok {
		return
	}
	f, ok := a.userLedgerQuery(c, uid)
	if !ok {
		return
	}

	if a.ledger == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	page, err := a.ledger.AdminLedger(c.Request.Context(), f)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writePaginated(c, page)
}

// Adjust handles POST /admin/users/:id/points/adjust: the backend manual
// adjustment. The body is {delta, remark?, idempotency_key} (v11
// AdminPointsAdjustValidate + array_diff_key); the adapter enforces the shape
// (delta a required exact integer, remark an optional ≤100-character string,
// idempotency_key a required non-empty ≤120-character string, unknown keys
// rejected). The service enforces delta≠0, |delta| ≤ admin_adjust_max (422),
// the per-operator rate limit (429) and the target account's existence (404).
// The resolved admin id becomes the ledger row's biz_id (v11 adminAdjust).
// Coarse point: points.update.
func (a *AdminApi) Adjust(c *gin.Context) {
	id, _, ok := a.authorized(c, adjustAction)
	if !ok {
		return
	}
	uid, ok := a.pathID(c)
	if !ok {
		return
	}
	in, ok := a.adjustInput(c)
	if !ok {
		return
	}

	if a.adjust == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	entry, err := a.adjust.AdminAdjust(c.Request.Context(), int64(id), uid, in.Delta, in.Remark, in.IdempotencyKey)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toAdjustDTO(*entry), c)
}

// Ledger handles GET /admin/points/ledger: the global ledger list, read-only,
// filtered by the optional user_id / biz_type / commission_level / start_date /
// end_date keys and paginated (v11 Points::index + AdminPointsGlobalLedgerList
// Validate). The full v11 query-key whitelist is enforced by
// ledgeradminsvc.DecodeAdminLedgerQuery. Coarse point: points.read.
func (a *AdminApi) Ledger(c *gin.Context) {
	if _, _, ok := a.authorized(c, ledgerListAction); !ok {
		return
	}
	f, ok := a.ledgerQuery(c)
	if !ok {
		return
	}

	if a.ledger == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	page, err := a.ledger.AdminLedger(c.Request.Context(), f)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writePaginated(c, page)
}

// DeleteLedger handles DELETE /admin/points/ledger: the batch delete, taking
// exactly one of {ids: [1..1000 positive ints]} or {all: true} (v11
// BatchDeleteTarget::parse). It deletes points_log rows only and never touches
// user.points / points_froze; the response is {deleted: n} (v11
// Points::destroy). Coarse point: points.delete.
func (a *AdminApi) DeleteLedger(c *gin.Context) {
	if _, _, ok := a.authorized(c, ledgerDeleteAction); !ok {
		return
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.invalid(c)
		return
	}
	target, err := ledgeradminsvc.DecodeDeleteTarget(raw)
	if err != nil {
		a.writeDecodeError(c, err)
		return
	}

	if a.ledger == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	deleted, err := a.ledger.AdminDeleteLedger(c.Request.Context(), target)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action (权限前置). It returns
// the actor id and set, or writes the failure response (401 unauthorized / 403
// forbidden) and returns ok=false before any validation or service access.
func (a *AdminApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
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

// userLedgerQuery parses GET /admin/users/:id/points/ledger query params. It
// first rejects any query key outside the v11 PointsLedgerListValidate
// whitelist (biz_type/start_date/end_date/page/per_page — no user_id, no
// commission_level), then reuses the service's DecodeAdminLedgerQuery for the
// field parsing and pins user_id from the path.
func (a *AdminApi) userLedgerQuery(c *gin.Context, uid int64) (ledgeradminsvc.Filter, bool) {
	params := queryMap(c)
	for k := range params {
		switch k {
		case "biz_type", "start_date", "end_date", "page", "per_page":
		default:
			a.invalid(c)
			return ledgeradminsvc.Filter{}, false
		}
	}
	f, err := ledgeradminsvc.DecodeAdminLedgerQuery(params)
	if err != nil {
		a.writeDecodeError(c, err)
		return ledgeradminsvc.Filter{}, false
	}
	f.UserID = &uid
	return f, true
}

// ledgerQuery parses GET /admin/points/ledger query params via the service's
// DecodeAdminLedgerQuery (the full v11 AdminPointsGlobalLedgerListValidate
// whitelist + array_diff_key rejection).
func (a *AdminApi) ledgerQuery(c *gin.Context) (ledgeradminsvc.Filter, bool) {
	f, err := ledgeradminsvc.DecodeAdminLedgerQuery(queryMap(c))
	if err != nil {
		a.writeDecodeError(c, err)
		return ledgeradminsvc.Filter{}, false
	}
	return f, true
}

// adjustInput parses and type-checks the POST /admin/users/:id/points/adjust
// body (v11 AdminPointsAdjustValidate + array_diff_key). delta is a required
// exact integer (json.Number), remark is an optional string ≤100 characters,
// idempotency_key is a required non-empty string ≤120 characters, and any
// unknown key is rejected (422). The value rules (delta≠0, |delta| ≤
// admin_adjust_max) are enforced by the service.
func (a *AdminApi) adjustInput(c *gin.Context) (adjustInput, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return adjustInput{}, false
	}
	for k := range body {
		switch k {
		case "delta", "remark", "idempotency_key":
		default:
			a.invalid(c)
			return adjustInput{}, false
		}
	}

	var in adjustInput

	raw, present := body["delta"]
	if !present {
		a.invalid(c)
		return adjustInput{}, false
	}
	n, isInt := intField(raw)
	if !isInt {
		a.invalid(c)
		return adjustInput{}, false
	}
	in.Delta = n

	if raw, present := body["remark"]; present {
		s, isStr := raw.(string)
		if !isStr {
			a.invalid(c)
			return adjustInput{}, false
		}
		if utf8.RuneCountInString(s) > remarkMax {
			a.invalid(c)
			return adjustInput{}, false
		}
		in.Remark = s
	}

	raw, present = body["idempotency_key"]
	if !present {
		a.invalid(c)
		return adjustInput{}, false
	}
	s, isStr := raw.(string)
	if !isStr {
		a.invalid(c)
		return adjustInput{}, false
	}
	// v11 AdminPointsAdjustValidate `require` rejects an empty idempotency_key
	// (ThinkPHP `!empty($value)`), so an empty string must 422 here — never be
	// forwarded to the service, where it would otherwise land a real ledger row.
	if s == "" {
		a.invalid(c)
		return adjustInput{}, false
	}
	if utf8.RuneCountInString(s) > idempotencyKeyMax {
		a.invalid(c)
		return adjustInput{}, false
	}
	in.IdempotencyKey = s

	return in, true
}

// adjustInput is the resolved POST /admin/users/:id/points/adjust payload.
type adjustInput struct {
	Delta          int64
	Remark         string
	IdempotencyKey string
}

// pathID parses and validates the :id path parameter (the target member id).
// v11 declares the route with pattern \d+, so a non-digit id does not match the
// route at all (404 not_found, the framework 404 distinct from a missing row).
func (a *AdminApi) pathID(c *gin.Context) (int64, bool) {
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

// queryMap collapses the request query into a single-valued map (url.Values.Get
// semantics: the first value per key), the shape DecodeAdminLedgerQuery expects.
func queryMap(c *gin.Context) map[string]string {
	q := c.Request.URL.Query()
	params := make(map[string]string, len(q))
	for k := range q {
		params[k] = q.Get(k)
	}
	return params
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so the integer delta keeps exactness). It returns (nil, false)
// for a malformed body or a non-object top level.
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

// writePaginated emits the GVA success data shape
// {items, pagination:{page, per_page, total, total_pages}}.
func (a *AdminApi) writePaginated(c *gin.Context, page *ledgeradminsvc.AdminLedgerPage) {
	total := page.Total
	perPage := page.PerPage
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	items := make([]ledgerItemDTO, 0, len(page.Items))
	for _, it := range page.Items {
		items = append(items, toLedgerItemDTO(it))
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page.Page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// writeServiceError maps both service layers' sentinel errors to the v11
// machine codes and HTTP statuses. ledgeradmin errors (forbidden /
// validation_failed) are checked first, then ledger errors (validation_failed /
// not_found / too_many_requests / points_insufficient_balance /
// points_biz_type_invalid / internal_error). Any other error falls through to
// 500.
func (a *AdminApi) writeServiceError(c *gin.Context, err error) {
	if code := ledgeradminsvc.Code(err); code != "" {
		a.writeError(c, ledgeradminsvc.HTTPStatus(err), code, messageFor(code))
		return
	}
	if code := ledgersvc.Code(err); code != "" {
		a.writeError(c, statusFor(code), code, messageFor(code))
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
}

// writeDecodeError maps a decode-layer error (always validation_failed, 422).
func (a *AdminApi) writeDecodeError(c *gin.Context, _ error) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// statusFor maps a v11 ledger machine code to its HTTP status.
func statusFor(code string) int {
	switch code {
	case "validation_failed", "points_insufficient_balance", "points_biz_type_invalid":
		return http.StatusUnprocessableEntity
	case "not_found":
		return http.StatusNotFound
	case "too_many_requests":
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries (forbidden is the admin
// coarse-permission message used by the sibling admin slices).
func messageFor(code string) string {
	switch code {
	case "forbidden":
		return "权限不足"
	case "validation_failed":
		return "参数校验失败"
	case "not_found":
		return "目标会员不存在"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "points_insufficient_balance":
		return "积分余额不足"
	case "points_biz_type_invalid":
		return "不支持的积分业务类型"
	default:
		return "内部错误"
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *AdminApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// notFound writes the 404 not_found envelope (route mismatch / missing row).
func (a *AdminApi) notFound(c *gin.Context) {
	a.writeError(c, http.StatusNotFound, "not_found", "目标会员不存在")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the sibling
// admin slices).
func (a *AdminApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
