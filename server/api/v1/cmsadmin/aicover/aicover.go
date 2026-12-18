// Package aicover is the HTTP adapter for the D14「影片 AI 封面生成与恢复」
// slice (v11 app/admin/controller/ContentAi.php generateCover/revertCover,
// app/admin/route/route.php:1565/1567, reference/raw/routes.tsv 515-516, trace
// V03428/V03477). It maps the already-implemented service slice
// service/ai/cover (S11402: Prepare/Generate/Revert) onto the route family:
//
//	POST   /admin/ai/vods/:id/cover   GenerateCover — 生成影片 AI 封面（同步，不排队）
//	DELETE /admin/ai/vods/:id/cover   RevertCover   — 恢复首次生成前的封面
//
// Permission: both endpoints require the coarse vod.update point (v11
// AdminPermission('vod.update')). This adapter enforces it BEFORE any service
// call, mirroring v11: the adapter resolves the actor's Casbin permission set
// (service/cmsadmin/permissions.Set) and requires the specific (path, method)
// action for the endpoint. A nil actor denies everything (403 forbidden); a
// failed Resolve maps to 401 unauthorized; a resolved set missing the action
// maps to 403 forbidden. The service slice carries no authorization boundary,
// so this adapter is the single gate. The vod.update permission-point catalog
// entry itself ({POST/DELETE /admin/ai/vods/:id/cover, ...} plus the rest of
// the vod.update routes) is registered by the integrator (shared wiring, out of
// scope for this package).
//
// Request contract (v11 ContentAi::generateCover): the POST body may carry only
// the optional `extra_prompt` key (any other key → 422 validation_failed);
// extra_prompt is appended to the image prompt, and a non-string extra_prompt
// is silently treated as empty (v11 `is_string(...) ? ... : ”`). The DELETE
// body is ignored (v11 revertCover reads nothing).
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0, HTTP 200 — the generate path is synchronous, not
// an enqueue), failure via writeError (code=7) with the v11 machine code kept
// in data.error and the correct HTTP status. The generate success data is
// {state:"done", task_id:null, seo:null, cover:{pic,pic_thumb,pic_original}}
// and the revert success data is {cover:{pic,pic_thumb,pic_original}},
// mirroring v11's ApiResponse payloads. The v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here (raw/gva.md 信封口径).
//
// Sentinel-error mapping (v11 ErrorCode → HTTP status), via cover.Code:
//
//	ai_cover_disabled          → 403
//	ai_cover_key_missing       → 422
//	ai_cover_original_missing  → 422
//	ai_cover_response_invalid  → 422
//	ai_cover_rate_limited      → 429
//	ai_daily_quota_exceeded    → 429
//	not_found                  → 404
//	dependency_unavailable     → 503
//
// Scope honesty: this adapter does not register routes into the global router
// (shared wiring stays with the integrator); InitRouter exposes the route group
// for mounting and tests. The cover service persists through injected
// boundaries (Store / ImageGenerator / ImageStore / BudgetGuard / Invalidator);
// the production vod GORM adapter, the driver-backed image client, the
// per-admin 5/min+50/hour rate limiter (v11 consumeRateLimit, ai_cover_rate_limited
// is declared but cache-backed — not wired here) and the page-cache/Meili
// invalidator are not wired yet (待联调), so this adapter is exercised against
// synthetic fakes in tests.
package aicover

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	coverpkg "github.com/flipped-aurora/gin-vue-admin/server/service/ai/cover"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// PointVodUpdate is the v11 permission-point name for the cover endpoints
// (route.php:1565/1567: AdminPermission('vod.update')). It is the canonical
// point name the integrator seeds when registering the vod.update catalog
// entry; this package only declares the point name and checks the resolved
// set, it never edits the shared catalog.
const PointVodUpdate = "vod.update"

// Canonical Casbin actions for the cover endpoints (routes.tsv 515-516). A role
// holding vod.update carries exactly these (path, method) policies — alongside
// the other vod.update routes — and the super-admin Wildcard authorizes them
// via Set.Allows. The integrator registers these same (path, method) pairs when
// seeding the vod.update point.
var (
	actionGenerate = permissions.Action{Path: "/admin/ai/vods/:id/cover", Method: http.MethodPost}
	actionRevert   = permissions.Action{Path: "/admin/ai/vods/:id/cover", Method: http.MethodDelete}
)

