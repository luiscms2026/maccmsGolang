// Package templatemarket is the HTTP adapter for the D06 template-market admin
// endpoints (v11 app/admin/controller/TemplateMarket.php,
// reference/raw/trace.tsv V39773/V39815/V39856/V39925,
// reference/raw/routes.tsv 407–410). It mounts the /admin/template-market route
// family:
//
//	GET  /admin/template-market              Catalog        (template_market.read)
//	POST /admin/template-market/refresh      Refresh        (template_market.read)
//	POST /admin/template-market/install      Install        (template_market.install)
//	POST /admin/template-market/activate     Activate       (template_market.activate)
//
// It maps the already-implemented service/builder/templatemarket slice
// (Service.Catalog/RefreshCatalog/Install/Activate) to gin, only doing input
// validation + permission check + service call + envelope mapping — every
// business rule (catalog signature verification, the 10 MiB download cap, the
// sha256 verify + unzip + TemplatePackageFileGuard whitelist + whole-package
// gate, the "install never writes current.json / never touches template.active"
// property, and the "pre-warm before pointer switch" activate contract) lives in
// the service, never here.
//
// The hard properties this adapter guarantees:
//
//  1. 权限拒绝不读对象 — the coarse permission-point check runs before any
//     service call, so a denied request never reaches the object store or the
//     outbound catalog fetcher. The endpoints are gated by the v11 points
//     template_market.read / template_market.install / template_market.activate
//     (routes.tsv 407–410). This package declares only the Casbin (path, method)
//     actions those points grant and checks the resolved admin's permission set
//     against them; the points' catalog registration
//     (permissions.DefaultCatalog) is the integrator's shared wiring and stays
//     out of this package.
//  2. 错误码与状态码一致 — every service failure maps to a fixed v11 machine
//     code with a fixed generic message, so no internal detail leaks:
//     template_market_disabled → 422, template_catalog_unavailable → 502,
//     template_market_item_not_found → 404, template_dir_conflict → 409,
//     template_package_invalid → 422, template_not_installed → 404,
//     template_package_unavailable → 422, validation_failed → 422, anything
//     else → 500 internal_error. The catalog response (already built by the
//     service) strips package_url / package_hash / signature.
//
// The catalog / install / activate state lives in object storage, so a wired
// Service needs the D16a object store plus the Downloader / PublicKeyProvider /
// Audit / ActivateStore seams; the adapter passes the resolved admin id into
// Install so the service can record install audit rows. Without an injected
// ActivateStore the service returns its explicit "activate store not wired"
// error and this adapter maps it to 500 rather than faking success.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitTemplateMarketRouter exposes the route group
// for mounting and tests. The caller owns the /admin group prefix and the JWT +
// permission middleware upstream.
package templatemarket

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	tmsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatemarket"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks. They mirror
// the template_market.read / template_market.install / template_market.activate
// entries the integrator registers in permissions.DefaultCatalog (06-builder.md
// §A1; v11 route.php:1211,1213,1215,1217). A role holding a point carries exactly
// these (path, method) policies; the super-admin Wildcard authorizes all of them
// via Set.Allows. No path segment here is a greedy catch-all, so no keyMatch2
// wildcard is needed.
var (
	templateMarketCatalogAction  = permissions.Action{Path: "/admin/template-market", Method: http.MethodGet}
	templateMarketRefreshAction  = permissions.Action{Path: "/admin/template-market/refresh", Method: http.MethodPost}
	templateMarketInstallAction  = permissions.Action{Path: "/admin/template-market/install", Method: http.MethodPost}
	templateMarketActivateAction = permissions.Action{Path: "/admin/template-market/activate", Method: http.MethodPost}
)

