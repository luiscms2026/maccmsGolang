// Package templatelist is the HTTP adapter for the D06 builder template-list
// endpoint `GET /admin/templates` (v11 app/admin/controller/Template.php:37,
// reference/raw/trace.tsv V39986, reference/raw/routes.tsv line 411). It maps
// the already-implemented service/builder/templatelist slice (Service.List) to
// gin and emits the GVA code/data/msg envelope: the deduplicated, ascending
// list of the three builtin themes (default/kanju/lulu) merged with the
// object-storage-installed dynamic packages.
//
// The endpoint is gated by the template.read permission point (v11
// route.php:1219). This package declares only the Casbin (path, method) action
// that point grants and checks the resolved admin's permission set against it;
// the point's catalog registration (permissions.DefaultCatalog) is the
// integrator's shared wiring and stays out of this package.
//
// A service failure — in particular an object-storage read failure while
// enumerating installed packages — maps to 500 internal_error, never silently
// swallowed into an empty or partial list.
//
// The rich per-item shape v11 TemplateService adds on top of this name list
// (is_active/builtin/in_use/site_changes) is out of scope: it depends on the
// 01-admin template scope and the 05-ssr site contract, which are not wired
// yet. This adapter returns exactly the name list the service produces.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitTemplateListRouter exposes the route for
// mounting and tests. The caller owns the /admin group prefix and the JWT +
// permission middleware upstream.
package templatelist

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// pointTemplateRead is the v11 permission point that gates GET /admin/templates
// (reference/raw/routes.tsv line 411: Template/index → template.read,
// app/admin/route/route.php:1219). Its catalog registration is the
// integrator's shared wiring; this package only declares the action it grants.
const pointTemplateRead = "template.read"

// templateListAction is the Casbin (path, method) action the template.read
// point grants (v11 route.php:1219). A role holding the point carries exactly
// this (path, method) policy; the super-admin Wildcard authorizes it via
// Set.Allows.
var templateListAction = permissions.Action{Path: "/admin/templates", Method: http.MethodGet}

// Lister is the minimal slice of templatelist.Service this adapter needs. A
// concrete *templatelist.Service satisfies it; defining the interface here
// keeps the adapter decoupled from the service's full surface.
type Lister interface {
	List(ctx context.Context) ([]string, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// TemplateListApi is the HTTP adapter for GET /admin/templates.
type TemplateListApi struct {
	svc   Lister
	actor ActorResolver
}

// NewTemplateListApi builds the adapter. actor may be nil to force default
// deny; a nil svc is a programming error surfaced as 500 on first use (the
// endpoint is never usable without the template-list service).
func NewTemplateListApi(svc Lister, actor ActorResolver) *TemplateListApi {
	return &TemplateListApi{svc: svc, actor: actor}
}

// InitTemplateListRouter mounts GET /admin/templates onto the given router
// group (v11 route.php:1219). The caller owns the /admin group prefix and the
// JWT + permission middleware upstream.
func InitTemplateListRouter(group *gin.RouterGroup, api *TemplateListApi) {
	group.GET("templates", api.List)
}

// List handles GET /admin/templates. Coarse point: template.read. It runs the
// permission check before touching the service, then returns the merged,
// deduplicated, ascending name list in the GVA code/data/msg envelope. Any
// service error (including an object-storage read failure) is a 500
// internal_error — the failure is never silently dropped into an empty list.
func (a *TemplateListApi) List(c *gin.Context) {
	if _, _, ok := a.authorized(c, templateListAction); !ok {
		return
	}
	names, err := a.svc.List(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(names, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// template.read permission-point check for the endpoint's action. It returns
// the actor id and set, or writes the failure response (401 unauthorized / 403
// forbidden) and returns ok=false. It runs before any service access.
func (a *TemplateListApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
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

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *TemplateListApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
