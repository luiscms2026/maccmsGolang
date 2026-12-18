// Package webpush is the HTTP adapter for POST /admin/config/webpush/vapid-keys
// (v11 app/admin/controller/WebpushVapid.php, reference/raw/routes.tsv 373,
// issue #839 / v10 System::configpush() op=genkey). It maps the already
// implemented service slice (service/notify/webpush.VapidKeyGenerator) to the
// D01 config-domain route:
//
//	POST /admin/config/webpush/vapid-keys  generate — 200, {vapid_public_key}
//
// The handler takes no request body (v11 WebpushVapid::generate reads none) and
// returns exactly the freshly generated public key — 87 base64url characters.
// The private key and vapid_subject never appear in the response: they are not
// part of the service result type (webpush.VapidKeysResult has exactly one
// field, VapidPublicKey), and this adapter's wire view has exactly one JSON
// field, vapid_public_key. The adapter logs nothing, so neither value can leak
// into logs from here (the audit mask already redacts vapid_private_key in
// service/ops/audit/mask.go).
//
// Authorization is config.update|config_scope.webpush, resolved through the
// injected cmsadmin.Authorizer — the same boundary as the /admin/config/:scope
// and /admin/config/*/test adapters, so the shared PointAuthorizer already
// implements the coarse-point + scope-point + "*" semantics. The permission
// check runs BEFORE the service is called, so a denied request never generates
// a key pair and never touches the ConfigSource (no side effect). A nil
// Authorizer denies everything (default deny).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests.
package webpush

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	notifywebpush "github.com/flipped-aurora/gin-vue-admin/server/service/notify/webpush"
	"github.com/gin-gonic/gin"
)

// VapidKeysGenerator is the minimal slice of the webpush service this adapter
// needs: generate-and-save a fresh P-256 VAPID key pair, returning only the
// public key. *webpush.VapidKeyGenerator satisfies it; tests drive the real
// generator over an in-memory ConfigSource so the actual code path is exercised.
type VapidKeysGenerator interface {
	GenerateAndSave(ctx context.Context) (notifywebpush.VapidKeysResult, error)
}

// Api is the HTTP adapter for POST /admin/config/webpush/vapid-keys.
type Api struct {
	gen        VapidKeysGenerator
	authorizer cmsadmin.Authorizer
}

// NewApi builds the adapter. authorizer may be nil to force default deny; a nil
// generator is a programming error surfaced as 500 on first use.
func NewApi(gen VapidKeysGenerator, authorizer cmsadmin.Authorizer) *Api {
	return &Api{gen: gen, authorizer: authorizer}
}

// InitRouter mounts the vapid-keys endpoint onto the given router group. The
// caller owns the group prefix (normally /admin) and the upstream
// AdminAuth + permission middleware; this adapter performs the permission check
// through its Authorizer, never by reading claims itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("config/webpush/vapid-keys", api.VapidKeys)
}

// vapidKeysView is the wire shape: exactly {vapid_public_key}. It has no field
// for the private key or vapid_subject, so no serializer (JSON, log, ...) can
// surface them from this type.
type vapidKeysView struct {
	VapidPublicKey string `json:"vapid_public_key"`
}

// VapidKeys handles POST /admin/config/webpush/vapid-keys. Order mirrors v11
// WebpushVapid::generate: permission (403) -> generate-and-save (which returns
// only the public key). A ConfigSource write failure is surfaced as 500
// internal_error — never a fake success.
func (a *Api) VapidKeys(c *gin.Context) {
	if !a.allowed(c) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	if a.gen == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res, err := a.gen.GenerateAndSave(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(vapidKeysView{VapidPublicKey: res.VapidPublicKey}, c)
}

// allowed resolves the authorization boundary, defaulting to deny when no
// authorizer is wired. scope is "webpush", so the authorizer checks
// config.update (coarse) or config_scope.webpush (scope point), plus "*".
func (a *Api) allowed(c *gin.Context) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.Authorize(c, cmsadmin.ActionUpdate, "webpush")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, mirroring
// cmsadmin.ConfigApi.writeError.
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
