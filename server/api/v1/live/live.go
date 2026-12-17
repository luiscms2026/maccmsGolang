// Package live is the HTTP adapter for the D13 live-domain slice (v11
// app/admin/controller/Live.php + LiveCategory.php and
// app/api/controller/Live.php + LiveCategory.php, reference/raw/routes.tsv
// 210–220 and 690–693, docs/reference/domains/13-live.md A1/A2/A3/C). It maps
// the already-implemented live service slices to the /admin/* and /api/* route
// families:
//
//	admin (live.* / live_category.*)
//	  GET    /admin/live-categories        List      (live_category.read)
//	  POST   /admin/live-categories        Create    (live_category.create)
//	  GET    /admin/live-categories/:id    Detail    (live_category.read)
//	  PUT    /admin/live-categories/:id    Update    (live_category.update)
//	  DELETE /admin/live-categories/:id    Delete    (live_category.delete)
//	  GET    /admin/lives                  List      (live.read)
//	  POST   /admin/lives                  Create    (live.create)
//	  GET    /admin/lives/:id              Detail    (live.read)
//	  PUT    /admin/lives/:id              Update    (live.update)
//	  DELETE /admin/lives                  Delete    (live.delete)
//	  POST   /admin/lives/batch            Batch     (live.update)
//
//	public (无鉴权)
//	  GET  /api/lives                   List
//	  GET  /api/lives/:id               Detail
//	  GET  /api/live-categories         List
//	  POST /api/lives/:id/hit           Hit
//
// The business rules all live in the reused service slices (channelwrite for
// the channel write, category for the category write, public/publiccategory/
// counter for the public read + hit). This adapter only performs the v11
// controller-level duties: resolve the actor, enforce the coarse permission
// point before any service call (权限拒绝不查库), map the request DTO onto the
// service inputs, map the service sentinel errors to HTTP (401/403/422/404),
// and map the service results onto the full contract DTOs.
//
// The admin read path (GET /admin/lives, GET /admin/lives/:id, GET
// /admin/live-categories, GET /admin/live-categories/:id) and the read-back
// that enriches the write responses with the server-derived fields
// (hits*/hits_at/created_at/updated_at) are served by the production GORM
// readers in reader.go (GormChannelReader / GormCategoryReader) — the sibling
// write slices carry no hits*/timestamps, exactly like v11 LiveService::save
// returns detail($id) rather than the raw insert. The admin category list/
// detail also read through GormCategoryReader so created_at/updated_at are
// always present (v11 LiveCategoryService::format includes them).
//
// The permission-point catalog registration (live.* / live_category.* into
// Casbin) and the JWT + permission middleware stay with the integrator, as
// does mounting these routers into the global router. This file does not
// register routes into the global router; InitAdminLiveRouter /
// InitAdminLiveCategoryRouter / InitPublicRouter expose the route groups for
// mounting and tests.
//
// The response envelope follows docs/ai-development-spec.md §3: the admin
// endpoints keep the GVA code/data/msg envelope, the public endpoints follow
// the v11 frontend-native envelope {"status":"ok","data":…,"trace_id":"…"} /
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}.
package live

import (
	"errors"
	"net/http"
	"strconv"
	"unicode"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// the live.* / live_category.* points in v11 app/admin/route/route.php:608–633.
// A role holding a point carries exactly these (path, method) policies; the
// super-admin Wildcard authorizes all of them via Set.Allows.
var (
	liveListAction   = permissions.Action{Path: "/admin/lives", Method: http.MethodGet}
	liveCreateAction = permissions.Action{Path: "/admin/lives", Method: http.MethodPost}
	liveDetailAction = permissions.Action{Path: "/admin/lives/:id", Method: http.MethodGet}
	liveUpdateAction = permissions.Action{Path: "/admin/lives/:id", Method: http.MethodPut}
	liveDeleteAction = permissions.Action{Path: "/admin/lives", Method: http.MethodDelete}
	liveBatchAction  = permissions.Action{Path: "/admin/lives/batch", Method: http.MethodPost}

	liveCatListAction   = permissions.Action{Path: "/admin/live-categories", Method: http.MethodGet}
	liveCatCreateAction = permissions.Action{Path: "/admin/live-categories", Method: http.MethodPost}
	liveCatDetailAction = permissions.Action{Path: "/admin/live-categories/:id", Method: http.MethodGet}
	liveCatUpdateAction = permissions.Action{Path: "/admin/live-categories/:id", Method: http.MethodPut}
	liveCatDeleteAction = permissions.Action{Path: "/admin/live-categories/:id", Method: http.MethodDelete}
)

// PermissionPoints returns the live.* and live_category.* permission-point
// (name, actions) pairs this adapter enforces. v11 groups both under the
// "content" catalog group (AdminPermissionCatalogService::GROUPS['content']).
// It is the canonical list the integrator registers into
// permissions.DefaultCatalog(); this adapter only declares and enforces them
// and never touches the shared catalog itself.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{Name: "live.read", Group: "content", Actions: []permissions.Action{liveListAction, liveDetailAction}},
		{Name: "live.create", Group: "content", Actions: []permissions.Action{liveCreateAction}},
		{Name: "live.update", Group: "content", Actions: []permissions.Action{liveUpdateAction, liveBatchAction}},
		{Name: "live.delete", Group: "content", Actions: []permissions.Action{liveDeleteAction}},
		{Name: "live_category.read", Group: "content", Actions: []permissions.Action{liveCatListAction, liveCatDetailAction}},
		{Name: "live_category.create", Group: "content", Actions: []permissions.Action{liveCatCreateAction}},
		{Name: "live_category.update", Group: "content", Actions: []permissions.Action{liveCatUpdateAction}},
		{Name: "live_category.delete", Group: "content", Actions: []permissions.Action{liveCatDeleteAction}},
	}
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Pagination bounds mirroring v11 Pagination / LiveListValidate /
// LiveCategoryListValidate (page ∈ [1, 1e9], per_page ∈ [1, 100]; defaults
// 1/20).
const (
	pageMax        = 1000000000
	perPageMax     = 100
	defaultPage    = 1
	defaultPerPage = 20
)

