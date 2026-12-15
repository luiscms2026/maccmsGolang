package cmsadmin

import (
	"errors"
	"net/http"

	cmsadminapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsusers"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ConfigRouter mounts the D01 configuration routes (GET/PUT
// /admin/config/:scope, 01-admin.md A8) with the real config permission:
// config.read|config_scope.{scope} for GET and config.update|config_scope.
// {scope} for PUT. The settings service is supplied by the caller (the
// config-table Store adapter is a separate slice); this router only owns the
// identity gate + permission + mounting.
type ConfigRouter struct{}

// InitConfigRouter mounts GET/PUT /admin/config/:scope under the given
// (JWTAuth-protected) group. svc is the real settings service (settings.Service
// over a config-table Store); the authorizer resolves the actor's permission
// set from casbin_rule, so an unauthorized request is denied before the
// settings service reads the scope.
//
// Before the authorizer runs, a per-request identity gate re-reads
// sys_users.enable (and existence) via cmsusers.Users.CheckEnabled, so a
// disabled or deleted admin's old token is refused with 401 before the
// settings service is reached — the config counterpart of the AdminApi
// identity gate (01-admin.md C「禁用不需主动失效 token，每次现查」).
func (r *ConfigRouter) InitConfigRouter(Router *gin.RouterGroup, db *gorm.DB, svc cmsadminapi.SettingsService) {
	group := Router.Group("admin")
	api := buildConfigApi(db, svc)
	group.Use(buildConfigIdentityGate(db))
	group.GET("config/:scope", api.GetConfig)
	group.PUT("config/:scope", api.UpdateConfig)
}

// buildConfigApi builds the real ConfigApi with a casbin-backed authorizer.
func buildConfigApi(db *gorm.DB, svc cmsadminapi.SettingsService) *cmsadminapi.ConfigApi {
	return cmsadminapi.NewConfigApi(svc, casbinAuthorizer{src: casbinRuleSource{db: db}})
}

// buildConfigIdentityGate returns the per-request identity gate for the
// /admin/config routes. It resolves the actor id from the JWT claims set by
// middleware.JWTAuth and re-reads sys_users.enable on every request via
// cmsusers.Users.CheckEnabled. A missing identity (fail-closed), a deleted
// admin (identity.ErrUserNotFound) or a disabled admin
// (identity.ErrAdminDisabled) is refused with 401, matching the AdminApi
// identity gate and v11's "disable does not proactively revoke tokens, every
// request re-reads status" semantics. Because this middleware is registered
// before the route handlers, the settings service is never reached for a
// disabled/deleted admin, so the target scope is not read.
func buildConfigIdentityGate(db *gorm.DB) gin.HandlerFunc {
	users := cmsusers.New(db, identity.NewMapIndex(), identity.NewMapCache())
	return func(c *gin.Context) {
		id := utils.GetUserID(c)
		if id == 0 {
			writeConfigError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
			return
		}
		if err := users.CheckEnabled(c.Request.Context(), id); err != nil {
			switch {
			case errors.Is(err, identity.ErrAdminDisabled), errors.Is(err, identity.ErrUserNotFound):
				writeConfigError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
			default:
				writeConfigError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			}
			return
		}
		c.Next()
	}
}

// writeConfigError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, mirroring
// ConfigApi.writeError.
func writeConfigError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
