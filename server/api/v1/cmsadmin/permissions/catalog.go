// Package permissions is the HTTP adapter for the D01 permission-point catalog
// endpoint GET /admin/permissions (01-admin.md A7; v11
// app/admin/controller/Permission.php → AdminPermissionCatalogService::catalog,
// reference/raw/routes.tsv line 21, openapi.tsv line 61). It maps the
// already-implemented catalog slice (service/cmsadmin/permissions) to HTTP:
//
//   - the response is {total, groups[]} grouped by permissions.DefaultCatalog,
//   - the `system` group is expanded from the registered settings scopes into
//     `config_scope.<scope>` points (v11 ConfigService::coreScopes +
//     ConfigScopePoint),
//   - the endpoint is gated by the `admin.read` permission point (v11
//     "能查看管理员的就能看目录" — route.php:63 mounts AdminPermission('admin.read')).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitCatalogRouter exposes the route group for
// mounting and tests. Display names are not localized yet (i18n 待联调), so
// `name` falls back to the point/group identifier, mirroring v11's
// pointName()/lang() which localizes via the admin_perm.* language packs.
package permissions

import (
	"net/http"
	"sort"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	svcperms "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// pointAdminRead is the permission point that gates GET /admin/permissions
// (v11 app/admin/route/route.php:63).
const pointAdminRead = "admin.read"

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *svcperms.Set, err error)
}

// CatalogApi is the HTTP adapter for GET /admin/permissions. It groups the
// catalog points by their Group and expands the system group from the
// registered settings scopes into config_scope.<scope> points.
type CatalogApi struct {
	catalog *svcperms.Catalog
	scopes  []string
	actor   ActorResolver
}

// NewCatalogApi builds the adapter. catalog is required (permissions.
// DefaultCatalog() in production); scopes is the list of registered settings
// scope names (v11 ConfigService::coreScopes) that expand into the system
// group; actor may be nil to force default deny.
func NewCatalogApi(catalog *svcperms.Catalog, actor ActorResolver, scopes []string) *CatalogApi {
	return &CatalogApi{catalog: catalog, actor: actor, scopes: scopes}
}

// InitCatalogRouter mounts GET /admin/permissions onto the given router group.
// The caller owns the group prefix (/admin) and the JWT middleware upstream.
func InitCatalogRouter(group *gin.RouterGroup, api *CatalogApi) {
	group.GET("permissions", api.Catalog)
}

// pointView is one entry of the checkbox tree: the v11 point identifier and
// its display name. The name is not localized yet (i18n 待联调), so it falls
// back to the point identifier.
type pointView struct {
	Point string `json:"point"`
	Name  string `json:"name"`
}

// groupView is one group of the catalog.
type groupView struct {
	Key    string      `json:"key"`
	Name   string      `json:"name"`
	Points []pointView `json:"points"`
}

// catalogView is the GET /admin/permissions response body (v11
// AdminPermissionCatalogService::catalog: {total, groups[]}).
type catalogView struct {
	Total  int         `json:"total"`
	Groups []groupView `json:"groups"`
}

// Catalog handles GET /admin/permissions. Coarse point: admin.read.
func (a *CatalogApi) Catalog(c *gin.Context) {
	if !a.authorized(c) {
		return
	}
	response.OkWithData(buildCatalog(a.catalog, a.scopes), c)
}

// authorized applies the admin.read permission-point check (v11
// AdminPermission 'admin.read'). In the catalog model "holds the point" means
// the actor's set authorizes every action of the admin.read point, which is
// exactly the subset judgment below; a super-admin Wildcard authorizes all of
// them. It returns false after writing the failure response.
func (a *CatalogApi) authorized(c *gin.Context) bool {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return false
	}
	if set == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	granted, err := a.catalog.Resolve([]string{pointAdminRead})
	if err != nil {
		// Programming error: admin.read must exist in the catalog.
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return false
	}
	if !granted.SubsetOf(set) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// buildCatalog groups the catalog points by their Group and appends the system
// group expanded from the registered settings scopes. Output is deterministic:
// group keys are sorted alphabetically and points are sorted within each group.
// A `system` group appears only when at least one scope point is produced.
func buildCatalog(catalog *svcperms.Catalog, scopes []string) catalogView {
	grouped := make(map[string][]string)
	for _, name := range catalog.Names() {
		p, ok := catalog.Point(name)
		if !ok {
			continue
		}
		grouped[p.Group] = append(grouped[p.Group], name)
	}

	seen := make(map[string]struct{})
	for _, sc := range scopes {
		if sc == "" {
			continue
		}
		if _, dup := seen[sc]; dup {
			continue
		}
		seen[sc] = struct{}{}
		sp := svcperms.ConfigScopePoint(sc)
		grouped[sp.Group] = append(grouped[sp.Group], sp.Name)
	}

	keys := make([]string, 0, len(grouped))
	for k := range grouped {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := catalogView{Groups: make([]groupView, 0, len(keys))}
	for _, k := range keys {
		names := grouped[k]
		sort.Strings(names)
		pts := make([]pointView, 0, len(names))
		for _, n := range names {
			pts = append(pts, pointView{Point: n, Name: n})
		}
		out.Groups = append(out.Groups, groupView{Key: k, Name: k, Points: pts})
		out.Total += len(pts)
	}
	return out
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code in data.error and the correct HTTP status, so machine code and
// human-readable text stay separate.
func (a *CatalogApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
