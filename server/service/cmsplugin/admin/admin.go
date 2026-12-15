// Package admin is the HTTP adapter for the D07 admin plugin lifecycle slice:
// GET /admin/plugins (list) and the four POST actions
// /admin/plugins/:slug/{install,uninstall,enable,disable}. It depends only on
// the existing lifecycle service (through a minimal interface) and an
// authorization boundary; it does not register routes or touch shared wiring —
// mounting and the concrete permission lookup stay with the integrator.
//
// The adapter owns the three things that the service layer deliberately leaves
// to the HTTP boundary (v11 app/admin/controller/Plugin.php):
//
//   - the 422/404 machine-code mapping for the lifecycle and route errors
//     (plugin_unknown_hook / plugin_already_installed / plugin_not_installed /
//     plugin_not_enabled / plugin_route_invalid / plugin_route_conflict → 422,
//     not_found → 404);
//   - the install body validation (only `source`/`version` keys, `builtin` must
//     not carry a version, `market` must carry one);
//   - the strict drop_data boolean check: a non-boolean drop_data (including the
//     string "true") is rejected with 422 validation_failed, and only an
//     explicit boolean true rolls the migrations back and deletes the config
//     scope.
//
// Authorization defaults to deny: a nil Authorizer rejects every request, so the
// adapter can never surface plugin state or mutate a plugin unless a working
// authorizer is wired in.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/routes"
	"github.com/gin-gonic/gin"
)

// Actions understood by the Authorizer boundary.
const (
	ActionRead      = "read"
	ActionInstall   = "install"
	ActionUninstall = "uninstall"
	ActionState     = "state"
)

// Manager is the minimal slice of lifecycle.Manager this adapter needs. A
// concrete *lifecycle.Manager satisfies it.
type Manager interface {
	Get(ctx context.Context, slug string) (*lifecycle.Meta, error)
	Install(ctx context.Context, slug string) (*lifecycle.Meta, error)
	Uninstall(ctx context.Context, slug string, dropData bool) (*lifecycle.Meta, error)
	Enable(ctx context.Context, slug string) (*lifecycle.Meta, error)
	Disable(ctx context.Context, slug string) (*lifecycle.Meta, error)
}

// Authorizer is the minimal authorization boundary this adapter needs. It
// reports whether the current request may perform action (one of the Action*
// constants) on the plugin lifecycle. A nil Authorizer denies everything
// (default deny).
type Authorizer interface {
	Authorize(c *gin.Context, action string) bool
}

// PluginApi is the HTTP adapter for GET/POST /admin/plugins[/:slug/...].
type PluginApi struct {
	manager    Manager
	slugs      []string
	authorizer Authorizer
}

// NewPluginApi builds the adapter. slugs is the registered slug list (from the
// lifecycle registry) used by the list endpoint. authorizer may be nil to force
// default deny; a nil manager is a programming error and will panic on first
// use (the adapter is never usable without the lifecycle manager).
func NewPluginApi(m Manager, slugs []string, a Authorizer) *PluginApi {
	return &PluginApi{manager: m, slugs: slugs, authorizer: a}
}

// PluginView is the admin-facing view of a plugin, mirroring v11
// PluginManager::describe() (app/common/plugin/PluginManager.php). The
// market-only fields are emitted with their built-in defaults.
type PluginView struct {
	Slug              string     `json:"slug"`
	Name              string     `json:"name"`
	Version           string     `json:"version"`
	Author            string     `json:"author"`
	Intro             string     `json:"intro"`
	Image             string     `json:"image"`
	Price             string     `json:"price"`
	LegacyMeta        bool       `json:"legacy_meta"`
	Status            int8       `json:"status"`
	Hooks             []string   `json:"hooks"`
	InstalledAt       *time.Time `json:"installed_at"`
	UpdatedAt         *time.Time `json:"updated_at"`
	Source            string     `json:"source"`
	MarketVersion     *string    `json:"market_version"`
	SignatureVerified bool       `json:"signature_verified"`
	CatalogItemID     *int64     `json:"catalog_item_id"`
}

func viewOf(m *lifecycle.Meta) PluginView {
	v := PluginView{
		Slug:              m.Slug,
		Name:              m.Name,
		Version:           m.Version,
		Author:            m.Author,
		Intro:             "",
		Image:             "",
		Price:             "0.00",
		LegacyMeta:        false,
		Status:            int8(m.Status),
		Hooks:             append([]string(nil), m.Hooks...),
		InstalledAt:       cloneTime(m.InstalledAt),
		UpdatedAt:         cloneTime(m.UpdatedAt),
		Source:            "builtin",
		MarketVersion:     nil,
		SignatureVerified: true,
		CatalogItemID:     nil,
	}
	return v
}

// ListPlugins handles GET /admin/plugins and returns the lifecycle view of every
// registered plugin (status 0 for never-installed slugs).
func (a *PluginApi) ListPlugins(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	out := make([]PluginView, 0, len(a.slugs))
	for _, slug := range a.slugs {
		meta, err := a.manager.Get(c.Request.Context(), slug)
		if err != nil {
			a.writeServiceError(c, err)
			return
		}
		out = append(out, viewOf(meta))
	}
	response.OkWithData(out, c)
}

// InstallPlugin handles POST /admin/plugins/:slug/install. The body may carry
// only `source` (builtin|market, default builtin) and `version` (string|null);
// builtin must not carry a version and market must carry one. Only the builtin
// path is wired to the lifecycle manager here; a market install is rejected
// with plugin_package_unavailable until the online market service lands.
func (a *PluginApi) InstallPlugin(c *gin.Context) {
	slug := c.Param("slug")
	if !a.allowed(c, ActionInstall) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}

	var body map[string]json.RawMessage
	if err := a.bindObject(c, &body); err != nil {
		return
	}
	source, _, err := parseInstallBody(body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	if source == "market" {
		// The online market service is not wired yet (待联调); market installs
		// are a separate lifecycle (v11 PluginManager::install → marketService).
		a.writeError(c, http.StatusUnprocessableEntity, "plugin_package_unavailable", "插件包不可用")
		return
	}

	meta, err := a.manager.Install(c.Request.Context(), slug)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(viewOf(meta), c)
}

