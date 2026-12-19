// Package playfailadmin is the HTTP adapter for the D02 后台「播放失败反馈」
// 管理 slice (v11 app/admin/controller/PlayFail.php index/updateStatus/
// cleanup/destroy/clear, reference/raw/routes.tsv 176–180, trace.tsv
// V13698/V13777/V13819/V13862/V13900). It maps the already-implemented
// service/vod/playfailadmin.Service to the /admin/play-fails route family:
//
//	GET    /admin/play-fails             List         (playfail.read)
//	DELETE /admin/play-fails             BatchDelete  (playfail.update)
//	PUT    /admin/play-fails/:id/status  UpdateStatus (playfail.update)
//	POST   /admin/play-fails/clear       ClearAll     (playfail.update)
//	POST   /admin/play-fails/cleanup     Cleanup      (playfail.update)
//
// The business rules all live in the reused service slice (which owns the
// permission boundary via its Authorizer and the per-row validation); this
// adapter only performs the v11 controller-level duties:
//
//   - resolve the acting admin's numeric id (ActorResolver; a nil resolver
//     fails closed 403, a Resolve error maps to 401 unauthorized);
//   - the exact wire-level body-shape checks the service comment assigns to the
//     HTTP adapter: the JSON decode of `status`/`ids`/`before` and the v11
//     ConcernsStrictIntegers::strictUint / strictPosInt semantics (rejecting
//     "01"/1.5/1e3/negative/null/object, an empty or >1000 ids list, and the
//     clear endpoint's "body must be empty" rule);
//   - map the service sentinel errors to the GVA admin envelope
//     (validation_failed 422 / not_found 404 / forbidden 403, else 500).
//
// The adapter does not register routes into the global router and does not
// register the playfail.read / playfail.update permission points into the
// Casbin catalog — both are the integrator's serial-wiring concerns.
// InitPlayFailAdminRouter exposes the route group for mounting and tests; the
// caller owns the /admin group prefix and the JWT + permission middleware
// upstream. The issue #2054 batch endpoints (V13943/V13988/V14033/V14078,
// content_batch_task) are a separate slice and deliberately absent.
package playfailadmin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	playfailadminsvc "github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfailadmin"
	"github.com/gin-gonic/gin"
)

// ActorResolver resolves the current admin's numeric id from the request.
// Production wiring supplies a JWT-claims-backed implementation; tests supply a
// synthetic one. A nil resolver denies everything (default deny → 403); a
// non-nil error (unauthenticated / invalid token) maps to 401.
type ActorResolver interface {
	ResolveAdminID(c *gin.Context) (adminID int64, err error)
}

// Api is the HTTP adapter for the /admin/play-fails family. It holds the
// prebuilt playfailadmin.Service (whose Authorizer is already wired by the
// integrator) and the actor resolver; a nil service fails closed (500) on use.
type Api struct {
	svc   *playfailadminsvc.Service
	actor ActorResolver
}

// NewApi builds the adapter. svc may be nil (the handlers then fail closed with
// 500 instead of guessing); actor may be nil to deny every request (default
// deny, mirroring the cmsadmin/mail adapters' fail-closed stance).
func NewApi(svc *playfailadminsvc.Service, actor ActorResolver) *Api {
	return &Api{svc: svc, actor: actor}
}

// InitPlayFailAdminRouter mounts the /admin/play-fails route family
// (reference/raw/routes.tsv 176–180) onto the given router group. The caller
// owns the /admin group prefix and the JWT + permission middleware upstream.
// Static sub-paths (clear/cleanup) are declared before the :id/status param
// route so gin's static-over-param precedence is explicit.
func InitPlayFailAdminRouter(group *gin.RouterGroup, api *Api) {
	group.GET("play-fails", api.List)
	group.DELETE("play-fails", api.BatchDelete)
	group.POST("play-fails/clear", api.ClearAll)
	group.POST("play-fails/cleanup", api.Cleanup)
	group.PUT("play-fails/:id/status", api.UpdateStatus)
}

// ==================================================================
// Handlers.
// ==================================================================

