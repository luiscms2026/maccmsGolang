// Package themepreset is the HTTP adapter for the D06 theme-designer
// "create from preset" endpoint (v11 app/admin/controller/ThemeDesign.php
// createFromPreset, app/admin/route/route.php:1263). It is a sibling of the
// api/v1/builder/themedesign adapter: both live under the /admin/theme-design
// route family but the create-from-preset endpoint is delivered as its own
// package so the integrator can mount it independently of the themedesign
// draft/publish/history/rollback/activate endpoints.
//
//	POST /admin/theme-design/create-from-preset   CreateFromPreset
//	                                              (theme_design.publish)
//
// It maps the already-delivered service/builder/themepreset slice
// (S50603, Service.CreateFromPreset) to gin, only doing input validation +
// service call + envelope mapping — every business rule (the reserved-dir
// list np2-starter/pb-starter/starter, the existing-dir 409, the "clone
// failure leaves no draft" ordering) lives in the service, never here.
//
// The two hard properties this adapter guarantees:
//
//  1. 权限拒绝不读对象 — the coarse permission-point check runs before any
//     service call, so a denied request never reaches the object store. The
//     endpoint is gated by the v11 point theme_design.publish (route.php:1263),
//     whose action set includes exactly {POST
//     /admin/theme-design/create-from-preset} (see the cmsadmin/themeai
//     adapter's themeDesignPublishActions). This package declares only that
//     (path, method) action and checks the resolved admin's permission set
//     against it; the point's catalog registration (permissions.DefaultCatalog)
//     is the integrator's shared wiring and stays out of this package.
//  2. 错误码与状态码一致 — every service failure maps to a fixed v11 machine
//     code with a fixed generic message, so no internal detail leaks:
//     validation_failed → 422, theme_design_dir_exists → 409, anything else →
//     500 internal_error.
//
// Body validation mirrors v11 ThemeDesignCreateFromPresetValidate: preset_id
// (required, ≤64), new_dir (required, /^[a-z][a-z0-9_-]{1,31}$/), new_name
// (required, ≤100), new_intro (optional, ≤500). v11's fifth optional base_dir
// parameter is not implemented by the service slice (baseDir=null is the only
// form), so a non-null base_dir is rejected as validation_failed rather than
// silently cloning from the starter kit.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitThemePresetRouter exposes the route for
// mounting and tests. The caller owns the /admin group prefix and the JWT +
// permission middleware upstream.
package themepreset

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	themedesignsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedesign"
	themepresetsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themepreset"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// themeDesignCreateFromPreset is the canonical Casbin action for the coarse
// permission-point check. It mirrors the theme_design.publish entry the
// integrator registers in permissions.DefaultCatalog (06-builder.md §A5; v11
// route.php:1263) and matches the cmsadmin/themeai adapter's
// themeDesignPublishActions[0]. A role holding theme_design.publish carries
// exactly this (path, method) policy; the super-admin Wildcard authorizes it
// via Set.Allows.
var themeDesignCreateFromPreset = permissions.Action{
	Path:   "/admin/theme-design/create-from-preset",
	Method: http.MethodPost,
}

// newDirRe mirrors ThemeDesignCreateFromPresetValidate::new_dir
// (/^[a-z][a-z0-9_-]{1,31}$/). v11 enforces this strictly at the controller
// boundary (unlike the publish validator, which defers the dir shape to the
// service), so the adapter rejects an uppercase/untrimmed dir before it reaches
// the service.
var newDirRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// ThemePresetApi is the HTTP adapter for POST /admin/theme-design/create-from-preset.
type ThemePresetApi struct {
	svc   *themepresetsvc.Service
	actor ActorResolver
}

// NewThemePresetApi builds the adapter. svc is required — a nil svc panics
// immediately, because the endpoint is never usable without the themepreset
// service (object store + scaffold cloner). actor may be nil to force default
// deny.
func NewThemePresetApi(svc *themepresetsvc.Service, actor ActorResolver) *ThemePresetApi {
	if svc == nil {
		panic("themepreset: nil service")
	}
	return &ThemePresetApi{svc: svc, actor: actor}
}

// InitThemePresetRouter mounts the create-from-preset endpoint
// (reference/raw/routes.tsv 423; v11 route.php:1263) onto the given router
// group. The caller owns the group prefix (/admin) and the JWT + permission
// middleware upstream.
func InitThemePresetRouter(group *gin.RouterGroup, api *ThemePresetApi) {
	group.POST("theme-design/create-from-preset", api.CreateFromPreset)
}

// createFromPresetResponse is the POST wire shape, mirroring v11
// ThemeDesignService::createFromPreset return
// {dir, new_theme, version, history_ts}.
type createFromPresetResponse struct {
	Dir       string `json:"dir"`
	NewTheme  string `json:"new_theme"`
	Version   string `json:"version"`
	HistoryTS string `json:"history_ts"`
}