// UninstallPlugin handles POST /admin/plugins/:slug/uninstall. drop_data must be
// an explicit boolean (a JSON true/false); any other type — including the string
// "true" — is rejected with 422 validation_failed before any side effect.
func (a *PluginApi) UninstallPlugin(c *gin.Context) {
	slug := c.Param("slug")
	if !a.allowed(c, ActionUninstall) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}

	var body map[string]json.RawMessage
	if err := a.bindObject(c, &body); err != nil {
		return
	}
	dropData, err := parseDropData(body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}

	meta, err := a.manager.Uninstall(c.Request.Context(), slug, dropData)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(viewOf(meta), c)
}

// EnablePlugin handles POST /admin/plugins/:slug/enable.
func (a *PluginApi) EnablePlugin(c *gin.Context) {
	slug := c.Param("slug")
	if !a.allowed(c, ActionState) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	meta, err := a.manager.Enable(c.Request.Context(), slug)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(viewOf(meta), c)
}

// DisablePlugin handles POST /admin/plugins/:slug/disable.
func (a *PluginApi) DisablePlugin(c *gin.Context) {
	slug := c.Param("slug")
	if !a.allowed(c, ActionState) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	meta, err := a.manager.Disable(c.Request.Context(), slug)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(viewOf(meta), c)
}

// allowed resolves the authorization boundary, defaulting to deny when no
// authorizer is wired.
func (a *PluginApi) allowed(c *gin.Context, action string) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.Authorize(c, action)
}

// bindObject decodes the request body into an object map, rejecting an empty
// body is allowed (it decodes to nil), a malformed JSON body and any non-object
// JSON value. On failure it writes the 422 envelope and returns false.
func (a *PluginApi) bindObject(c *gin.Context, dst *map[string]json.RawMessage) error {
	raw, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return err
	}
	// An empty body is a valid "no parameters" request.
	if len(raw) == 0 {
		*dst = map[string]json.RawMessage{}
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return err
	}
	if *dst == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return errors.New("admin: body must be an object")
	}
	return nil
}

// parseInstallBody validates the install request body per v11 Plugin::install:
// keys must be a subset of {source, version}; source ∈ {builtin, market}
// (default builtin); version is string or null; market requires a version and
// builtin forbids the version key.
func parseInstallBody(data map[string]json.RawMessage) (source string, version *string, err error) {
	for key := range data {
		if key != "source" && key != "version" {
			return "", nil, errors.New("admin: unexpected install key")
		}
	}
	source = "builtin"
	if raw, ok := data["source"]; ok {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", nil, err
		}
		source = s
	}
	if source != "builtin" && source != "market" {
		return "", nil, errors.New("admin: invalid source")
	}

	hasVersion := false
	if raw, ok := data["version"]; ok {
		hasVersion = true
		if string(raw) != "null" {
			var v string
			if err := json.Unmarshal(raw, &v); err != nil {
				return "", nil, err
			}
			version = &v
		}
	}
	if source == "market" && version == nil {
		return "", nil, errors.New("admin: market install requires version")
	}
	if source == "builtin" && hasVersion {
		return "", nil, errors.New("admin: builtin install forbids version")
	}
	return source, version, nil
}

// parseDropData validates the uninstall request body per v11 Plugin::uninstall:
// only the drop_data key is allowed, and when present it must be a JSON boolean
// (true or false). Any other type — the string "true", 1, null, ... — is a
// validation failure so an implicit truthy value can never act as the explicit
// second confirmation for data destruction.
func parseDropData(data map[string]json.RawMessage) (bool, error) {
	for key := range data {
		if key != "drop_data" {
			return false, errors.New("admin: unexpected uninstall key")
		}
	}
	raw, ok := data["drop_data"]
	if !ok {
		return false, nil
	}
	// json.Unmarshal of a JSON null into a bool is a no-op (no error), so a
	// literal null must be rejected explicitly: it is not an explicit boolean
	// confirmation.
	if strings.TrimSpace(string(raw)) == "null" {
		return false, errors.New("admin: drop_data must be boolean")
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, errors.New("admin: drop_data must be boolean")
	}
	return b, nil
}

// machineCode returns the v11 machine code for err, covering both the
// lifecycle sentinel errors (via lifecycle.Code) and the route-declaration
// violations owned by the routes package.
func machineCode(err error) string {
	if c := lifecycle.Code(err); c != "" {
		return c
	}
	if routes.Is(err, routes.CodeInvalid) {
		return routes.CodeInvalid
	}
	if routes.Is(err, routes.CodeConflict) {
		return routes.CodeConflict
	}
	return ""
}

// writeServiceError maps the lifecycle and route sentinel errors to v11 machine
// codes and HTTP statuses, then emits the GVA code/data/msg envelope.
func (a *PluginApi) writeServiceError(c *gin.Context, err error) {
	switch code := machineCode(err); code {
	case lifecycle.CodeNotFound:
		a.writeError(c, http.StatusNotFound, code, "插件不存在")
	case lifecycle.CodeUnknownHook, lifecycle.CodeAlreadyInstalled,
		lifecycle.CodeNotInstalled, lifecycle.CodeNotEnabled,
		routes.CodeInvalid, routes.CodeConflict:
		a.writeError(c, http.StatusUnprocessableEntity, code, "操作失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate.
func (a *PluginApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}