// ErrChannelNotFound is the 404 sentinel returned by the admin-read
// GormChannelReader.Detail when a channel id does not exist (v11
// LiveService::detail → ErrorCode::NotFound).
var ErrChannelNotFound = errors.New("live: channel not_found")

// ErrCategoryNotFound is the 404 sentinel returned by the admin-read
// GormCategoryReader.Detail when a category id does not exist (v11
// LiveCategoryService::detail → ErrorCode::NotFound).
var ErrCategoryNotFound = errors.New("live: category not_found")

// errValidation is the adapter's own request-shape failure sentinel (a malformed
// body the service never sees). It maps to validation_failed (422).
var errValidation = errors.New("live: validation_failed")

// Machine codes for the endpoints (v11 ErrorCode values).
const (
	codeValidationFailed = "validation_failed"
	codeNotFound         = "not_found"
	codeForbidden        = "forbidden"
	codeUnauthorized     = "unauthorized"
	codeInternalError    = "internal_error"
)

// resolveActor resolves the actor's permission set once. A nil actor or a nil
// set denies the request; a Resolve error maps to 401.
func (a *AdminApi) resolveActor(c *gin.Context) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeAdminError(c, http.StatusForbidden, codeForbidden, adminMessageForCode(codeForbidden))
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeAdminError(c, http.StatusUnauthorized, codeUnauthorized, adminMessageForCode(codeUnauthorized))
		return nil, false
	}
	if set == nil {
		a.writeAdminError(c, http.StatusForbidden, codeForbidden, adminMessageForCode(codeForbidden))
		return nil, false
	}
	return set, true
}

// authorized runs the coarse permission-point check before any service call, so
// a denied request never reaches the store (权限拒绝不查库).
func (a *AdminApi) authorized(c *gin.Context, action permissions.Action) bool {
	set, ok := a.resolveActor(c)
	if !ok {
		return false
	}
	if !set.Allows(action) {
		a.writeAdminError(c, http.StatusForbidden, codeForbidden, adminMessageForCode(codeForbidden))
		return false
	}
	return true
}

// adminMessageForCode returns the zh-Hans (first language) message for a
// machine code (v11 app/lang/zh-Hans.php error.* entries).
func adminMessageForCode(code string) string {
	switch code {
	case codeValidationFailed:
		return "参数校验失败"
	case codeNotFound:
		return "请求的资源不存在"
	case codeForbidden:
		return "权限不足"
	case codeUnauthorized:
		return "未登录或身份无效"
	default:
		return "内部错误"
	}
}

// writeAdminError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status (mirrors
// cmsadmin/openapp/collect/vod adapters). The message is fixed and generic —
// the underlying error text is never echoed, so no internal detail leaks into
// the response or the logs.
func (a *AdminApi) writeAdminError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// parsePathID parses and validates the :id path parameter (positive uint32, the
// live.id / live_category.id column width). v11 declares these routes with
// pattern \d+, so a non-digit id does not match the route at all (404
// not_found, the framework 404 distinct from a missing row).
func parsePathID(c *gin.Context, a *AdminApi) (uint32, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		a.writeAdminError(c, http.StatusNotFound, codeNotFound, adminMessageForCode(codeNotFound))
		return 0, false
	}
	return uint32(n), true
}

// totalPages mirrors v11 ApiResponse::paginated total_pages.
func totalPages(total, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return (total + perPage - 1) / perPage
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD). It is
// used by the admin list-filter `wd` guard (v11 LiveListFilter::stringOrNull).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}
