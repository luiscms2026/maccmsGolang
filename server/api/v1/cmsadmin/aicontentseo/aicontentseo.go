// Package aicontentseo is the HTTP adapter for the D14 内容 SEO 读/生成 slice
// (v11 app/admin/controller/ContentAi.php seo/generateSeo,
// app/admin/route/route.php:1561/1563, reference/raw/routes.tsv 513-514, trace
// V03332/V03373). It maps the already-implemented service slice
// service/ai/contentseo (S71400: New/Prepare/Find/Generate) onto the route
// family:
//
//	GET  /admin/ai/content/:mid/:id/seo   Seo         ai_suggestion.read   — 读取已生成内容 SEO
//	POST /admin/ai/content/:mid/:id/seo   GenerateSeo ai_suggestion.create — 生成（同步，不排队）
//
// Permission: GET requires ai_suggestion.read and POST requires
// ai_suggestion.create (v11 AdminPermission). This adapter enforces them BEFORE
// any service call, mirroring v11: the adapter resolves the actor's Casbin
// permission set (service/cmsadmin/permissions.Set) and requires the specific
// (path, method) action for the endpoint. A nil actor denies everything (403
// forbidden); a failed Resolve maps to 401 unauthorized; a resolved set missing
// the action maps to 403 forbidden. The service slice carries no authorization
// boundary, so this adapter is the single gate. The ai_suggestion.read/create
// permission-point catalog entries themselves are registered by the integrator
// (shared wiring, out of scope for this package).
//
// Request contract (v11 ContentAi::seo/generateSeo):
//
//   - GET reads the optional `lang` query parameter (empty/absent → "zh-Hans",
//     the v11 config default), then prepare() validates lang (one of the nine
//     LANGUAGES → else 422 validation_failed) and mid (vod/art/manga → else 422)
//     and loads the content row (missing → 404 not_found), then find() returns
//     the stored seo_ai_result row for (mid, rid, lang) — or null when nothing
//     has been generated yet. Unknown query keys are ignored (v11 seo() has no
//     array_diff_key gate).
//   - POST reads the JSON body; only the `lang` key is allowed (v11
//     generateSeo's array_diff_key gate — any other key → 422
//     validation_failed). prepare() then builds the source payload and
//     generate() either calls the AI driver (only when ai_seo is enabled +
//     api_key set + provider "openai") or falls back; a driver failure or an
//     unusable model response also falls back. The result is persisted into
//     seo_ai_result (UK mid,rid,lang; status 1=generated/2=fallback;
//     source_hash = sha1 of the source payload) and returned.
//   - The v11 route constrains both :mid and :id to `\d+`, so a non-digit
//     segment never matches the route (404 not_found); a digit-but-invalid mid
//     (not 1/2/8) or a non-positive rid surfaces as 422 validation_failed from
//     prepare() (the service's documented Go-side hardening for rid ≤ 0).
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0, HTTP 200 — the generate path is synchronous, not
// an enqueue), failure via writeError (code=7) with the v11 machine code kept
// in data.error and the correct HTTP status. The GET success data is {seo:
// {title,keywords,description,generation_status,source_hash}|null} and the POST
// success data is {state:"done", task_id:null, seo:{...}}, mirroring v11's
// ApiResponse payloads. The v11 frontend-native status/error/message/trace_id
// envelope is applied by the integration wiring, not here (raw/gva.md 信封口径).
//
// Sentinel-error mapping (v11 ErrorCode → HTTP status), via contentseo.Code:
//
//	validation_failed → 422
//	not_found         → 404
//	(anything else)   → 500 internal_error
//
// Scope honesty: this adapter does not register routes into the global router
// (shared wiring stays with the integrator); InitRouter exposes the route group
// for mounting and tests. The contentseo service persists through injected
// boundaries (Store / ConfigProvider / driver.Driver / Invalidator); the
// production GORM store adapter (vod/art/manga content tables, content taxonomy,
// seo_ai_result table) and the driver-backed AI client / page-cache invalidator
// are not wired yet (待联调), so this adapter is exercised against synthetic
// fakes (MemoryStore + driver.FakeDriver) in tests.
package aicontentseo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentseo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Permission-point names for the two endpoints (routes.tsv 513-514:
// ai_suggestion.read / ai_suggestion.create). They are the canonical point
// names the integrator seeds when registering the ai_suggestion.* catalog
// entries; this package only declares the names and checks the resolved set,
// it never edits the shared catalog.
const (
	PointRead  = "ai_suggestion.read"
	PointWrite = "ai_suggestion.create"
)

// Canonical Casbin actions for the content-SEO endpoints (routes.tsv 513-514).
// A role holding the matching point carries exactly these (path, method)
// policies — alongside the other ai_suggestion.* routes — and the super-admin
// Wildcard authorizes them via Set.Allows. The integrator registers these same
// (path, method) pairs when seeding the ai_suggestion.* points.
var (
	actionRead  = permissions.Action{Path: "/admin/ai/content/:mid/:id/seo", Method: http.MethodGet}
	actionWrite = permissions.Action{Path: "/admin/ai/content/:mid/:id/seo", Method: http.MethodPost}
)

// defaultLang is the v11 fallback language when the request carries no (or an
// empty) lang: ConfigService::get('lang')['default'] ?? 'zh-Hans' (ContentAi::
// seoLanguage). The service validates against the nine LANGUAGES regardless.
const defaultLang = "zh-Hans"

// Service is the minimal slice of *contentseo.Service this adapter needs
// (prepare → find for read, prepare → generate for write). A concrete
// *contentseo.Service satisfies it; defining the interface here keeps the
// adapter decoupled and lets tests inject a fake for the error paths.
type Service interface {
	Prepare(ctx context.Context, mid, rid int64, lang string) (contentseo.Payload, error)
	Find(ctx context.Context, mid, rid int64, lang string) (*contentseo.SEO, error)
	Generate(ctx context.Context, p contentseo.Payload) (contentseo.SEO, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Api is the HTTP adapter for GET/POST /admin/ai/content/:mid/:id/seo.
type Api struct {
	svc   Service
	actor ActorResolver
}

// NewApi builds the adapter. actor may be nil to force default deny (403); a
// nil svc is a programming error and panics immediately (the endpoint is never
// usable without the contentseo service).
func NewApi(svc Service, actor ActorResolver) *Api {
	if svc == nil {
		panic("aicontentseo: nil service")
	}
	return &Api{svc: svc, actor: actor}
}

// InitRouter mounts the /admin/ai/content/:mid/:id/seo route family (v11
// route.php:1561/1563) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("ai/content/:mid/:id/seo", api.Seo)
	group.POST("ai/content/:mid/:id/seo", api.GenerateSeo)
}

// seoView is the wire shape of the stored/generated SEO result (v11 SeoAiService::
// find()/persist() return: {title, keywords, description, generation_status,
// source_hash}).
type seoView struct {
	Title            string `json:"title"`
	Keywords         string `json:"keywords"`
	Description      string `json:"description"`
	GenerationStatus string `json:"generation_status"`
	SourceHash       string `json:"source_hash"`
}

// toSeoView projects a service SEO into the wire view.
func toSeoView(s contentseo.SEO) seoView {
	return seoView{
		Title:            s.Title,
		Keywords:         s.Keywords,
		Description:      s.Description,
		GenerationStatus: s.GenerationStatus,
		SourceHash:       s.SourceHash,
	}
}

// toSeoViewOrNil projects a nullable SEO into the wire view, preserving the
// v11 null result for GET when nothing has been generated yet.
func toSeoViewOrNil(s *contentseo.SEO) *seoView {
	if s == nil {
		return nil
	}
	v := toSeoView(*s)
	return &v
}

// ——— handlers ———

// Seo handles GET /admin/ai/content/:mid/:id/seo (v11 ContentAi::seo): read the
// stored SEO for (mid, id, lang). Requires ai_suggestion.read. lang is read from
// the query (empty/absent → "zh-Hans"); prepare() validates lang/mid and loads
// the content row, then find() returns the stored result (or null).
func (a *Api) Seo(c *gin.Context) {
	if _, ok := a.authorized(c, actionRead); !ok {
		return
	}
	mid, ok := a.midParam(c)
	if !ok {
		return
	}
	rid, ok := a.idParam(c)
	if !ok {
		return
	}
	lang := a.langFromQuery(c)

	if _, err := a.svc.Prepare(c.Request.Context(), mid, rid, lang); err != nil {
		a.writeServiceError(c, err)
		return
	}
	result, err := a.svc.Find(c.Request.Context(), mid, rid, lang)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"seo": toSeoViewOrNil(result)}, c)
}

