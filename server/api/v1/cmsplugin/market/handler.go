// Package market is the HTTP adapter for the D07 plugin-market admin endpoints
// (v11 app/admin/controller/PluginMarket.php, reference/raw/trace.tsv
// V47440/V47506/V47575/V47639/V47674, reference/raw/routes.tsv 2-6). It mounts
// the /admin/plugin-market route family:
//
//	GET  /admin/plugin-market                     Catalog   (plugin_market.read)
//	POST /admin/plugin-market/refresh             Refresh   (plugin_market.read)
//	POST /admin/plugin-market/install             Install   (plugin_market.install)
//	GET  /admin/plugin-market/:slug/versions      Versions  (plugin_market.read)
//	POST /admin/plugin-market/:slug/rollback      Rollback  (plugin_market.install)
//
// It maps the already-implemented service/cmsplugin/market slice
// (Service.Catalog/Refresh/Install/Versions/Rollback) to gin, only doing input
// validation + the coarse permission-point check + the service call + the
// envelope mapping. Every business rule (RS256 catalog verification, the
// admin+IP fixed-window rate limit, the mock-mode no-install rejection, the
// retained-version switch and its history events, and the B04 "no uploaded code"
// boundary) lives in the service, never here.
//
// The hard properties this adapter guarantees:
//
//  1. 权限拒绝不读对象 — the coarse permission-point check runs before any
//     service call, so a denied request never reaches the catalog fetcher, the
//     rate limiter or the version store. The endpoints are gated by the v11
//     points plugin_market.read / plugin_market.install (routes.tsv 2-6,
//     AdminPermissionCatalogService::GROUPS['plugin']). This package declares
//     only the Casbin (path, method) actions those points grant and checks the
//     resolved admin's permission set against them; the points' catalog
//     registration (permissions.DefaultCatalog) is the integrator's shared
//     wiring and stays out of this package.
//  2. 错误码与状态码一致 — every service failure maps to a fixed v11 machine
//     code with a fixed generic message via marketsvc.Code + marketsvc.HTTPStatus,
//     so no internal detail leaks: market_mock_no_install → 422,
//     market_rate_limited → 429, market_catalog_unavailable → 502,
//     plugin_version_not_found → 404, plugin_version_already_current → 422,
//     and the remaining codes per the v11 ErrorCode HTTP mapping.
//
// B04 (decisions/confirmed.md): executing uploaded code is out of scope — no
// POST /admin/plugin-market/upload route is mounted here (V47362 is an internal
// artifact only). The rollback unsigned-activation gate (mayActivateUnsigned)
// is derived from the resolved permission set the same way v11
// UnsignedPluginUploadService::mayActivateUnsigned does; the upload endpoint
// itself is not part of this slice.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitAdminRouter exposes the route group for
// mounting and tests. The caller owns the /admin group prefix and the JWT +
// permission middleware upstream.
package market

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	marketsvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/market"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the plugin_market.read / plugin_market.install entries the integrator
// registers (07-plugin.md §A4; routes.tsv 2-6; v11 route.php:12,14,16,18,20).
// A role holding a point carries exactly these (path, method) policies; the
// super-admin Wildcard authorizes all of them via Set.Allows. The :slug segment
// is a single non-empty path segment, so no keyMatch2 catch-all is needed.
var (
	pluginMarketCatalogAction  = permissions.Action{Path: "/admin/plugin-market", Method: http.MethodGet}
	pluginMarketRefreshAction  = permissions.Action{Path: "/admin/plugin-market/refresh", Method: http.MethodPost}
	pluginMarketInstallAction  = permissions.Action{Path: "/admin/plugin-market/install", Method: http.MethodPost}
	pluginMarketVersionsAction = permissions.Action{Path: "/admin/plugin-market/:slug/versions", Method: http.MethodGet}
	pluginMarketRollbackAction = permissions.Action{Path: "/admin/plugin-market/:slug/rollback", Method: http.MethodPost}

	// pluginMarketUnsignedAction is the upload-route action used only to decide
	// mayActivateUnsigned on rollback (v11 hasPermission('plugin_market.install_unsigned')).
	// The upload endpoint itself is B04-out-of-scope and is not mounted here.
	pluginMarketUnsignedAction = permissions.Action{Path: "/admin/plugin-market/upload", Method: http.MethodPost}
)