// Service is the minimal slice of *cover.Service this adapter needs
// (prepare → generate, revert). A concrete *cover.Service satisfies it;
// defining the interface here keeps the adapter decoupled and lets tests inject
// a fake for the error paths.
type Service interface {
	Prepare(ctx context.Context, id int64, extraPrompt string) (coverpkg.Payload, error)
	Generate(ctx context.Context, p coverpkg.Payload) (coverpkg.Result, error)
	Revert(ctx context.Context, id int64) (coverpkg.Result, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Api is the HTTP adapter for POST/DELETE /admin/ai/vods/:id/cover.
type Api struct {
	svc   Service
	actor ActorResolver
}

// NewApi builds the adapter. actor may be nil to force default deny (403); a
// nil svc is a programming error and panics immediately (the endpoint is never
// usable without the cover service).
func NewApi(svc Service, actor ActorResolver) *Api {
	if svc == nil {
		panic("aicover: nil service")
	}
	return &Api{svc: svc, actor: actor}
}

// InitRouter mounts the /admin/ai/vods/:id/cover route family (v11
// route.php:1565/1567) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("ai/vods/:id/cover", api.GenerateCover)
	group.DELETE("ai/vods/:id/cover", api.RevertCover)
}

// coverView is the wire shape of the cover payload (v11
// VodAiCoverService::generate()/revert() result: {pic, pic_thumb, pic_original}).
type coverView struct {
	Pic         string `json:"pic"`
	PicThumb    string `json:"pic_thumb"`
	PicOriginal string `json:"pic_original"`
}

// toCoverView projects a service Result into the wire view.
func toCoverView(r coverpkg.Result) coverView {
	return coverView{Pic: r.Pic, PicThumb: r.PicThumb, PicOriginal: r.PicOriginal}
}

// ——— handlers ———

// GenerateCover handles POST /admin/ai/vods/:id/cover (v11 ContentAi::
// generateCover): synchronously generate a movie AI cover. Requires vod.update.
// The body may carry only the optional extra_prompt key; a non-string
// extra_prompt is treated as empty (v11 is_string guard), any other key is 422.
func (a *Api) GenerateCover(c *gin.Context) {
	if _, ok := a.authorized(c, actionGenerate); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	extraPrompt, ok := a.parseGenerateBody(c, body)
	if !ok {
		return
	}

	p, err := a.svc.Prepare(c.Request.Context(), id, extraPrompt)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	res, err := a.svc.Generate(c.Request.Context(), p)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	response.OkWithData(gin.H{
		"state":   "done",
		"task_id": nil,
		"seo":     nil,
		"cover":   toCoverView(res),
	}, c)
}

// RevertCover handles DELETE /admin/ai/vods/:id/cover (v11 ContentAi::
// revertCover): restore the pre-first-generation cover. Requires vod.update.
// The request body is ignored (v11 reads none).
func (a *Api) RevertCover(c *gin.Context) {
	if _, ok := a.authorized(c, actionRevert); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	res, err := a.svc.Revert(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"cover": toCoverView(res)}, c)
}

// ——— permission gate ———

// authorized resolves the actor (identity + permission set) and applies the
// coarse vod.update check for the endpoint's action. It returns the admin id,
// or writes the failure response (401 unauthorized / 403 forbidden) and returns
// ok=false. It runs before any validation and before any service call.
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

// writeServiceError maps the cover service sentinel errors (cover.Code) to v11
// machine codes and HTTP statuses, then emits the GVA code/data/msg envelope.
// Anything unrecognized (a persistence or wiring failure, or a driver error
// passed through mapImageError without a cover code) is 500 internal_error
// without leaking detail.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch coverpkg.Code(err) {
	case coverpkg.CodeDisabled:
		a.writeError(c, http.StatusForbidden, "ai_cover_disabled", "AI 封面功能未启用")
	case coverpkg.CodeKeyMissing:
		a.writeError(c, http.StatusUnprocessableEntity, "ai_cover_key_missing", "AI 封面未配置密钥")
	case coverpkg.CodeOriginalMissing:
		a.writeError(c, http.StatusUnprocessableEntity, "ai_cover_original_missing", "未找到首次生成前的原始封面")
	case coverpkg.CodeResponseInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, "ai_cover_response_invalid", "AI 封面响应无效")
	case coverpkg.CodeRateLimited:
		a.writeError(c, http.StatusTooManyRequests, "ai_cover_rate_limited", "AI 封面生成请求过于频繁")
	case coverpkg.CodeDailyQuotaExceeded:
		a.writeError(c, http.StatusTooManyRequests, "ai_daily_quota_exceeded", "AI 每日调用额度已用完")
	case coverpkg.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case coverpkg.CodeDependencyUnavailable:
		a.writeError(c, http.StatusServiceUnavailable, "dependency_unavailable", "依赖服务不可用")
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

// decodeObject reads the JSON request body into a map with json.Number
// preservation. An empty body is the v11 equivalent of `(array) post()` on no
// payload — an empty object, so generate falls through to an empty extra_prompt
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

// parseGenerateBody validates the generate body against v11
// ContentAi::generateCover's array_diff_key gate: only `extra_prompt` is
// allowed; any other key is 422. extra_prompt must be a string when present and
// is dropped (treated as empty) otherwise — matching v11's
// `is_string($data['extra_prompt'] ?? null) ? (string) ... : ”`.
func (a *Api) parseGenerateBody(c *gin.Context, body map[string]any) (string, bool) {
	for k := range body {
		if k != "extra_prompt" {
			a.invalid(c)
			return "", false
		}
	}
	raw, present := body["extra_prompt"]
	if !present {
		return "", true
	}
	s, ok := raw.(string)
	if !ok {
		return "", true
	}
	return s, true
}

// idParam parses the :id path parameter as a positive int64. The v11 route
// constrains :id to `\d+`, so a non-numeric / empty / zero / overflowing id
// never matches and surfaces as 404 not_found (not 422).
func (a *Api) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}