// GenerateSeo handles POST /admin/ai/content/:mid/:id/seo (v11 ContentAi::
// generateSeo): synchronously generate (or fall back on) the content SEO.
// Requires ai_suggestion.create. The body may carry only the optional lang key
// (any other key → 422); prepare() builds the payload and generate() persists
// the seo_ai_result row (status 1=generated/2=fallback) and returns it.
func (a *Api) GenerateSeo(c *gin.Context) {
	if _, ok := a.authorized(c, actionWrite); !ok {
		return
	}
	mid, ok := a.midParam(c)
	if !ok {
		return
	}
	rid, ok := a.idParam(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	lang, ok := a.parseGenerateBody(c, body)
	if !ok {
		return
	}

	p, err := a.svc.Prepare(c.Request.Context(), mid, rid, lang)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	result, err := a.svc.Generate(c.Request.Context(), p)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"state":   "done",
		"task_id": nil,
		"seo":     toSeoView(result),
	}, c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the admin
// id, or writes the failure response (401 unauthorized / 403 forbidden) and
// returns ok=false. It runs before any validation and before any service call.
func (a *Api) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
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

// ——— error mapping ———

// writeServiceError maps the contentseo sentinel errors (contentseo.Code) to
// v11 machine codes and HTTP statuses, then emits the GVA code/data/msg
// envelope. Anything unrecognized (a persistence or wiring failure) is 500
// internal_error without leaking detail.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch contentseo.Code(err) {
	case contentseo.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case contentseo.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *Api) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors the sibling