// PermissionPoints returns the plugin_market.read / plugin_market.install
// permission-point (name, actions) pairs this adapter enforces. v11 groups them
// under "plugin" (AdminPermissionCatalogService::GROUPS['plugin']). It is the
// canonical list the integrator registers into permissions.DefaultCatalog();
// this adapter only declares and enforces them and never touches the shared
// catalog itself.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  "plugin_market.read",
			Group: "plugin",
			Actions: []permissions.Action{
				pluginMarketCatalogAction,
				pluginMarketRefreshAction,
				pluginMarketVersionsAction,
			},
		},
		{
			Name:  "plugin_market.install",
			Group: "plugin",
			Actions: []permissions.Action{
				pluginMarketInstallAction,
				pluginMarketRollbackAction,
			},
		},
	}
}

// MarketService is the minimal slice of marketsvc.Service this adapter needs.
// A concrete *marketsvc.Service satisfies it; defining the interface here keeps
// the adapter decoupled from the service's full surface.
type MarketService interface {
	Catalog(ctx context.Context, search string) (marketsvc.CatalogResult, error)
	Refresh(ctx context.Context, adminID int64, ip string) (marketsvc.RefreshResult, error)
	Install(ctx context.Context, id string, adminID int64, ip string) (marketsvc.InstallResult, error)
	Versions(ctx context.Context, slug string) (marketsvc.VersionsResult, error)
	Rollback(ctx context.Context, slug, version string, adminID int64, mayActivateUnsigned bool) (marketsvc.SwitchResult, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id int64, set *permissions.Set, err error)
}

// Api is the HTTP adapter for the /admin/plugin-market family.
type Api struct {
	svc   MarketService
	actor ActorResolver
}

// NewApi builds the adapter. svc is required — a nil svc panics immediately,
// because the endpoint is never usable without the plugin-market service. actor
// may be nil to force default deny.
func NewApi(svc MarketService, actor ActorResolver) *Api {
	if svc == nil {
		panic("market: nil service")
	}
	return &Api{svc: svc, actor: actor}
}

// InitAdminRouter mounts the /admin/plugin-market route family (routes.tsv
// 2-6) onto the given router group. The caller owns the group prefix (/admin)
// and the JWT + permission middleware upstream. Static sub-paths are declared
// before the :slug param route so gin's static-over-param precedence is
// explicit.
func InitAdminRouter(group *gin.RouterGroup, api *Api) {
	group.GET("plugin-market", api.Catalog)
	group.POST("plugin-market/refresh", api.Refresh)
	group.POST("plugin-market/install", api.Install)
	group.GET("plugin-market/:slug/versions", api.Versions)
	group.POST("plugin-market/:slug/rollback", api.Rollback)
}

// Catalog handles GET /admin/plugin-market. Coarse point: plugin_market.read.
// It returns the signature-verified (or local mock) catalog merged with the
// local install state, with package_url / package_hash / signature already
// stripped by the service. The `search` query param is truncated to 100
// characters (v11 PluginMarket::index mb_substr).
func (a *Api) Catalog(c *gin.Context) {
	if _, ok := a.authorized(c, pluginMarketCatalogAction); !ok {
		return
	}
	res, err := a.svc.Catalog(c.Request.Context(), catalogSearch(c))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if res.Items == nil {
		res.Items = []marketsvc.CatalogItem{}
	}
	response.OkWithData(res, c)
}

