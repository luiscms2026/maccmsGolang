package cmsadmin

import (
	cmsadminapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ConfigRouter mounts the D01 configuration routes (GET/PUT
// /admin/config/:scope, 01-admin.md A8) with the real config permission:
// config.read|config_scope.{scope} for GET and config.update|config_scope.
// {scope} for PUT. The settings service is supplied by the caller (the
// config-table Store adapter is a separate slice); this router only owns the
// permission + mounting.
type ConfigRouter struct{}

// InitConfigRouter mounts GET/PUT /admin/config/:scope under the given
// (JWTAuth-protected) group. svc is the real settings service (settings.Service
// over a config-table Store); the authorizer resolves the actor's permission
// set from casbin_rule, so an unauthorized request is denied before the
// settings service reads the scope.
func (r *ConfigRouter) InitConfigRouter(Router *gin.RouterGroup, db *gorm.DB, svc cmsadminapi.SettingsService) {
	group := Router.Group("admin")
	api := buildConfigApi(db, svc)
	group.GET("config/:scope", api.GetConfig)
	group.PUT("config/:scope", api.UpdateConfig)
}

// buildConfigApi builds the real ConfigApi with a casbin-backed authorizer.
func buildConfigApi(db *gorm.DB, svc cmsadminapi.SettingsService) *cmsadminapi.ConfigApi {
	return cmsadminapi.NewConfigApi(svc, casbinAuthorizer{src: casbinRuleSource{db: db}})
}