// cmsadmin adapters).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// ——— request parsing ———

// midParam parses the :mid path parameter as a decimal digit sequence (`\d+`,
// v11 route pattern). A non-digit or overflowing segment never matches the v11
// route and surfaces as 404 not_found; a digit value (including "0") is passed
// through to prepare(), which validates the module id (vod/art/manga → else 422).
func (a *Api) midParam(c *gin.Context) (int64, bool) {
	raw := c.Param("mid")
	if !isDigits(raw) {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// idParam parses the :id path parameter as a decimal digit sequence (`\d+`,
// v11 route pattern). A non-digit or overflowing segment surfaces as 404
// not_found; a digit value (including "0") is passed through to prepare(),
// which rejects non-positive rid with 422 validation_failed.
func (a *Api) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if !isDigits(raw) {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// isDigits reports whether s is a non-empty run of ASCII digits (v11 `\d+`).
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// langFromQuery returns the GET lang: the query value when non-empty, else the
// default "zh-Hans" (v11 ContentAi::language — empty/absent lang falls back).
func (a *Api) langFromQuery(c *gin.Context) string {
	if v := c.Query("lang"); v != "" {
		return v
	}
	return defaultLang
}

// decodeObject reads the JSON request body into a map with json.Number
// preservation. An empty body is the v11 equivalent of `(array) post()` on no
// payload — an empty object, so generate falls through to the default lang
// instead of 422. A malformed body or a non-object body yields 422.
func (a *Api) decodeObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return map[string]any{}, true
		}
		a.invalid(c)
		return nil, false
	}
	if raw == nil {
		raw = map[string]any{}
	}
	return raw, true
}

// parseGenerateBody validates the generate body against v11 ContentAi::
// generateSeo's array_diff_key gate: only `lang` is allowed; any other key is
// 422. lang is read as a string when present (an empty/absent/non-string lang
// falls back to "zh-Hans", mirroring v11's `(string)` cast + empty check).
func (a *Api) parseGenerateBody(c *gin.Context, body map[string]any) (string, bool) {
	for k := range body {
		if k != "lang" {
			a.invalid(c)
			return "", false
		}
	}
	raw, present := body["lang"]
	if !present {
		return defaultLang, true
	}
	switch v := raw.(type) {
	case string:
		if v == "" {
			return defaultLang, true
		}
		return v, true
	case json.Number:
		return v.String(), true
	default:
		return defaultLang, true
	}
}
