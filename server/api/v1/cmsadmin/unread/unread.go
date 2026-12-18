// Package unread is the HTTP adapter for the D12 后台顶栏未读提醒 slice
// (v11 app/admin/controller/Unread.php, reference/raw/routes.tsv 206-207,
// openapi.tsv 206-207 / openapi.yaml /admin/unread{,/read}):
//
//	GET  /admin/unread      Counts   — 所有登录管理员可调、无权限点；不接受任何
//	                        查询参数（有则 422）；按管理员权限过滤类别后返回
//	                        {counts, total}（counts 为对象，空时 {} 而非 []）。
//	POST /admin/unread/read MarkRead — 请求体只接受 {kind: string}，kind 必须是
//	                        adminunread.KINDS 之一（否则 422）；管理员对该类别
//	                        无权限则 403；返回已读后的最新 {counts, total}。
//
// The service slice (service/notify/adminunread) already implements Counts and
// MarkRead behind a Store + Authorizer boundary; this adapter only maps them to
// HTTP. The two dependencies are injected as interfaces exactly as the service
// consumes them: store is the persistence boundary (admin_unread_cursor + the
// three data sources) and authorizer is the adminunread.Authorizer the service
// consults for the per-category permission points (comment.read / gbook.read /
// playfail.read). A nil authorizer makes the service fail closed — Counts
// returns an empty result, MarkRead returns 403 — mirroring v11's default-deny.
//
// The admin identity (the cursor key and the permission scope) is resolved
// through the injected AdminIDResolver (default: the JWT claims set by the
// upstream admin-auth middleware); a missing identity is 401 unauthorized,
// mirroring v11 Unread::admin() throwing Unauthenticated when the request's
// authUser is not an Admin. The adapter performs the identity gate itself
// rather than assuming the middleware ran, so "缺身份默认拒绝" holds even when
// wired without an upstream gate.
//
// The check order mirrors v11 Unread: GET rejects any query key (422) before
// the identity gate; POST validates the exact {kind} shape + kind-in-KINDS
// (422) before the identity gate, then delegates the permission decision to the
// service (403). Route registration and the real Casbin-backed Authorizer /
// GORM-backed Store stay with the integrator; InitUnreadRouter only exposes the
// route group for mounting and tests.
package unread

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/adminunread"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
)

// AdminIDResolver resolves the current admin's id from the request. The
// production wiring reads the JWT claims set by the upstream admin-auth
// middleware; tests supply a synthetic one. AdminID must return 0 when the
// request carries no admin identity, which the handlers map to 401 (default
// deny). A valid admin id is always > 0.
type AdminIDResolver interface {
	AdminID(c *gin.Context) int64
}

// claimsAdminID is the default AdminIDResolver: the admin id from the JWT
// claims the upstream admin-auth middleware stored on the request (0 when
// absent), the same source the sibling configtest adapter uses.
type claimsAdminID struct{}

func (claimsAdminID) AdminID(c *gin.Context) int64 { return int64(utils.GetUserID(c)) }

// Api is the HTTP adapter for GET /admin/unread and POST /admin/unread/read.
type Api struct {
	svc     *adminunread.Service
	adminID AdminIDResolver
}

// NewApi builds the adapter from the service slice's two dependencies, injected
// as interfaces: store (persistence) and authorizer (permission). adminID may
// be nil to read the JWT claims; a nil authorizer makes the service fail closed
// and a nil store is a programming error surfaced as a panic on first use (the
// adapter is unusable without persistence).
func NewApi(store adminunread.Store, authorizer adminunread.Authorizer, adminID AdminIDResolver) *Api {
	if adminID == nil {
		adminID = claimsAdminID{}
	}
	return &Api{svc: adminunread.New(store, authorizer), adminID: adminID}
}

// InitUnreadRouter mounts GET /admin/unread and POST /admin/unread/read onto
// the given router group. The caller owns the group prefix (/admin) and any
// upstream JWT middleware; this adapter performs the identity gate itself (401)
// and the permission decision through the service's Authorizer.
func InitUnreadRouter(group *gin.RouterGroup, api *Api) {
	group.GET("unread", api.Counts)
	group.POST("unread/read", api.MarkRead)
}

// countsView is the wire shape of the Counts/MarkRead result: exactly
// {counts, total}, with counts as a JSON object so an empty map encodes as {}
// (v11 Unread::respond casts the counts array to an object for the same reason).
type countsView struct {
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
}

// Counts handles GET /admin/unread. It rejects any query parameter with 422
// validation_failed (v11 Unread::index), then requires an admin identity (401)
// and returns the per-category unread counts the admin can see plus the total.
// The permission filter runs inside the service before any store access, so a
// category the admin cannot see is silently omitted — never an error.
func (a *Api) Counts(c *gin.Context) {
	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	adminID, ok := a.admin(c)
	if !ok {
		return
	}
	res, err := a.svc.Counts(c.Request.Context(), adminID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeCounts(c, res)
}

// MarkRead handles POST /admin/unread/read. The body must be exactly
// {kind: string} with kind in adminunread.KINDS (v11 Unread::read's combined
// shape + enum check, 422), then an admin identity is required (401), then the
// service advances the category cursor (re-checking the kind enum defensively
// and enforcing the category permission point → 403) and returns the fresh
// counts.
func (a *Api) MarkRead(c *gin.Context) {
	kind, ok := a.bindKind(c)
	if !ok {
		return
	}
	adminID, ok := a.admin(c)
	if !ok {
		return
	}
	res, err := a.svc.MarkRead(c.Request.Context(), adminID, kind)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeCounts(c, res)
}

// admin resolves the admin identity, mapping a missing identity (id <= 0) to
// 401 unauthorized (default deny, mirroring v11 Unread::admin()).
func (a *Api) admin(c *gin.Context) (int64, bool) {
	id := a.adminID.AdminID(c)
	if id <= 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	return id, true
}

// bindKind parses and validates the POST /admin/unread/read body: exactly one
// key "kind" holding a JSON string that is one of adminunread.KINDS. Any other
// shape — extra keys, a non-string or unknown kind, an empty or malformed
// body — is 422 validation_failed, mirroring v11 Unread::read's single check
// (array_keys($data) === ['kind'] && is_string(kind) && in_array(kind, KINDS)).
func (a *Api) bindKind(c *gin.Context) (string, bool) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil || len(m) != 1 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	raw, exists := m["kind"]
	if !exists {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var kind string
	if err := json.Unmarshal(raw, &kind); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	if !isKind(kind) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return kind, true
}

// isKind reports whether kind is one of adminunread.KINDS (v11 in_array strict).
func isKind(kind string) bool {
	for _, k := range adminunread.KINDS {
		if kind == k {
			return true
		}
	}
	return false
}

// writeCounts renders the {counts, total} result with counts as a JSON object
// (a nil map is normalized to {} so it never encodes as null).
func (a *Api) writeCounts(c *gin.Context, res *adminunread.Result) {
	counts := res.Counts
	if counts == nil {
		counts = map[string]int{}
	}
	response.OkWithData(countsView{Counts: counts, Total: res.Total}, c)
}

// writeServiceError maps the adminunread service sentinel errors to v11 machine
// codes and HTTP statuses (422 validation_failed / 403 forbidden / 500
// internal_error), then emits the GVA code/data/msg envelope.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch adminunread.Code(err) {
	case adminunread.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case adminunread.CodeForbidden:
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, mirroring the sibling
// cmsadmin adapters (config/options/notify).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