// CreateFromPreset handles POST /admin/theme-design/create-from-preset. Coarse
// point: theme_design.publish. The body carries preset_id / new_dir / new_name
// / new_intro (v11 ThemeDesignCreateFromPresetValidate); the reserved-dir list,
// existing-dir conflict and "clone failure leaves no draft" are the service's
// job.
func (a *ThemePresetApi) CreateFromPreset(c *gin.Context) {
	if !a.authorized(c) {
		return
	}
	var p createFromPresetPayload
	if !a.bindBody(c, &p) {
		return
	}
	res, err := a.svc.CreateFromPreset(c.Request.Context(), p.PresetID, p.NewDir, p.NewName, p.NewIntro)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(createFromPresetResponse{
		Dir:       res.Dir,
		NewTheme:  res.NewTheme,
		Version:   res.Version,
		HistoryTS: res.HistoryTS,
	}, c)
}

// --- request body -----------------------------------------------------------

// createFromPresetPayload mirrors v11 ThemeDesignCreateFromPresetValidate.
type createFromPresetPayload struct {
	PresetID string
	NewDir   string
	NewName  string
	NewIntro string
}

func (p *createFromPresetPayload) fromRaw(raw map[string]json.RawMessage) error {
	// preset_id: required, non-empty string ≤64 (v11 require|max:64).
	if err := requiredString(raw, "preset_id", 64, &p.PresetID); err != nil {
		return err
	}
	// new_dir: required, /^[a-z][a-z0-9_-]{1,31}$/ (v11 require|regex).
	v, ok := raw["new_dir"]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, &p.NewDir); err != nil {
		return errBadBody
	}
	if !newDirRe.MatchString(p.NewDir) {
		return errBadBody
	}
	// new_name: required, non-empty string ≤100 (v11 require|max:100).
	if err := requiredString(raw, "new_name", 100, &p.NewName); err != nil {
		return err
	}
	// new_intro: optional string ≤500 (v11 max:500), default "".
	var err error
	if p.NewIntro, err = optionalStringValue(raw, "new_intro", 500); err != nil {
		return err
	}
	// base_dir: v11's fifth optional param (clone from an existing dir) is not
	// implemented by the service slice (baseDir=null only). A non-null value is
	// rejected so a request cannot silently clone from the starter kit instead
	// of the requested base dir.
	if bd, ok := raw["base_dir"]; ok && !isJSONNull(bd) {
		return errBadBody
	}
	return nil
}

// requiredString decodes a required non-empty body string key (≤maxLen chars).
func requiredString(raw map[string]json.RawMessage, key string, maxLen int, dst *string) error {
	v, ok := raw[key]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, dst); err != nil {
		return errBadBody
	}
	if *dst == "" || len(*dst) > maxLen {
		return errBadBody
	}
	return nil
}

// optionalStringValue decodes an optional body string key: absent or explicit
// null yields ""; a non-string value or a string longer than maxLen is a
// body-shape failure.
func optionalStringValue(raw map[string]json.RawMessage, key string, maxLen int) (string, error) {
	v, ok := raw[key]
	if !ok || isJSONNull(v) {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", errBadBody
	}
	if len(s) > maxLen {
		return "", errBadBody
	}
	return s, nil
}

// --- shared plumbing --------------------------------------------------------

// bindBody reads the JSON body once, rejects a malformed body, and decodes it
// through the payload's fromRaw (which enforces presence/null/type/shape). On
// any failure it writes validation_failed and returns false.
func (a *ThemePresetApi) bindBody(c *gin.Context, p interface {
	fromRaw(map[string]json.RawMessage) error
}) bool {
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	if err := p.fromRaw(raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return false
	}
	return true
}

// errBadBody marks a body-shape failure (absent key, explicit null, wrong type
// or empty/invalid required string); the caller maps it to validation_failed.
var errBadBody = &bodyShapeError{}

type bodyShapeError struct{}

func (e *bodyShapeError) Error() string { return "themepreset: bad body shape" }

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the object store (权限拒绝不读对象). It returns false after
// writing the failure response.
func (a *ThemePresetApi) authorized(c *gin.Context) bool {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return false
	}
	if set == nil || !set.Allows(themeDesignCreateFromPreset) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// writeServiceError maps the themepreset sentinel errors to v11 machine codes
// and HTTP statuses. The message is a fixed generic string — the underlying
// error text is never echoed, so no internal detail leaks.
func (a *ThemePresetApi) writeServiceError(c *gin.Context, err error) {
	switch code := themedesignsvc.Code(err); code {
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "theme_design_dir_exists":
		a.writeError(c, http.StatusConflict, "theme_design_dir_exists", "该目录名已存在，请换一个")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors themedesign.ThemeDesignApi).
func (a *ThemePresetApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
