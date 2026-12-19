// Package templateads is the HTTP adapter for the D06 ad-script management
// endpoints (v11 app/admin/controller/TemplateAds.php,
// reference/raw/trace.tsv V40570/V40633/V40692,
// reference/raw/routes.tsv 420–422). It mounts the /admin/templates route
// family:
//
//	GET    /admin/templates/:dir/ads        List    (template.ads.read)
//	PUT    /admin/templates/:dir/ads/:name  Save    (template.ads.write)
//	DELETE /admin/templates/:dir/ads/:name  Delete  (template.ads.write)
//
// It maps the already-implemented service/builder/templateads slice
// (Service.ListAds/SaveAds/DeleteAds) to gin, only doing input validation +
// permission check + service call + envelope mapping. Every business rule
// (the {name} whitelist ^[A-Za-z0-9_-]{1,60}\z, the ads_dir resolution with
// the "ads" fallback, the server-code guard, the immutable-version write that
// reuses templatepkg's writeVersion) lives in the service, never here. The
// ad-script bodies are static resources: the server stores them byte-for-byte
// and never parses or executes them — the service runs only the server-code
// guard (hasServerCode → template_file_rejected), never the template gate.
//
// The two hard properties this adapter guarantees:
//
//  1. 权限拒绝不读对象 — the coarse permission-point check runs before any
//     service call, so a denied request never reaches the object store. The
//     endpoints are gated by the v11 points template.ads.read /
//     template.ads.write (routes.tsv 420–422). This package declares only the
//     Casbin (path, method) actions those points grant and checks the resolved
//     admin's permission set against them; the points' catalog registration
//     (permissions.DefaultCatalog) is the integrator's shared wiring and stays
//     out of this package. {dir} and {name} are single non-empty segments
//     ([A-Za-z0-9_-]{1,60} in v11), so no greedy catch-all / keyMatch2
//     wildcard is needed on the action paths.
//  2. 错误码与状态码一致 — every service failure maps to a fixed v11 machine
//     code (validation_failed → 422, not_found → 404, template_invalid → 422,
//     template_file_rejected → 422, anything else → 500 internal_error) with a
//     fixed generic message, so no internal detail leaks; the server-code
//     guard's rejection detail is never echoed.
//
// Success envelope note: v11 save/destroy return the writeVersion result
// ({dir, path, version, saved_at}); the Go service/builder/templateads slice
// discards that result (SaveAds/DeleteAds return only error), so this adapter
// returns the plain success envelope (code 0) for Save/Delete. It does not
// fabricate version details the service does not expose.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitTemplateAdsRouter exposes the route group
// for mounting and tests. The caller owns the /admin group prefix and the JWT
// + permission middleware upstream.
package templateads

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	adssvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templateads"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the template.ads.read / template.ads.write entries the integrator registers
// in permissions.DefaultCatalog (06-builder.md §A4; v11 route.php:1249,1251,
// 1253). A role holding a point carries exactly these (path, method) policies;
// the super-admin Wildcard authorizes all of them via Set.Allows.
var (
	templateAdsReadList    = permissions.Action{Path: "/admin/templates/:dir/ads", Method: http.MethodGet}
	templateAdsWriteSave   = permissions.Action{Path: "/admin/templates/:dir/ads/:name", Method: http.MethodPut}
	templateAdsWriteDelete = permissions.Action{Path: "/admin/templates/:dir/ads/:name", Method: http.MethodDelete}
)

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// TemplateAdsApi is the HTTP adapter for the /admin/templates/:dir/ads family.
type TemplateAdsApi struct {
	svc   *adssvc.Service
	actor ActorResolver
}

// NewTemplateAdsApi builds the adapter. svc is required — a nil svc panics
// immediately, because the endpoint is never usable without the templateads
// service (templatepkg object store + ads_dir resolver). actor may be nil to
// force default deny.
func NewTemplateAdsApi(svc *adssvc.Service, actor ActorResolver) *TemplateAdsApi {
	if svc == nil {
		panic("templateads: nil service")
	}
	return &TemplateAdsApi{svc: svc, actor: actor}
}

