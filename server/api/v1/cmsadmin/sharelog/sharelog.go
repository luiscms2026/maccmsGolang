// Package sharelog is the HTTP adapter for the D11 后台分享日志管理 slice
// (v11 app/admin/controller/ShareLog.php, reference/raw/routes.tsv 353-354,
// trace.tsv V32938/V32997). It maps the already-implemented
// service/social/share.Service.AdminList/AdminDelete to the /admin/share-logs
// route family:
//
//	GET    /admin/share-logs  List    (share.read)   — AdminList (分页 + 筛选)
//	DELETE /admin/share-logs  Destroy (share.delete) — AdminDelete (ids / all)
//
// The coarse permission points share.read / share.delete are enforced here
// against the actor's Casbin permission set BEFORE any service call, mirroring
// v11 AdminPermission. The adapter itself never touches the Store: it only
// resolves the actor, validates the request shape and maps the service's
// sentinel errors. A request without the required permission is 403 forbidden
// and never reads or writes a share_log row (the permission check runs before
// the service, which is the only path to the repository).
//
// The response envelope is the admin-side GVA envelope (code/data/msg, matching
// cmsadmin.ConfigApi, cmsadmin.AdminApi and cmsadmin/notify). The v11
// frontend-native status/error/message/trace_id envelope is applied by the
// integration wiring, not here (raw/gva.md 信封口径).
//
// Validation mirrors v11 ShareLogAdminListValidate / ShareLogIdsValidate /
// ShareLog::destroy():
//
//   - the list query white-list is exactly mid / rid / platform / user_id /
//     page / per_page — any extra key is 422 validation_failed
//     (array_diff_key);
//   - mid must be one of 1,2,3,8,9,11,12 (the shareable modules), rid/user_id
//     strictly positive integers (rid within int32, the share_log.rid column
//     type), platform at most 30 runes, page in [1, 1e9] (v11
//     Pagination::PAGE_MAX) and per_page in [1, 100];
//   - the delete body is exactly one of {ids: int[]} / {all: true} (both or
//     neither → 422); ids is a non-empty list of at most 1000 strict positive
//     JSON integers (deduplicated, matching v11 adminDelete's array_unique);
//     all must be exactly JSON true and may carry the optional mid/rid/
//     platform/user_id filters, no other keys.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the casbin
// share.read / share.delete permission-point registration in the permission
// catalog, the admin-auth ActorResolver concrete wiring (JWT claims + Casbin),
// the user_name/user_portrait decoration (v11 AdminUserDisplay::attach, an
// 08-member user-table concern) and the global route registration. This file
// does not register routes into the global router; InitShareLogRouter exposes
// the route group for mounting and tests.
package sharelog

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	sharesvc "github.com/flipped-aurora/gin-vue-admin/server/service/social/share"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the share.* permission points (v11 routes.tsv
// 353-354). A role holding a point carries exactly these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows.
var (
	shareListAction   = permissions.Action{Path: "/admin/share-logs", Method: http.MethodGet}
	shareDeleteAction = permissions.Action{Path: "/admin/share-logs", Method: http.MethodDelete}
)

// Validation bounds mirror v11 ShareLogAdminListValidate / ShareLogIdsValidate
// / Pagination::PAGE_MAX.
const (
	pageMax     = 1000000000           // v11 Pagination::PAGE_MAX (offset overflow guard)
	perPageMax  = 100                  // v11 per_page.between:1,100
	platformMax = 30                   // v11 platform.max:30 (share_log.platform column width)
	maxBatchIDs = 1000                 // v11 ShareLogIdsValidate ids.max:1000
	maxShareID  = int64(math.MaxInt64) // v11 ids.*.between:1,9223372036854775807
)

// listQueryKeys are the GET /admin/share-logs whitelisted query keys (v11
// ShareLog::LIST_KNOWN_KEYS).
var listQueryKeys = map[string]bool{
	"mid": true, "rid": true, "platform": true, "user_id": true,
	"page": true, "per_page": true,
}

// deleteAllFilterKeys are the DELETE /admin/share-logs all=true filter keys
// (v11 ShareLog::destroy all branch).
var deleteAllFilterKeys = map[string]bool{
	"mid": true, "rid": true, "platform": true, "user_id": true,
}

// AdminService is the minimal slice of share.Service this adapter needs: the
// admin list and delete. A concrete *share.Service satisfies it; exposing only
// these two methods keeps the adapter structurally unable to reach the public
// share Store surface (which belongs to api/v1/social/share).
type AdminService interface {
	AdminList(ctx context.Context, q sharesvc.ListQuery) (*sharesvc.AdminListPage, error)
	AdminDelete(ctx context.Context, ids []int64, all bool, filters sharesvc.DeleteFilters) (int, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Api is the HTTP adapter for the /admin/share-logs route family.
type Api struct {
	svc   AdminService
	actor ActorResolver
}

// NewApi builds the adapter. actor may be nil to force default deny (403); a
// nil svc is a programming error and panics immediately — the endpoint is
// never usable without the service.
func NewApi(svc AdminService, actor ActorResolver) *Api {
	if svc == nil {
		panic("sharelog: nil service")
	}
	return &Api{svc: svc, actor: actor}
}

// InitShareLogRouter mounts the /admin/share-logs route family
// (reference/raw/routes.tsv 353-354) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitShareLogRouter(group *gin.RouterGroup, api *Api) {
	group.GET("share-logs", api.List)
	group.DELETE("share-logs", api.Destroy)
}

// shareLogView is the wire shape of one admin share_log row (v11
// ShareService::formatAdmin). The user_name/user_portrait decoration is a
// separate 08-member concern and not part of this slice.
type shareLogView struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	MID       int8   `json:"mid"`
	RID       int32  `json:"rid"`
	Platform  string `json:"platform"`
	IP        string `json:"ip"`
	ShareDate string `json:"share_date"`
	CreatedAt string `json:"created_at"`
}

// toView projects an admin item into the wire view.
func toView(it sharesvc.AdminItem) shareLogView {
	return shareLogView{
		ID:        it.ID,
		UserID:    it.UserID,
		MID:       it.MID,
		RID:       it.RID,
		Platform:  it.Platform,
		IP:        it.IP,
		ShareDate: it.ShareDate,
		CreatedAt: it.CreatedAt,
	}
}

// List handles GET /admin/share-logs: paginated (created_at DESC, id DESC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated over the admin GVA envelope). Coarse point:
// share.read.
func (a *Api) List(c *gin.Context) {
	if !a.authorized(c, shareListAction) {
		return
	}
	q, ok := a.listQuery(c)
	if !ok {
		return
	}
	res, err := a.svc.AdminList(c.Request.Context(), q)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]shareLogView, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, toView(it))
	}
	totalPages := int64(0)
	if res.PerPage > 0 {
		totalPages = (int64(res.Total) + int64(res.PerPage) - 1) / int64(res.PerPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        res.Page,
			"per_page":    res.PerPage,
			"total":       res.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Destroy handles DELETE /admin/share-logs: {ids: int[]} or {all: true}
// (v11 ShareLog::destroy), mapped to AdminDelete. Coarse point: share.delete.
// It returns {deleted: count}. Re-running the same delete is idempotent: the
// already-deleted rows are absent, so a second delete returns deleted=0 (no
// error), and it never writes back share_count nor removes dynamics.
func (a *Api) Destroy(c *gin.Context) {
	if !a.authorized(c, shareDeleteAction) {
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	ids, all, filters, ok := parseDeleteBody(body)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	deleted, err := a.svc.AdminDelete(c.Request.Context(), ids, all, filters)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns whether
// the request is allowed, writing the failure response (401 unauthorized / 403
// forbidden) otherwise. It runs before any validation and before any service
// (hence store) access.
func (a *Api) authorized(c *gin.Context, action permissions.Action) bool {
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

// listQuery parses the whitelisted query keys (v11 ShareLogAdminListValidate +
// the array_diff_key unknown-key rejection), mirroring ShareLog::index():
// mid/rid/platform/user_id/page/per_page only; anything else is
// validation_failed. page in [1, pageMax], per_page in [1,100]; empty values
// fall back to the defaults / no-filter, matching the sibling adapters.
func (a *Api) listQuery(c *gin.Context) (sharesvc.ListQuery, bool) {
	values := c.Request.URL.Query()
	for k := range values {
		if !listQueryKeys[k] {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return sharesvc.ListQuery{}, false
		}
	}

	q := sharesvc.ListQuery{Page: 1, PerPage: 20}

	if v := values.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return sharesvc.ListQuery{}, false
		}
		q.Page = n
	}
	if v := values.Get("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return sharesvc.ListQuery{}, false
		}
		q.PerPage = n
	}
	if v := values.Get("mid"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || !isKnownMid(n) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return sharesvc.ListQuery{}, false
		}
		m := int8(n)
		q.MID = &m
	}
	if v := values.Get("rid"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > math.MaxInt32 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return sharesvc.ListQuery{}, false
		}
		r := int32(n)
		q.RID = &r
	}
	if v := values.Get("user_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return sharesvc.ListQuery{}, false
		}
		q.UserID = &n
	}
	if v, present := values["platform"]; present {
		plat := ""
		if len(v) > 0 {
			plat = v[0]
		}
		if utf8.RuneCountInString(plat) > platformMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return sharesvc.ListQuery{}, false
		}
		if plat != "" {
			q.Platform = &plat
		}
	}
	return q, true
}

