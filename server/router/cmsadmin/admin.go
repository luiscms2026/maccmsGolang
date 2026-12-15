package cmsadmin

import (
	cmsadminapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsgrant"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsusers"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// AdminRouter mounts the /admin/admins route family (01-admin.md A6) with the
// real D01 permission chain. The caller passes the gin group that already has
// middleware.JWTAuth() applied (the GVA private group); this router wires the
// real identity + permission resolution (claims + casbin_rule) and the real
// mutation/identity slices (cmsgrant.Manage + cmsusers.Users). Every handler
// performs its point check before reading the target row, so an unauthorized
// request is denied with 403 and the target is never read.
type AdminRouter struct{}

// InitAdminRouter mounts GET/POST /admin/admins, GET/PUT/DELETE
// /admin/admins/:id and PUT /admin/admins/:id/{password,status} under the given
// (JWTAuth-protected) group.
func (r *AdminRouter) InitAdminRouter(Router *gin.RouterGroup, db *gorm.DB) {
	group := Router.Group("admin")
	api := buildAdminApi(db)
	cmsadminapi.InitAdminRouter(group, api)
}

// buildAdminApi builds the real AdminApi: the actor is resolved from JWT claims
// + casbin_rule (claimsActor), the identity gate from cmsusers.Users
// (CheckEnabled re-reads sys_users.enable), and the mutation rules from
// cmsgrant.Manage. The token reverse-index/cache use the in-memory stand-ins
// (identity.MapIndex/MapCache): the identity gate does not touch them, and the
// Redis-backed equivalents belong to the separate reverse-index wiring (待联调).
func buildAdminApi(db *gorm.DB) *cmsadminapi.AdminApi {
	catalog, err := permissions.DefaultCatalog()
	if err != nil {
		// DefaultCatalog is a fixed registry; a duplicate point name is a
		// programming error. Surface it loudly rather than serving with a
		// half-built catalog.
		panic(err)
	}
	src := casbinRuleSource{db: db}
	manage := cmsgrant.New(db, catalog, src)
	users := cmsusers.New(db, identity.NewMapIndex(), identity.NewMapCache())
	return cmsadminapi.NewAdminApi(db, manage, claimsActor{src: src}, users, src)
}