// List handles GET /admin/play-fails (V13698). The service enforces
// playfail.read, validates the whitelisted query shape and paginates.
func (a *Api) List(c *gin.Context) {
	adminID, ok := a.resolveAdmin(c)
	if !ok {
		return
	}
	if !a.requireService(c) {
		return
	}
	page, err := a.svc.List(c.Request.Context(), adminID, listQuery(c))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"items": page.Items,
		"pagination": gin.H{
			"page":        page.Page,
			"per_page":    page.PerPage,
			"total":       page.Total,
			"total_pages": totalPages(page.Total, page.PerPage),
		},
	}, c)
}

// UpdateStatus handles PUT /admin/play-fails/:id/status (V13819). The body is
// exactly {status: 0|1} with strict-uint decode; the service enforces
// playfail.update and the 404 for a missing row.
func (a *Api) UpdateStatus(c *gin.Context) {
	adminID, ok := a.resolveAdmin(c)
	if !ok {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	status, ok := a.bindStatus(c)
	if !ok {
		return
	}
	if !a.requireService(c) {
		return
	}
	item, err := a.svc.UpdateStatus(c.Request.Context(), adminID, id, status)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(item, c)
}

// Cleanup handles POST /admin/play-fails/cleanup (V13900). The body is exactly
// {before: "<datetime>"}; the service enforces playfail.update, the required/
// parseable before and the conditional delete loop.
func (a *Api) Cleanup(c *gin.Context) {
	adminID, ok := a.resolveAdmin(c)
	if !ok {
		return
	}
	before, ok := a.bindBefore(c)
	if !ok {
		return
	}
	if !a.requireService(c) {
		return
	}
	res, err := a.svc.Cleanup(c.Request.Context(), adminID, before)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// ClearAll handles POST /admin/play-fails/clear (V13862). The body must be
// empty (v11 clear's guard); the service enforces playfail.update and clears
// the table in batches.
func (a *Api) ClearAll(c *gin.Context) {
	adminID, ok := a.resolveAdmin(c)
	if !ok {
		return
	}
	if !a.bindEmptyObject(c) {
		return
	}
	if !a.requireService(c) {
		return
	}
	n, err := a.svc.ClearAll(c.Request.Context(), adminID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": n}, c)
}

// BatchDelete handles DELETE /admin/play-fails (V13777). The body is exactly
// {ids: [1..1000 positive ints]} with strict-uint decode; the service enforces
// playfail.update and the list bounds.
func (a *Api) BatchDelete(c *gin.Context) {
	adminID, ok := a.resolveAdmin(c)
	if !ok {
		return
	}
	ids, ok := a.bindIDs(c)
	if !ok {
		return
	}
	if !a.requireService(c) {
		return
	}
	n, err := a.svc.BatchDelete(c.Request.Context(), adminID, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": n}, c)
}

// ==================================================================
// Permission + error mapping.
// ==================================================================

// resolveAdmin resolves the acting admin id. A nil resolver denies the request
// (403); a Resolve error maps to 401 unauthorized.
func (a *Api) resolveAdmin(c *gin.Context) (int64, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	adminID, err := a.actor.ResolveAdminID(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	return adminID, true
}

// requireService fails closed (500) when the adapter was built with a nil
// service, so a misconfigured adapter never silently reports success.
func (a *Api) requireService(c *gin.Context) bool {
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return false
	}
	return true
}

// listQuery converts the raw GET query into the single-valued map the service
// consumes (v11 $this->request->get() first-value semantics). The service owns
// the known-key / value / range validation.
func listQuery(c *gin.Context) map[string]string {
	q := c.Request.URL.Query()
	raw := make(map[string]string, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			raw[k] = vs[0]
		}
	}
	return raw
}

// pathID parses the :id path parameter as a uint32. A non-digit / overflowing
// segment is a route miss (404 not_found); "0" parses and then flows to the
// service, which reports not_found for the absent row.
func (a *Api) pathID(c *gin.Context) (uint32, bool) {
	n, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "请求的资源不存在")
		return 0, false
	}
	return uint32(n), true
}

// ==================================================================
// Body binding (v11 wire-shape + strict-integer semantics).
// ==================================================================

// readObject reads the request body exactly once and decodes it as a JSON
// object, rejecting a non-object body (array/scalar/null). The per-field
// validation runs afterwards.
func (a *Api) readObject(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return raw, true
}

// bindStatus reads the {status} body: exactly the key "status" (present),
// strict-uint decoded and within {0,1} (v11 strictUint + in_array(0,1)).
func (a *Api) bindStatus(c *gin.Context) (uint8, bool) {
	raw, ok := a.readObject(c)
	if !ok {
		return 0, false
	}
	for k := range raw {
		if k != "status" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, false
		}
	}
	statusRaw, ok := raw["status"]
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	n, ok := strictUint(statusRaw)
	if !ok || (n != 0 && n != 1) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return uint8(n), true
}