// parseDeleteBody mirrors v11 ShareLog::destroy: exactly one of {ids: int[]} /
// {all: true}, no unknown keys; all must be exactly JSON true; ids must be a
// non-empty JSON list of at most 1000 strict positive JSON ints (deduplicated).
// The all branch accepts the optional mid/rid/platform/user_id filters (each
// validated with the same bounds as the list query). Any violation returns
// ok=false.
func parseDeleteBody(body []byte) (ids []int64, all bool, filters sharesvc.DeleteFilters, ok bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false, filters, false
	}
	_, hasIDs := m["ids"]
	_, hasAll := m["all"]
	if hasIDs == hasAll { // both or neither
		return nil, false, filters, false
	}
	if hasIDs {
		for k := range m {
			if k != "ids" {
				return nil, false, filters, false
			}
		}
		var raw []json.RawMessage
		if err := json.Unmarshal(m["ids"], &raw); err != nil || raw == nil || len(raw) == 0 || len(raw) > maxBatchIDs {
			return nil, false, filters, false
		}
		out := make([]int64, 0, len(raw))
		seen := make(map[int64]struct{}, len(raw))
		for _, item := range raw {
			v, ok := strictPosInt64(item)
			if !ok {
				return nil, false, filters, false
			}
			if _, dup := seen[v]; dup {
				continue
			}
			seen[v] = struct{}{}
			out = append(out, v)
		}
		return out, false, filters, true
	}

	// all branch.
	var b bool
	if err := json.Unmarshal(m["all"], &b); err != nil || !b {
		return nil, false, filters, false
	}
	for k := range m {
		if k != "all" && !deleteAllFilterKeys[k] {
			return nil, false, filters, false
		}
	}
	f, ok := parseDeleteFilters(m)
	if !ok {
		return nil, false, filters, false
	}
	return nil, true, f, true
}

