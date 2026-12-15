// Package cmsadmin is the HTTP adapter for the D01 admin configuration slice:
// read (GET) and partial update (PUT) of one config scope. It depends only on
// the existing settings service (through a minimal interface) and an
// authorization boundary; it does not register routes or touch shared wiring —
// mounting and the concrete permission lookup stay with the integrator.
//
// Authorization defaults to deny: a nil Authorizer rejects every request, so
// the adapter can never surface configuration unless a working authorizer is
// wired in.
package cmsadmin

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"github.com/gin-gonic/gin"
)

// Actions understood by the Authorizer boundary.
const (
	ActionRead   = "read"
	ActionUpdate = "update"
)

// SettingsService is the minimal slice of settings.Service this adapter needs:
// the admin-masked read and the partial update. A concrete *settings.Service
// satisfies it; defining the interface here keeps the adapter decoupled from
// the service's full surface.
type SettingsService interface {
	GetForAdmin(ctx context.Context, scope string) (map[string]any, error)
	Update(ctx context.Context, scope string, patch map[string]any) (map[string]any, error)
}

// Authorizer is the minimal authorization boundary this adapter needs. It
// reports whether the current request may perform action ("read"/"update") on
// scope. A nil Authorizer denies everything (default deny).
type Authorizer interface {
	Authorize(c *gin.Context, action, scope string) bool
}

// ConfigApi is the HTTP adapter for GET/PUT /admin/config/:scope.
type ConfigApi struct {
	settings   SettingsService
	authorizer Authorizer
}

// NewConfigApi builds the adapter. authorizer may be nil to force default
// deny; a nil settings service is a programming error and will panic on first
// use (the adapter is never usable without the settings service).
func NewConfigApi(s SettingsService, a Authorizer) *ConfigApi {
	return &ConfigApi{settings: s, authorizer: a}
}

// GetConfig handles GET /admin/config/:scope and returns the admin-masked
// view of the scope.
func (a *ConfigApi) GetConfig(c *gin.Context) {
	scope := c.Param("scope")
	if !a.allowed(c, ActionRead, scope) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	values, err := a.settings.GetForAdmin(c.Request.Context(), scope)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(values, c)
}

// UpdateConfig handles PUT /admin/config/:scope and applies a partial patch:
// only the keys present in the JSON body are changed, and a secret field
// submitted with the mask or the empty string keeps its stored value. The
// response is the admin-masked view of the updated scope.
func (a *ConfigApi) UpdateConfig(c *gin.Context) {
	scope := c.Param("scope")
	if !a.allowed(c, ActionUpdate, scope) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	var patch map[string]any
	if err := c.ShouldBindJSON(&patch); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	values, err := a.settings.Update(c.Request.Context(), scope, patch)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(values, c)
}

// allowed resolves the authorization boundary, defaulting to deny when no
// authorizer is wired.
func (a *ConfigApi) allowed(c *gin.Context, action, scope string) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.Authorize(c, action, scope)
}

// writeServiceError maps the settings service sentinel errors to v11 machine
// codes and HTTP statuses, then emits the GVA code/data/msg envelope.
func (a *ConfigApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, settings.ErrUnknownScope):
		a.writeError(c, http.StatusNotFound, "not_found", "配置域不存在")
	case errors.Is(err, settings.ErrUnknownKey),
		errors.Is(err, settings.ErrTypeMismatch),
		errors.Is(err, settings.ErrInvalidEnum),
		errors.Is(err, settings.ErrTooLong),
		errors.Is(err, settings.ErrOutOfRange),
		errors.Is(err, settings.ErrInvalidURL):
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate.
func (a *ConfigApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