// Templater is the minimal slice of templatemarket.Service this adapter needs.
// A concrete *templatemarket.Service satisfies it; defining the interface here
// keeps the adapter decoupled from the service's full surface.
type Templater interface {
	Catalog(ctx context.Context) (*tmsvc.CatalogResult, error)
	RefreshCatalog(ctx context.Context) (*tmsvc.RefreshResult, error)
	Install(ctx context.Context, id string, adminID uint) (*tmsvc.InstallResult, error)
	Activate(ctx context.Context, dir string, version *string) (*tmsvc.ActivateResult, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// TemplateMarketApi is the HTTP adapter for the /admin/template-market family.
type TemplateMarketApi struct {
	svc   Templater
	actor ActorResolver
}

// NewTemplateMarketApi builds the adapter. svc is required — a nil svc panics
// immediately, because the endpoint is never usable without the template-market
// service (object store + catalog fetcher). actor may be nil to force default
// deny.
func NewTemplateMarketApi(svc Templater, actor ActorResolver) *TemplateMarketApi {
	if svc == nil {
		panic("templatemarket: nil service")
	}
	return &TemplateMarketApi{svc: svc, actor: actor}
}

// InitTemplateMarketRouter mounts the /admin/template-market route family
// (reference/raw/routes.tsv 407–410) onto the given router group. The caller owns
// the group prefix (/admin) and the JWT + permission middleware upstream.
func InitTemplateMarketRouter(group *gin.RouterGroup, api *TemplateMarketApi) {
	group.GET("template-market", api.Catalog)
	group.POST("template-market/refresh", api.Refresh)
	group.POST("template-market/install", api.Install)
	group.POST("template-market/activate", api.Activate)
}

// Catalog handles GET /admin/template-market. Coarse point: template_market.read.
// It returns the signature-verified catalog merged with the local install state,
// with package_url / package_hash / signature already stripped by the service.
func (a *TemplateMarketApi) Catalog(c *gin.Context) {
	if _, ok := a.authorized(c, templateMarketCatalogAction); !ok {
		return
	}
	res, err := a.svc.Catalog(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if res == nil {
		res = &tmsvc.CatalogResult{}
	}
	if res.Items == nil {
		res.Items = []tmsvc.CatalogItem{}
	}
	if res.Local == nil {
		res.Local = []tmsvc.LocalTemplate{}
	}
	response.OkWithData(res, c)
}

// Refresh handles POST /admin/template-market/refresh. Coarse point:
// template_market.read. It force-re-pulls the catalog and returns the verified
// item count (v11 TemplateMarketService::refreshCatalog).
func (a *TemplateMarketApi) Refresh(c *gin.Context) {
	if _, ok := a.authorized(c, templateMarketRefreshAction); !ok {
		return
	}
	res, err := a.svc.RefreshCatalog(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Install handles POST /admin/template-market/install. Coarse point:
// template_market.install. The body carries a single `id` string; a
// missing/null/non-string/empty id is validation_failed. The resolved admin id
// is passed through so the service records install audit rows.
func (a *TemplateMarketApi) Install(c *gin.Context) {
	adminID, ok := a.authorized(c, templateMarketInstallAction)
	if !ok {
		return
	}
	var p installPayload
	if !a.bindBody(c, &p) {
		return
	}
	res, err := a.svc.Install(c.Request.Context(), p.ID, adminID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Activate handles POST /admin/template-market/activate. Coarse point:
// template_market.activate. The body carries a required `dir` string and an
// optional `version` string; a missing/null/non-string/empty dir, or a
// non-string/empty version, is validation_failed. The version shape
// (^[0-9]{14}(?:-[0-9a-f]{8})?$) is the service's job.
func (a *TemplateMarketApi) Activate(c *gin.Context) {
	if _, ok := a.authorized(c, templateMarketActivateAction); !ok {
		return
	}
	var p activatePayload
	if !a.bindBody(c, &p) {
		return
	}
	res, err := a.svc.Activate(c.Request.Context(), p.Dir, p.Version)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// --- request bodies ---------------------------------------------------------

// installPayload mirrors v11 TemplateMarket::install body keys (id only). id is
// decoded manually so an absent key, an explicit JSON null, a non-string value
// and an empty string all map to validation_failed.
type installPayload struct {
	ID string
}

func (p *installPayload) fromRaw(raw map[string]json.RawMessage) error {
	v, ok := raw["id"]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, &p.ID); err != nil {
		return errBadBody
	}
	if p.ID == "" {
		return errBadBody
	}
	return nil
}

// activatePayload mirrors v11 TemplateMarket::activate body keys (dir, optional
// version). dir must be present, non-null, non-empty string; version is
// optional (absent or null → nil) but must be a non-empty string when present.
type activatePayload struct {
	Dir     string
	Version *string
}

func (p *activatePayload) fromRaw(raw map[string]json.RawMessage) error {
	v, ok := raw["dir"]
	if !ok || isJSONNull(v) {
		return errBadBody
	}
	if err := json.Unmarshal(v, &p.Dir); err != nil {
		return errBadBody
	}
	if p.Dir == "" {
		return errBadBody
	}
	if v, ok := raw["version"]; ok && !isJSONNull(v) {
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return errBadBody
		}
		if s == "" {
			return errBadBody
		}
		p.Version = &s
	}
	return nil
}

// --- shared plumbing --------------------------------------------------------

// bindBody reads the JSON body once, rejects a malformed body, and decodes it
// through the payload's fromRaw (which enforces presence/null/type). On any
// failure it writes validation_failed and returns false.
func (a *TemplateMarketApi) bindBody(c *gin.Context, p interface {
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
// or empty required string); the caller maps it to validation_failed.
var errBadBody = &bodyShapeError{}

type bodyShapeError struct{}

func (e *bodyShapeError) Error() string { return "templatemarket: bad body shape" }

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check. It runs before any service call, so a denied
// request never reaches the object store or the catalog fetcher (权限拒绝不读
// 对象). It returns the actor id and ok=false after writing the failure
// response.
func (a *TemplateMarketApi) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	return id, true
}

// writeServiceError maps the templatemarket sentinel errors to v11 machine
// codes and HTTP statuses. The message is a fixed generic string — the
// underlying error text (including the gate's rejection reasons) is never
// echoed, so no internal detail leaks into the response or logs.
func (a *TemplateMarketApi) writeServiceError(c *gin.Context, err error) {
	switch tmsvc.Code(err) {
	case "template_market_disabled":
		a.writeError(c, http.StatusUnprocessableEntity, "template_market_disabled", "模板市场开关未开启")
	case "template_catalog_unavailable":
		a.writeError(c, http.StatusBadGateway, "template_catalog_unavailable", "模板市场目录不可用")
	case "template_market_item_not_found":
		a.writeError(c, http.StatusNotFound, "template_market_item_not_found", "模板市场条目不存在")
	case "template_dir_conflict":
		a.writeError(c, http.StatusConflict, "template_dir_conflict", "该目录与内建模板同名，无法安装")
	case "template_package_invalid":
		a.writeError(c, http.StatusUnprocessableEntity, "template_package_invalid", "模板包不合法，已拒绝安装")
	case "template_not_installed":
		a.writeError(c, http.StatusNotFound, "template_not_installed", "该模板尚未安装")
	case "template_package_unavailable":
		a.writeError(c, http.StatusUnprocessableEntity, "template_package_unavailable", "模板包不可用")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors templatefile.TemplateFileApi).
func (a *TemplateMarketApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