// parseDeleteFilters parses the optional all=true filters (mid/rid/platform/
// user_id) from the already-decoded JSON body map, applying the same bounds as
// the list query. Absent keys leave the corresponding pointer nil (no filter);
// an empty platform is dropped (v11 adminDelete ignores an empty platform).
func parseDeleteFilters(m map[string]json.RawMessage) (sharesvc.DeleteFilters, bool) {
	var f sharesvc.DeleteFilters
	if raw, present := m["mid"]; present {
		n, ok := jsonInt64(raw)
		if !ok || !isKnownMid(n) {
			return f, false
		}
		mid := int8(n)
		f.MID = &mid
	}
	if raw, present := m["rid"]; present {
		n, ok := jsonInt64(raw)
		if !ok || n < 1 || n > math.MaxInt32 {
			return f, false
		}
		rid := int32(n)
		f.RID = &rid
	}
	if raw, present := m["user_id"]; present {
		n, ok := jsonInt64(raw)
		if !ok || n < 1 {
			return f, false
		}
		f.UserID = &n
	}
	if raw, present := m["platform"]; present {
		var plat string
		if err := json.Unmarshal(raw, &plat); err != nil || utf8.RuneCountInString(plat) > platformMax {
			return f, false
		}
		if plat != "" {
			f.Platform = &plat
		}
	}
	return f, true
}

// jsonInt64 decodes a raw JSON value as a strict integer (no fraction,
// exponent, quote or negative). It is used for the all=true numeric filters,
// matching the strict-integer convention of the sibling cmsadmin adapters.
func jsonInt64(raw json.RawMessage) (int64, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	var v int64
	if err := json.Unmarshal(t, &v); err != nil {
		return 0, false
	}
	return v, true
}

// strictPosInt64 mirrors v11 ConcernsStrictIntegers::strictPosInt applied to
// share-log ids (PHP is_int on the JSON-decoded value): only a JSON integer (no
// fraction/exponent/quote/negative) that is strictly positive and within
// int64 qualifies.
func strictPosInt64(raw json.RawMessage) (int64, bool) {
	v, ok := jsonInt64(raw)
	if !ok || v < 1 || v > maxShareID {
		return 0, false
	}
	return v, true
}

// isKnownMid reports whether mid is one of the shareable modules, mirroring
// v11 ShareService::MID_LIST (1=vod 2=art 3=topic 8=actor 9=role 11=website
// 12=manga) — the same set as sharesvc.KnownMIDs.
func isKnownMid(mid int64) bool {
	switch mid {
	case 1, 2, 3, 8, 9, 11, 12:
		return true
	default:
		return false
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
