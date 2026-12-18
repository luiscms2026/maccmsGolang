// Package themepreview is the HTTP adapter for the D06 theme-designer preview
// endpoints: the admin preview-link issuance
// `GET /admin/theme-design/:dir/preview?path=…` (v11
// app/admin/controller/ThemeDesign.php::preview, reference/raw/trace.tsv
// V41367, reference/raw/routes.tsv line 430) and the public preview-asset
// endpoint `GET /td-pkg-asset/:dir/:relpath` (v11
// app/web/controller/ThemePackAsset.php::serve, reference/raw/routes.tsv line
// 866). It maps the already-implemented service/builder/themepreview slice
// (Service.PreviewLink and Service.ServeAsset) to gin, only doing input
// extraction + service call + envelope mapping — every business rule (the path
// whitelist, the dir-existence check, the token sign/verify, the safe-relpath
// and allowed-prefix gates, the overlay→object-storage fallback) lives in the
// service, never here.
//
// Two hard properties this adapter guarantees:
//
//  1. 权限拒绝不读对象 — the coarse theme_design.read permission-point check
//     runs before any PreviewLink call, so a denied admin request never reaches
//     the secret store or the theme-dir existence check. The point's catalog
//     registration (permissions.DefaultCatalog) is the integrator's shared
//     wiring and stays out of this package.
//  2. 错误码与状态码一致 — the admin issuance endpoint maps validation_failed
//     and template_invalid to 422; the public asset endpoint collapses every
//     rejection (no token / expired token / dir mismatch / unsafe relpath /
//     disallowed prefix / storage miss) to a uniform empty 404, so the response
//     never leaks the existence of dir or relpath (v11 emits an empty 404 body).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitThemePreviewAdminRouter and
// InitThemePreviewPublicRouter expose the two mount points for the integrator.
// The caller owns the /admin group prefix + JWT/permission middleware for the
// admin route, and the public (empty-prefix) group with no auth middleware for
// the asset route (v11 web route, no auth).
package themepreview

import (
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	themepreviewsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themepreview"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// themeDesignReadPreview is the canonical Casbin action for the coarse
// theme_design.read permission-point check on the preview endpoint (v11
// route.php:1273, routes.tsv line 430). It mirrors the sibling themedesign
// adapter's action shape; :dir is a single path segment, so no keyMatch2
// wildcard is needed.
var themeDesignReadPreview = permissions.Action{Path: "/admin/theme-design/:dir/preview", Method: http.MethodGet}

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ThemePreviewApi is the HTTP adapter for the preview endpoints.
type ThemePreviewApi struct {
	svc   *themepreviewsvc.Service
	actor ActorResolver
}

// NewThemePreviewApi builds the adapter. svc is required — a nil svc panics
// immediately, because the endpoint is never usable without the themepreview
// service (secret store + dir lister + overlay/object source). actor may be nil
// to force default deny on the admin endpoint.
func NewThemePreviewApi(svc *themepreviewsvc.Service, actor ActorResolver) *ThemePreviewApi {
	if svc == nil {
		panic("themepreview: nil service")
	}
	return &ThemePreviewApi{svc: svc, actor: actor}
}

// InitThemePreviewAdminRouter mounts the GET /admin/theme-design/:dir/preview
// endpoint onto the given admin router group. The caller owns the /admin group
// prefix and the JWT + permission middleware upstream (v11 route.php:1273).
func InitThemePreviewAdminRouter(group *gin.RouterGroup, api *ThemePreviewApi) {
	group.GET("theme-design/:dir/preview", api.Preview)
}

// InitThemePreviewPublicRouter mounts the anonymous GET
// /td-pkg-asset/:dir/:relpath endpoint onto the given public router group. The
// caller owns the group prefix (normally empty) and adds no auth middleware
// upstream — this is a public web route (v11 route.php:34). {relpath} is a
// greedy `.` (v11 `.+`) that may contain `/`, so gin's `*relpath` wildcard is
// used and the leading slash is stripped before the service call.
func InitThemePreviewPublicRouter(group *gin.RouterGroup, api *ThemePreviewApi) {
	group.GET("td-pkg-asset/:dir/*relpath", api.ServeAsset)
}

// previewResponse mirrors v11 previewLink's {theme, token, expires_at, url}.
type previewResponse struct {
	Theme     string `json:"theme"`
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	URL       string `json:"url"`
}

// Preview handles GET /admin/theme-design/:dir/preview. Coarse point:
// theme_design.read. The optional `path` query parameter is the preview entry
// path (v11 defaults to "/"); it defaults to "/" here and is normalized by the
// service. On success it returns the signed td_pt token and the preview URL.
func (a *ThemePreviewApi) Preview(c *gin.Context) {
	if !a.authorized(c, themeDesignReadPreview) {
		return
	}
	path := c.DefaultQuery("path", "/")
	link, err := a.svc.PreviewLink(c.Request.Context(), c.Param("dir"), path)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(previewResponse{
		Theme:     link.Theme,
		Token:     link.Token,
		ExpiresAt: link.ExpiresAt,
		URL:       link.URL,
	}, c)
}

// ServeAsset handles GET /td-pkg-asset/:dir/:relpath. It reads the preview
// token from the td_pt query parameter (then the td_pt cookie), forwards it to
// Service.ServeAsset — which verifies the token first, then applies the
// safe-relpath + allowed-prefix gates, then tries the local overlay and the
// object-storage fallback — and serves the resolved bytes with the v11
// Content-Type and Cache-Control: no-store. Every rejection maps to one uniform
// empty 404, indistinguishable across causes, so no existence information leaks.
func (a *ThemePreviewApi) ServeAsset(c *gin.Context) {
	dir := c.Param("dir")
	relpath := strings.TrimPrefix(c.Param("relpath"), "/")
	token := a.previewToken(c)

	asset, err := a.svc.ServeAsset(c.Request.Context(), dir, relpath, token)
	if err != nil {
		// All rejection branches collapse to a single not_found; the response
		// body stays empty (v11 emits an empty 404 body) so an invalid token, an
		// expired token, a dir mismatch, an unsafe relpath, a disallowed prefix
		// and a storage miss are indistinguishable.
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, asset.ContentType, asset.Content)
}

// previewToken extracts the preview token from the request, mirroring v11
// ThemePackAsset::serve: the td_pt query parameter first, then the td_pt cookie
// (the preview URL carries td_pt=…; ThemePreviewResolve also sets a td_pt
// cookie, and the asset controller falls back to it when the URL does not carry
// the parameter).
func (a *ThemePreviewApi) previewToken(c *gin.Context) string {
	if t := c.Query("td_pt"); t != "" {
		return t
	}
	if t, err := c.Cookie("td_pt"); err == nil {
		return t
	}
	return ""
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the secret store or the dir-existence check (权限拒绝不读对象).
// It returns false after writing the failure response.
func (a *ThemePreviewApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// writeServiceError maps the themepreview issuance sentinels to v11 machine
// codes and HTTP statuses. The message is a fixed generic string — the
// underlying error text is never echoed, so no internal detail leaks. A
// not-wired secret store or dir lister (plain sentinel errors) falls through to
// 500 internal_error rather than faking success.
func (a *ThemePreviewApi) writeServiceError(c *gin.Context, err error) {
	switch code := themepreviewsvc.Code(err); code {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "template_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "template_invalid", "该模板不在当前可用模板清单内")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors the sibling themedesign adapter).
func (a *ThemePreviewApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