// Refresh handles POST /admin/plugin-market/refresh. Coarse point:
// plugin_market.read. It force-re-pulls the catalog and returns the verified
// item count (v11 PluginMarketService::refreshCatalog). A fetch failure is
// reported in the result's error field (count 0), never as an HTTP error.
func (a *Api) Refresh(c *gin.Context) {
	adminID, ok := a.authorized(c, pluginMarketRefreshAction)
	if !ok {
		return
	}
	res, err := a.svc.Refresh(c.Request.Context(), adminID, a.clientIP(c))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Install handles POST /admin/plugin-market/install. Coarse point:
// plugin_market.install. The body carries a single `id` string; an absent/null/
// non-string/empty id or any unknown key is validation_failed. The resolved
// admin id and the connection-level remote IP are passed through so the service
// applies the admin+IP rate limit and records install audit rows.
func (a *Api) Install(c *gin.Context) {
	adminID, ok := a.authorized(c, pluginMarketInstallAction)
	if !ok {
		return
	}
	id, ok := a.installID(c)
	if !ok {
		return
	}
	res, err := a.svc.Install(c.Request.Context(), id, adminID, a.clientIP(c))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Versions handles GET /admin/plugin-market/:slug/versions. Coarse point:
// plugin_market.read. It returns the retained versions (newest first) and the
// recent switch events; an invalid slug or a non-market (absent/builtin) plugin
// is not_found (404).
func (a *Api) Versions(c *gin.Context) {
	if _, ok := a.authorized(c, pluginMarketVersionsAction); !ok {
		return
	}
	res, err := a.svc.Versions(c.Request.Context(), c.Param("slug"))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if res.Versions == nil {
		res.Versions = []marketsvc.VersionInfo{}
	}
	if res.Events == nil {
		res.Events = []marketsvc.Event{}
	}
	response.OkWithData(res, c)
}

// Rollback handles POST /admin/plugin-market/:slug/rollback. Coarse point:
// plugin_market.install. The body carries a single `version` string; an absent/
// null/non-string version or any unknown key is validation_failed (an empty
// string is passed through and rejected by the service as an invalid version
// shape). The resolved admin id and the mayActivateUnsigned gate (derived from
// the admin's permission set) are passed through to the service.
func (a *Api) Rollback(c *gin.Context) {
	adminID, set, ok := a.authorizedSet(c, pluginMarketRollbackAction)
	if !ok {
		return
	}
	version, ok := a.rollbackVersion(c)
	if !ok {
		return
	}
	res, err := a.svc.Rollback(c.Request.Context(), c.Param("slug"), version, adminID, mayActivateUnsigned(set))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// --- request bodies --------------------------------------------------------

// catalogSearch reads the `search` query param and truncates it to 100
// characters (v11 PluginMarket::index mb_substr($search, 0, 100)). The actual
// filtering (slug/name/title/intro, case-insensitive) is the service's job.
func catalogSearch(c *gin.Context) string {
	search := c.Query("search")
	if r := []rune(search); len(r) > 100 {
		search = string(r[:100])
	}
	return search
}

// installID parses the install body {id: string}. It rejects a malformed body,
// any unknown key, an absent/null id, a non-string id and an empty id (v11
// PluginMarket::install array_diff_key + is_string + non-empty checks).
func (a *Api) installID(c *gin.Context) (string, bool) {
	obj, ok := a.readObject(c)
	if !ok {
		return "", false
	}
	for k := range obj {
		if k != "id" {
			a.validationFailed(c)
			return "", false
		}
	}
	v, present := obj["id"]
	if !present || isJSONNull(v) {
		a.validationFailed(c)
		return "", false
	}
	var id string
	if err := json.Unmarshal(v, &id); err != nil {
		a.validationFailed(c)
		return "", false
	}
	if id == "" {
		a.validationFailed(c)
		return "", false
	}
	return id, true
}

// rollbackVersion parses the rollback body {version: string}. It rejects a
// malformed body, any unknown key, an absent/null version and a non-string
// version (v11 PluginMarket::rollback array_diff_key + is_string). An empty
// string is accepted here and rejected by the service as an invalid version.
func (a *Api) rollbackVersion(c *gin.Context) (string, bool) {
	obj, ok := a.readObject(c)
	if !ok {
		return "", false
	}
	for k := range obj {
		if k != "version" {
			a.validationFailed(c)
			return "", false
		}
	}
	v, present := obj["version"]
	if !present || isJSONNull(v) {
		a.validationFailed(c)
		return "", false
	}
	var version string
	if err := json.Unmarshal(v, &version); err != nil {
		a.validationFailed(c)
		return "", false
	}
	return version, true
}

// readObject reads the JSON body once and decodes it as an object. A malformed
// body (not a single JSON object) yields ok=false and the caller emits 422.
func (a *Api) readObject(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		a.validationFailed(c)
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		a.validationFailed(c)
		return nil, false
	}
	return obj, true
}

// --- shared plumbing --------------------------------------------------------

// clientIP returns the connection-level remote address (c.RemoteIP) used for the
// admin+IP rate-limit identity. This matches v11 ClientIp::resolve, which by
// default trusts no reverse proxy and uses REMOTE_ADDR directly — a caller-
// supplied X-Forwarded-For / X-Real-IP is never consulted, so an attacker cannot
// rotate the per-IP rate-limit bucket (same decision as the social/comment and
// ops adapters).
func (a *Api) clientIP(c *gin.Context) string {
	return c.RemoteIP()
}

// mayActivateUnsigned mirrors v11 UnsignedPluginUploadService::mayActivateUnsigned:
// an admin may switch to an unsigned retained version only when their permission
// set authorizes the unsigned-upload action (plugin_market.install_unsigned).
// The super-admin Wildcard authorizes it via Set.Allows. The upload_require_super_admin
// config gate is the integrator's concern (narrowing this further upstream).
func mayActivateUnsigned(set *permissions.Set) bool {
	return set != nil && set.Allows(pluginMarketUnsignedAction)
}

// authorized resolves the actor and applies the coarse permission-point check.
// It runs before any service call, so a denied request never reaches the
// catalog fetcher, the rate limiter or the version store. It returns the actor
// id and ok=false after writing the failure response.
func (a *Api) authorized(c *gin.Context, action permissions.Action) (int64, bool) {
	id, _, ok := a.authorizedSet(c, action)
	return id, ok
}

// authorizedSet is authorized but also returns the resolved permission set (for
// the rollback unsigned-activation gate).
func (a *Api) authorizedSet(c *gin.Context, action permissions.Action) (int64, *permissions.Set, bool) {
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

// validationFailed writes the 422 validation_failed envelope (adapter-level
// request-shape failures the service never sees).
func (a *Api) validationFailed(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, marketsvc.CodeValidation, marketMessage(marketsvc.CodeValidation))
}

// writeServiceError maps the market sentinel errors to v11 machine codes and
// HTTP statuses via the service's own Code + HTTPStatus mapping, so the two can
// never diverge. The message is a fixed generic string — the underlying error
// text (including the catalog URL host) is never echoed, so no internal detail
// leaks into the response or logs.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := marketsvc.Code(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	a.writeError(c, marketsvc.HTTPStatus(code), code, marketMessage(code))
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors the templatemarket
// and cmsadmin adapters).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// marketMessage returns the zh-Hans (first language) message for a market
// machine code (v11 app/lang/zh-Hans.php error.* entries). The full i18n layer
// is out of scope for this slice.
func marketMessage(code string) string {
	switch code {
	case marketsvc.CodeMarketDisabled:
		return "插件市场开关未开启"
	case marketsvc.CodeMarketMockNoInstall:
		return "模拟市场仅可浏览，不能刷新或安装"
	case marketsvc.CodeMarketCatalogUnavailable:
		return "插件市场目录不可用"
	case marketsvc.CodeMarketItemNotFound:
		return "插件市场条目不存在"
	case marketsvc.CodeMarketRateLimited:
		return "请求过于频繁，请稍后再试"
	case marketsvc.CodeMarketPackageInvalid:
		return "插件包不合法，已拒绝安装"
	case marketsvc.CodeMarketIncompatible:
		return "插件与当前系统版本不兼容"
	case marketsvc.CodePluginSlugConflict:
		return "插件标识与内置插件冲突"
	case marketsvc.CodePluginInstallBusy:
		return "插件安装正在进行中"
	case marketsvc.CodePluginVersionNotFound:
		return "该版本不存在"
	case marketsvc.CodePluginVersionAlreadyCur:
		return "该插件已是此版本"
	case marketsvc.CodePluginNotInstalled:
		return "插件未安装"
	case marketsvc.CodePluginPackageUnavailable:
		return "插件包不可用"
	case marketsvc.CodeForbidden:
		return "权限不足"
	case marketsvc.CodeValidation:
		return "参数校验失败"
	case marketsvc.CodeNotFound:
		return "请求的资源不存在"
	default:
		return "内部错误"
	}
}

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
