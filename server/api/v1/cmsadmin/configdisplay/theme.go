// Package configdisplay is the HTTP adapter for the D01 theme presentation-layer
// configuration endpoints (01-admin.md A9; v11
// app/admin/controller/ConfigDisplay.php, reference/raw/routes.tsv lines 37–38):
//
//	GET /admin/config-display/theme  theme_display.read    → 200, 34-group nested config
//	PUT /admin/config-display/theme  theme_display.update  → 200, partial group update
//
// The read-only GET /admin/config-display/theme-companions (V09552) is out of
// scope for this slice (blocked on the ThemeCompanionService slice).
//
// It maps the already-implemented service/builder/themedisplay slice
// (Service.GetPublic / Service.Update, plus the store.go GORM adapter) to HTTP.
// The Service is request-scoped: it carries a per-request memo mirroring v11's
// $memo, so this adapter constructs one Service per request from the injected
// Repository (GORM Store) and Cache (Valkey adapter) and must never share a
// Service across concurrent requests.
//
// The theme_display.read / theme_display.update permission points are already
// declared in permissions.DefaultCatalog (catalog.go) with their exact
// (path, method) actions; this adapter enforces them against the actor's
// resolved permission set before any Store/Cache access, mirroring v11's
// AdminPermission middleware.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests.
package configdisplay

import (
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedisplay"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the theme_display permission points (v11
// routes.tsv 37–38; permissions.DefaultCatalog). A role holding a point carries
// exactly these (path, method) policies; the super-admin Wildcard authorizes
// both via Set.Allows.
var (
	themeDisplayActionRead   = permissions.Action{Path: "/admin/config-display/theme", Method: http.MethodGet}
	themeDisplayActionUpdate = permissions.Action{Path: "/admin/config-display/theme", Method: http.MethodPut}
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation (see router/cmsadmin/permission.go claimsActor); tests supply
// a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ThemeDisplayApi is the HTTP adapter for GET/PUT
// /admin/config-display/theme.
type ThemeDisplayApi struct {
	store themedisplay.Repository
	cache themedisplay.Cache
	actor ActorResolver
}

// NewThemeDisplayApi builds the adapter. store and cache feed a fresh,
// request-scoped themedisplay.Service on every request; actor may be nil to
// force default deny. A nil store or cache is a programming error (surfaced as
// 500 on first use).
func NewThemeDisplayApi(store themedisplay.Repository, cache themedisplay.Cache, actor ActorResolver) *ThemeDisplayApi {
	return &ThemeDisplayApi{store: store, cache: cache, actor: actor}
}

// InitRouter mounts GET/PUT /admin/config-display/theme onto the given router
// group. The caller owns the group prefix (/admin) and the JWT middleware
// upstream (the integrator adds the same identity gate + permission resolver
// used by the other cmsadmin routers).
func InitRouter(group *gin.RouterGroup, api *ThemeDisplayApi) {
	group.GET("config-display/theme", api.GetTheme)
	group.PUT("config-display/theme", api.UpdateTheme)
}

// GetTheme handles GET /admin/config-display/theme. Coarse point:
// theme_display.read. Returns the full 34-group nested config (v11
// ThemeDisplayConfigService::get → ConfigDisplay::theme).
func (a *ThemeDisplayApi) GetTheme(c *gin.Context) {
	if _, ok := a.authorized(c, themeDisplayActionRead); !ok {
		return
	}
	values, err := a.service().GetPublic(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(values, c)
}

// UpdateTheme handles PUT /admin/config-display/theme. Coarse point:
// theme_display.update. It applies a partial patch: only the groups present in
// the JSON body are changed, and absent groups keep their stored value (or
// default). The response is the full 34-group config after the update.
func (a *ThemeDisplayApi) UpdateTheme(c *gin.Context) {
	if _, ok := a.authorized(c, themeDisplayActionUpdate); !ok {
		return
	}
	var patch map[string]any
	if err := c.ShouldBindJSON(&patch); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	values, err := a.service().Update(c.Request.Context(), patch)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(values, c)
}

// service builds a fresh request-scoped themedisplay.Service. The Service
// carries a per-request memo, so it must never be shared across concurrent
// requests (see the themedisplay package doc).
func (a *ThemeDisplayApi) service() *themedisplay.Service {
	return themedisplay.New(a.store, a.cache)
}

// authorized resolves the actor and applies the coarse permission-point check
// for the endpoint's action. It returns the set, or writes the failure response
// (401 unauthorized / 403 forbidden) and returns ok=false. It runs before any
// Store/Cache access.
func (a *ThemeDisplayApi) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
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

// writeServiceError maps the themedisplay sentinel errors to v11 machine codes
// and HTTP statuses, then emits the GVA code/data/msg envelope.
func (a *ThemeDisplayApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, themedisplay.ErrValidationFailed):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *ThemeDisplayApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