// InitTemplateAdsRouter mounts the /admin/templates/:dir/ads route family
// (reference/raw/routes.tsv 420–422) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
// `:dir` and `:name` are single-segment params, matching v11's completeMatch
// + [A-Za-z0-9_-]{1,60} pattern (an overlong/invalid name still reaches the
// handler and is rejected by the service's name whitelist).
func InitTemplateAdsRouter(group *gin.RouterGroup, api *TemplateAdsApi) {
	group.GET("templates/:dir/ads", api.List)
	group.PUT("templates/:dir/ads/:name", api.Save)
	group.DELETE("templates/:dir/ads/:name", api.Delete)
}

// List handles GET /admin/templates/:dir/ads. Coarse point: template.ads.read.
// It returns the current version's ad scripts under asset/{ads_dir}/ plus the
// resolved ads_dir in the v11 `{items, ads_dir}` envelope.
func (a *TemplateAdsApi) List(c *gin.Context) {
	if !a.authorized(c, templateAdsReadList) {
		return
	}
	items, adsDir, err := a.svc.ListAds(c.Request.Context(), c.Param("dir"))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if items == nil {
		items = []adssvc.AdScript{}
	}
	response.OkWithData(gin.H{"items": items, "ads_dir": adsDir}, c)
}

// Save handles PUT /admin/templates/:dir/ads/:name. Coarse point:
// template.ads.write. The body carries a single `content` string (the .js
// body, stored byte-for-byte as a static resource); a missing/null/non-string
// content is validation_failed. A body smuggling server-side code is rejected
// template_file_rejected with zero object writes by the service.
func (a *TemplateAdsApi) Save(c *gin.Context) {
	if !a.authorized(c, templateAdsWriteSave) {
		return
	}
	var p savePayload
	if !a.bindBody(c, &p) {
		return
	}
	if err := a.svc.SaveAds(c.Request.Context(), c.Param("dir"), c.Param("name"), p.Content); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.Ok(c)
}

// Delete handles DELETE /admin/templates/:dir/ads/:name. Coarse point:
// template.ads.write. A missing script is not_found; the name whitelist runs
// in the service (validation_failed).
func (a *TemplateAdsApi) Delete(c *gin.Context) {
	if !a.authorized(c, templateAdsWriteDelete) {
		return
	}
	if err := a.svc.DeleteAds(c.Request.Context(), c.Param("dir"), c.Param("name")); err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.Ok(c)
}

// savePayload mirrors v11 TemplateAds::save body keys (content only). Content
// is decoded manually so an absent key, an explicit JSON null and a non-string
// value all map to validation_failed (v11 array_key_exists + is_string).
type savePayload struct {
	Content string
}

func (p *savePayload) fromRaw(raw map[string]json.RawMessage) error {
	v, ok := raw["content"]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, &p.Content); err != nil {
		return errBadBody
	}
	return nil
}

// bindBody reads the JSON body once, rejects a malformed body, and decodes it
// through the payload's fromRaw (which enforces presence/null/type). On any
// failure it writes validation_failed and returns false.
func (a *TemplateAdsApi) bindBody(c *gin.Context, p interface {
	fromRaw(map[string]json.RawMessage) error
}) bool {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	if err := p.fromRaw(raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	return true
}

// errBadBody marks a body-shape failure (absent key, explicit null, wrong type
// or empty required string); the caller maps it to validation_failed.
var errBadBody = &bodyShapeError{}

type bodyShapeError struct{}

func (e *bodyShapeError) Error() string { return "templateads: bad body shape" }

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the object store (权限拒绝不读对象). It returns false after
// writing the failure response.
func (a *TemplateAdsApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// writeServiceError maps the templatepkg sentinel errors (reached through the
// templateads service) to v11 machine codes and HTTP statuses. The message is
// a fixed generic string — the underlying error text (including the server-code
// guard's rejection detail) is never echoed, so no internal detail leaks into
// the response or logs.
func (a *TemplateAdsApi) writeServiceError(c *gin.Context, err error) {
	switch templatepkg.Code(err) {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "请求的资源不存在")
	case "template_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "template_invalid", "该模板不在当前可用模板清单内")
	case "template_file_rejected":
		a.writeError(c, http.StatusUnprocessableEntity, "template_file_rejected", "该文件内容未通过模板安全校验，已拒绝保存")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors templatefile.TemplateFileApi).
func (a *TemplateAdsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