// bindBefore reads the {before} body: exactly the key "before" (present) and a
// JSON string (v11 is_string); the service then trims and validates the
// datetime. null/"" flow to the service and are rejected there as empty.
func (a *Api) bindBefore(c *gin.Context) (string, bool) {
	raw, ok := a.readObject(c)
	if !ok {
		return "", false
	}
	for k := range raw {
		if k != "before" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return "", false
		}
	}
	beforeRaw, ok := raw["before"]
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var before string
	if err := json.Unmarshal(beforeRaw, &before); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return before, true
}

// bindIDs reads the {ids} body: exactly the key "ids" (present), a JSON array
// (list) of 1..1000 strictly-positive ints (v11 is_array + array_is_list +
// non-empty + ≤1000 + strictPosInt).
func (a *Api) bindIDs(c *gin.Context) ([]uint32, bool) {
	raw, ok := a.readObject(c)
	if !ok {
		return nil, false
	}
	for k := range raw {
		if k != "ids" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
	}
	idsRaw, ok := raw["ids"]
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(idsRaw, &arr); err != nil || len(arr) == 0 || len(arr) > playfailadminsvc.BatchDeleteMax {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	ids := make([]uint32, 0, len(arr))
	for _, el := range arr {
		n, ok := strictUint(el)
		if !ok || n == 0 || n > (1<<32-1) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return nil, false
		}
		ids = append(ids, uint32(n))
	}
	return ids, true
}

// bindEmptyObject enforces v11 clear's "body must be empty" rule: an absent or
// `{}` body passes; any other body (non-object or any key) is 422.
func (a *Api) bindEmptyObject(c *gin.Context) bool {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return true
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || len(raw) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	return true
}

// strictUint decodes a JSON value with v11 ConcernsStrictIntegers::strictUint
// semantics: a JSON integer number (no fraction/exponent) or a digit-only
// string without a leading zero ("0" itself ok), returning the parsed
// non-negative value. Floats (1.5/1e3), non-digit strings, negative numbers,
// bool/null/array/object all fail.
func strictUint(raw json.RawMessage) (uint64, bool) {
	s := string(bytes.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	switch s[0] {
	case '"':
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return 0, false
		}
		if str == "" || !isDigits(str) {
			return 0, false
		}
		if str != "0" && str[0] == '0' {
			return 0, false
		}
		n, err := strconv.ParseUint(str, 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	case '-':
		return 0, false
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// isDigits reports whether s is non-empty and every byte is an ASCII digit.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// totalPages mirrors v11 ApiResponse::paginated total_pages.
func totalPages(total int64, perPage int) int64 {
	if perPage <= 0 {
		return 0
	}
	return (total + int64(perPage) - 1) / int64(perPage)
}

// ==================================================================
// Error envelope writers.
// ==================================================================

// writeServiceError maps a reused-service error to a v11 machine code and HTTP
// status via the service's Code/HTTPStatus; an unknown error is 500
// internal_error with no leak.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := playfailadminsvc.Code(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	a.writeError(c, playfailadminsvc.HTTPStatus(err), code, msgForCode(code))
}

// msgForCode returns the zh-Hans message for a machine code.
func msgForCode(code string) string {
	switch code {
	case "forbidden":
		return "权限不足"
	case "unauthorized":
		return "未登录或身份无效"
	case "not_found":
		return "请求的资源不存在"
	case "validation_failed":
		return "参数校验失败"
	default:
		return "内部错误"
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors cmsadmin/vod admin
// adapters).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
