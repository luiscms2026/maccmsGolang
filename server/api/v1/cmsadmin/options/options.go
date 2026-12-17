// Package options is the HTTP adapter for the D01 options dictionary slice
// (01-admin.md A8; v11 app/admin/controller/Options.php,
// reference/raw/routes.tsv lines 44–45, reference/raw/openapi.tsv lines
// 102–103):
//
//	GET /admin/options/:key  → read    → 200 string array (factory defaults when unset)
//	PUT /admin/options/:key  → update  → 200 normalized array (whole-value replace)
//
// The value is a string array (replacing v10's comma-string): each element is
// trimmed, ≤60 runes, at most 500 elements, duplicates rejected and the array
// is stored as a whole. An unknown key is 404 not_found; any validation
// violation is 422 validation_failed.
//
// Authorization mirrors v11's AdminPermission point list for these routes:
// read is granted by options.read OR any of the vod/art/manga/website coarse
// points (an admin who manages those entities reads the dictionaries their
// forms consume), while update is granted only by options.update; the "*"
// wildcard authorizes both. A nil Authorizer denies everything (default deny).
//
// This package depends only on the already-implemented service slice
// (service/cmsadmin/options) through a minimal interface and on the
// config-table Store adapter in config_store.go. It does not register routes
// into the global router (shared wiring stays with the integrator); InitRouter
// exposes the route group for mounting and tests.
package options

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	optionssvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/options"
	"github.com/gin-gonic/gin"
)

// Actions understood by the Authorizer boundary.
const (
	ActionRead   = "read"
	ActionUpdate = "update"
)

// ReadPoints are the permission points that authorize GET /admin/options/:key
// (v11 route.tsv line 44). v11 lets any admin who manages vods, arts, mangas
// or websites read the option dictionaries those forms consume, so the read
// action is authorized by options.read OR any of the vod/art/manga/website
// coarse read/create/update points. The order mirrors the v11 route spec.
var ReadPoints = []string{
	"options.read",
	"vod.read", "vod.create", "vod.update",
	"art.read", "art.create", "art.update",
	"manga.read", "manga.create", "manga.update",
	"website.read", "website.create", "website.update",
}

// UpdatePoint is the single permission point that authorizes PUT
// /admin/options/:key (v11 route.tsv line 45).
const UpdatePoint = "options.update"

// wildcardPoint is the super-admin marker (v11 auth ["*"]).
const wildcardPoint = "*"

// Authorizer is the minimal authorization boundary this adapter needs. It
// reports whether the current request may perform action ("read"/"update") on
// the options dictionary. A nil Authorizer denies everything (default deny).
type Authorizer interface {
	Authorize(c *gin.Context, action string) bool
}

// PointAuthorizer implements the v11 AdminPermission semantics over a fixed set
// of permission points. It is the faithful, dependency-free authorizer used by
// tests and by wiring that has already resolved the current admin's point list;
// production wiring may replace it with a claims + Casbin-backed implementation
// that reads the same points.
type PointAuthorizer struct {
	points map[string]struct{}
}

// NewPointAuthorizer builds a PointAuthorizer from the given points. Empty
// strings are ignored; the "*" wildcard authorizes every action.
func NewPointAuthorizer(points ...string) *PointAuthorizer {
	p := &PointAuthorizer{points: make(map[string]struct{}, len(points))}
	for _, pt := range points {
		if pt == "" {
			continue
		}
		p.points[pt] = struct{}{}
	}
	return p
}

// Authorize implements Authorizer.
func (p *PointAuthorizer) Authorize(_ *gin.Context, action string) bool {
	if p == nil {
		return false
	}
	if _, ok := p.points[wildcardPoint]; ok {
		return true
	}
	switch action {
	case ActionRead:
		for _, pt := range ReadPoints {
			if _, ok := p.points[pt]; ok {
				return true
			}
		}
	case ActionUpdate:
		_, ok := p.points[UpdatePoint]
		return ok
	}
	return false
}

// OptionsService is the minimal slice of the options service this adapter
// needs: the whole-value read and the validating whole-value replace. A
// concrete *options.Service satisfies it; defining the interface here keeps the
// adapter decoupled from the service's full surface.
type OptionsService interface {
	Get(ctx context.Context, key string) ([]string, error)
	Update(ctx context.Context, key string, values []string) ([]string, error)
}

// OptionsApi is the HTTP adapter for GET/PUT /admin/options/:key.
type OptionsApi struct {
	options    OptionsService
	authorizer Authorizer
}

// NewOptionsApi builds the adapter. authorizer may be nil to force default
// deny; a nil options service is a programming error and will panic on first
// use (the adapter is never usable without the options service).
func NewOptionsApi(s OptionsService, a Authorizer) *OptionsApi {
	return &OptionsApi{options: s, authorizer: a}
}

// InitRouter mounts GET/PUT /admin/options/:key onto the given router group.
// The caller owns the group prefix (/admin) and the JWT middleware upstream
// (the integrator adds the same identity gate + permission resolver used by the
// other cmsadmin routers).
func InitRouter(group *gin.RouterGroup, api *OptionsApi) {
	group.GET("options/:key", api.GetOptions)
	group.PUT("options/:key", api.UpdateOptions)
}

// GetOptions handles GET /admin/options/:key. It returns the stored string
// array, or the factory defaults when the key has never been written. An
// unknown key returns 404 not_found.
func (a *OptionsApi) GetOptions(c *gin.Context) {
	key := c.Param("key")
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	values, err := a.options.Get(c.Request.Context(), key)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(values, c)
}

// UpdateOptions handles PUT /admin/options/:key and replaces the stored value
// with the submitted string array. Every element is trimmed and validated by
// the service; a duplicate element (or any other rule violation) is 422
// validation_failed without touching the stored value. The response is the
// normalized persisted array.
func (a *OptionsApi) UpdateOptions(c *gin.Context) {
	key := c.Param("key")
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	var values []string
	if err := c.ShouldBindJSON(&values); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	updated, err := a.options.Update(c.Request.Context(), key, values)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(updated, c)
}

// allowed resolves the authorization boundary, defaulting to deny when no
// authorizer is wired.
func (a *OptionsApi) allowed(c *gin.Context, action string) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.Authorize(c, action)
}

// writeServiceError maps the options service sentinel errors to v11 machine
// codes and HTTP statuses, then emits the GVA code/data/msg envelope.
func (a *OptionsApi) writeServiceError(c *gin.Context, err error) {
	switch optionssvc.Code(err) {
	case optionssvc.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "选项字典不存在")
	case optionssvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors the sibling cmsadmin adapters).
func (a *OptionsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
