// Package aicontent is the HTTP adapter for the D14「AI 内容同步生成与批量生成」slice
// (v11 app/admin/route/route.php:1570-1579, app/admin/controller/AiContentGenerate.php /
// AiContentProvider.php / ContentAi.php, reference/raw/routes.tsv 517-521, trace
// V03524/V03566/V03599/V03633/V03691). It maps the already-implemented service
// slice server/service/ai/contentgen (Generate/Batch/Models/Test/TaskStatus)
// onto the /admin/ai/content route family:
//
//	POST /admin/ai/content/generate  Generate  ai_suggestion.create             — 单条同步生成（简介/标签/SEO 标题）
//	POST /admin/ai/content/batch     Batch     ai_suggestion.create             — 批量同步生成（影片/文章/专题）
//	GET  /admin/ai/content/models    Models    config.read|config_scope.ai_content — 服务商可用模型
//	POST /admin/ai/content/test      Test      config.update|config_scope.ai_content — 通道连接测试
//	GET  /admin/ai/content/tasks/:id Task      ai_suggestion.read               — 任务轮询
//
// The permission points are enforced here BEFORE any service call, mirroring v11
// AdminPermission: the adapter resolves the actor's Casbin permission set
// (service/cmsadmin/permissions.Set) and requires the endpoint's canonical
// (path, method) action. A nil actor denies everything (403 forbidden); a failed
// Resolve maps to 401 unauthorized; a resolved set missing the action maps to
// 403 forbidden. generate/batch/task are single-point (ai_suggestion.create /
// ai_suggestion.read). models/test are OR-of-points: config.read (coarse,
// {GET /admin/config/:scope}) OR config_scope.ai_content (scoped, which must
// also carry the concrete {GET /admin/ai/content/models} / {POST /admin/ai/content/test}
// actions), mirrored with authorizedAny exactly like the sibling jobs/upload
// limits adapter. The permission-point catalog entries themselves are registered
// by the integrator (shared wiring, out of scope for this package).
//
// Sentinel-error mapping (v11 ErrorCode → HTTP status), via contentgen.Code plus
// the ai/task code the service can forward from its enqueue boundary:
//
//	validation_failed         → 422
//	assistant_no_key          → 422
//	not_found                 → 404
//	too_many_requests         → 429 + Retry-After
//	ai_daily_quota_exceeded   → 429
//	assistant_upstream_failed → 502
//	dependency_unavailable    → 503 + Retry-After
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0), failure via writeError (code=7) with the v11
// machine code kept in data.error and the correct HTTP status (mirrors the
// sibling cmsadmin adapters). The v11 frontend-native status/error/message/
// trace_id envelope is applied by the integration wiring, not here.
//
// Scope honesty: this adapter does not register routes into the global router
// (shared wiring stays with the integrator); InitAiContentRouter exposes the
// route group for mounting and tests. The contentgen service slice persists /
// enqueues / calls the model through injected boundaries (ai/task, ai/budget,
// ai/driver, content row Store); the production GORM/Valkey/driver adapters and
// the content-row Store are not wired yet (待联调), so the adapter is exercised
// against synthetic fakes in tests. The ai_content channel resolution (v11
// AiContentChannel) is the integrator's ConfigProvider, not this package's.
package aicontent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentgen"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the /admin/ai/content endpoints (routes.tsv
// 517-521). A role holding the matching point carries these (path, method)
// policies; the super-admin Wildcard authorizes all of them via Set.Allows. The
// integrator registers these same (path, method) pairs when seeding the points.
var (
	actionGenerate = permissions.Action{Path: "/admin/ai/content/generate", Method: http.MethodPost}
	actionBatch    = permissions.Action{Path: "/admin/ai/content/batch", Method: http.MethodPost}
	actionModels   = permissions.Action{Path: "/admin/ai/content/models", Method: http.MethodGet}
	actionTest     = permissions.Action{Path: "/admin/ai/content/test", Method: http.MethodPost}
	actionTask     = permissions.Action{Path: "/admin/ai/content/tasks/:id", Method: http.MethodGet}
)

// Coarse config-point actions for the OR-of-points models/test gates (v11
// `config.read|config_scope.ai_content` / `config.update|config_scope.ai_content`):
// config.read grants {GET /admin/config/:scope} and config.update grants
// {PUT /admin/config/:scope} (permissions.DefaultCatalog). config_scope.ai_content
// additionally carries the concrete ai/content/models + ai/content/test actions
// (the integrator adds them when wiring the ai_content scope, alongside the
// /admin/config/ai_content GET/PUT pair produced by ConfigScopePoint).
var (
	configReadAction   = permissions.Action{Path: "/admin/config/:scope", Method: http.MethodGet}
	configUpdateAction = permissions.Action{Path: "/admin/config/:scope", Method: http.MethodPut}
)

// modelsReadActions is the OR action set for GET /admin/ai/content/models:
// config_scope.ai_content (the concrete models action) | config.read (coarse).
var modelsReadActions = []permissions.Action{actionModels, configReadAction}

// testWriteActions is the OR action set for POST /admin/ai/content/test:
// config_scope.ai_content (the concrete test action) | config.update (coarse).
var testWriteActions = []permissions.Action{actionTest, configUpdateAction}

// Field-shape bounds mirroring the v11 validators (AdminAiContentGenerateValidate /
// AdminAiContentBatchValidate).
const (
	contentIDMax = 4294967295 // strict_uint between:0,4294967295
	contentIDMin = 0
	idsMax       = 1000 // ids.max
	fieldMaxLen  = 255  // data values / content_name string_if_present
)

// dataKeys are the six v10 template variables (v11 AiContentGenerateService::DATA_KEYS),
// the only keys Generate accepts in its data map.
var dataKeys = []string{"title", "type", "year", "area", "actor", "director"}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Service is the minimal slice of *contentgen.Service this adapter needs. A
// concrete *contentgen.Service satisfies it; defining the interface here keeps
// the adapter decoupled and lets tests inject a fake for the error paths.
type Service interface {
	Generate(ctx context.Context, adminID int64, contentType string, contentID int64, contentName string, data map[string]string) (contentgen.GenerateResult, error)
	Batch(ctx context.Context, adminID int64, contentType string, ids []int64) (contentgen.BatchResult, error)
	Models(provider string) ([]contentgen.Model, error)
	Test(ctx context.Context, adminID int64) (contentgen.TestResult, error)
	TaskStatus(ctx context.Context, id int64) (contentgen.TaskStatus, error)
}

// Api is the HTTP adapter for the /admin/ai/content route family.
type Api struct {
	svc   Service
	actor ActorResolver
}

// NewApi builds the adapter. actor may be nil to force default deny (403); a
// nil svc is a programming error and panics immediately (mirroring the sibling
// themedesign/themeai adapters) — the endpoint is never usable without a service.
func NewApi(svc Service, actor ActorResolver) *Api {
	if svc == nil {
		panic("aicontent: nil service")
	}
	return &Api{svc: svc, actor: actor}
}

// InitAiContentRouter mounts the /admin/ai/content route family (v11 route.php
// 1570-1579) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitAiContentRouter(group *gin.RouterGroup, api *Api) {
	group.POST("ai/content/generate", api.Generate)
	group.POST("ai/content/batch", api.Batch)
	group.GET("ai/content/models", api.Models)
	group.POST("ai/content/test", api.Test)
	group.GET("ai/content/tasks/:id", api.Task)
}

// ——— handlers ———

// Generate handles POST /admin/ai/content/generate (v11 AiContentGenerate::
// generate): one synchronous model call returning description/tags/seo_title.
// Coarse point: ai_suggestion.create. Request keys are whitelisted to
// content_type/content_id/content_name/data; data is a required object of the
// six template variables. The content table is never written.
func (a *Api) Generate(c *gin.Context) {
	adminID, ok := a.authorized(c, actionGenerate)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	contentType, contentID, contentName, vars, ok := a.parseGenerate(c, body)
	if !ok {
		return
	}
	res, err := a.svc.Generate(c.Request.Context(), int64(adminID), contentType, contentID, contentName, vars)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Batch handles POST /admin/ai/content/batch (v11 AiContentGenerate::batch):
// read rows by id and generate each in turn, returning a per-item
// success/failure list. Coarse point: ai_suggestion.create. Request keys are
// whitelisted to content_type/ids; ids is a required 1..1000 list of positive
// integers (over ai_content.batch_size is truncated by the service, not an error).
func (a *Api) Batch(c *gin.Context) {
	adminID, ok := a.authorized(c, actionBatch)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	contentType, ids, ok := a.parseBatch(c, body)
	if !ok {
		return
	}
	res, err := a.svc.Batch(c.Request.Context(), int64(adminID), contentType, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Models handles GET /admin/ai/content/models (v11 AiContentProvider::models):
// the provider's model catalog, wrapped in {items:[…]}. Coarse points:
// config.read | config_scope.ai_content. An unknown provider is 422.
func (a *Api) Models(c *gin.Context) {
	if _, ok := a.authorizedAny(c, modelsReadActions); !ok {
		return
	}
	provider := c.Query("provider")
	items, err := a.svc.Models(provider)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	// Guarantee a non-nil slice so the wire view renders [] rather than null.
	out := make([]contentgen.Model, 0, len(items))
	out = append(out, items...)
	response.OkWithData(gin.H{"items": out}, c)
}

// Test handles POST /admin/ai/content/test (v11 AiContentProvider::test): a
// synchronous channel connectivity probe. Coarse points: config.update |
// config_scope.ai_content. The result carries only {ok, reason, driver, model}
// — never the secret, endpoint or the provider's raw error. It never counts
// into the daily call budget.
func (a *Api) Test(c *gin.Context) {
	adminID, ok := a.authorizedAny(c, testWriteActions)
	if !ok {
		return
	}
	res, err := a.svc.Test(c.Request.Context(), int64(adminID))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Task handles GET /admin/ai/content/tasks/:id (v11 ContentAi::task): poll one
// ai_content task. Coarse point: ai_suggestion.read. A missing row or a
// non-ai_content/ai/ai_seo/ai_cover scope is 404; the view never carries the
// prompt, context or credentials. A non-numeric / overflowing id is 404 (the
// v11 route constrains :id to \d+, so a non-matching id never reaches the
// controller).
func (a *Api) Task(c *gin.Context) {
	if _, ok := a.authorized(c, actionTask); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	view, err := a.svc.TaskStatus(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(view, c)
}

// ——— permission gate ———

// resolveActor resolves the actor's identity + permission set, writing the
// 401/403 failure response and returning ok=false on any denial. It runs before
// any validation and before any service call.
func (a *Api) resolveActor(c *gin.Context) (uint, *permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, nil, false
	}
	if set == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	return id, set, true
}

// authorized enforces a single canonical action (generate/batch/test/task).
func (a *Api) authorized(c *gin.Context, action permissions.Action) (uint, bool) {
	id, set, ok := a.resolveActor(c)
	if !ok {
		return 0, false
	}
	if !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	return id, true
}

// authorizedAny enforces the OR-of-points permission for models/test: any one
// action in actions authorizes the request (config.read OR config_scope.ai_content
// for models; config.update OR config_scope.ai_content for test).
func (a *Api) authorizedAny(c *gin.Context, actions []permissions.Action) (uint, bool) {
	id, set, ok := a.resolveActor(c)
	if !ok {
		return 0, false
	}
	for _, act := range actions {
		if set.Allows(act) {
			return id, true
		}
	}
	a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
	return 0, false
}

// ——— error mapping ———

// serviceCode extracts the v11 machine code from the known error packages the
// contentgen service can surface: its own *contentgen.Error sentinels first,
// then the ai/task *task.Error it can forward from its enqueue boundary. Any
// other error yields "" and maps to 500 internal_error.
func serviceCode(err error) string {
	if c := contentgen.Code(err); c != "" {
		return c
	}
	return task.Code(err)
}

// writeServiceError maps the contentgen service errors (plus the ai/task codes
// it forwards) to v11 machine codes and HTTP statuses, emitting the GVA
// code/data/msg envelope. The 429 too_many_requests and 503 dependency
// cases carry a real Retry-After header; ai_daily_quota_exceeded is 429
// without one (a daily ceiling, not a fixed-window rate limit). Anything
// unrecognized (a persistence or wiring failure) is 500 internal_error without
// leaking detail.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch serviceCode(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "assistant_no_key":
		a.writeError(c, http.StatusUnprocessableEntity, "assistant_no_key", "AI 内容通道未配置密钥")
	case "too_many_requests":
		a.writeRateLimited(c, contentgen.RetryAfter(err))
	case "ai_daily_quota_exceeded":
		a.writeError(c, http.StatusTooManyRequests, "ai_daily_quota_exceeded", "AI 每日调用额度已用完")
	case "assistant_upstream_failed":
		a.writeError(c, http.StatusBadGateway, "assistant_upstream_failed", "AI 上游调用失败")
	case "dependency_unavailable":
		a.writeDependencyUnavailable(c, contentgen.RetryAfter(err))
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeRateLimited writes 429 too_many_requests with a real Retry-After (whole
// seconds, at least 1).
func (a *Api) writeRateLimited(c *gin.Context, retryAfter time.Duration) {
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
	a.writeError(c, http.StatusTooManyRequests, "too_many_requests", "请求过于频繁")
}

// writeDependencyUnavailable writes 503 dependency_unavailable (Valkey
// fail-closed) with a Retry-After.
func (a *Api) writeDependencyUnavailable(c *gin.Context, retryAfter time.Duration) {
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
	a.writeError(c, http.StatusServiceUnavailable, "dependency_unavailable", "依赖服务不可用")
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
// preservation. An empty body yields an empty map (so required-field checks
// then fail 422, mirroring v11's required rules). A malformed body or a
// non-object body yields 422.
func (a *Api) decodeObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		if err == io.EOF {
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

// assertKnownKeys mirrors v11's array_diff_key gate: any body key outside the
// allowed set is 422 validation_failed.
func (a *Api) assertKnownKeys(c *gin.Context, body map[string]any, allowed ...string) bool {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, k := range allowed {
		allowedSet[k] = struct{}{}
	}
	for k := range body {
		if _, ok := allowedSet[k]; !ok {
			a.invalid(c)
			return false
		}
	}
	return true
}

// parseGenerate validates the generate body: {content_type?, content_id?,
// content_name?, data}. content_type defaults to "video" (only when absent —
// a present but empty/invalid value is 422); content_id defaults to 0;
// content_name defaults to ""; data is a required object of the six template
// keys, each null or scalar non-bool ≤ 255. It returns the resolved values and
// the trimmed 6-key vars map mirroring v11's controller.
func (a *Api) parseGenerate(c *gin.Context, body map[string]any) (string, int64, string, map[string]string, bool) {
	if !a.assertKnownKeys(c, body, "content_type", "content_id", "content_name", "data") {
		return "", 0, "", nil, false
	}

	contentType := "video"
	if raw, present := body["content_type"]; present {
		s, ok := raw.(string)
		if !ok || !contentgen.IsContentType(s) {
			a.invalid(c)
			return "", 0, "", nil, false
		}
		contentType = s
	}

	var contentID int64
	if raw, present := body["content_id"]; present {
		n, ok := uintValue(raw, contentIDMax)
		if !ok {
			a.invalid(c)
			return "", 0, "", nil, false
		}
		contentID = n
	}

	var contentName string
	if raw, present := body["content_name"]; present {
		s, ok := raw.(string)
		if !ok || utf8.RuneCountInString(s) > fieldMaxLen {
			a.invalid(c)
			return "", 0, "", nil, false
		}
		contentName = strings.TrimSpace(s)
	}

	raw, present := body["data"]
	if !present {
		a.invalid(c)
		return "", 0, "", nil, false
	}
	vars, ok := parseDataFields(raw)
	if !ok {
		a.invalid(c)
		return "", 0, "", nil, false
	}
	return contentType, contentID, contentName, vars, true
}

// parseBatch validates the batch body: {content_type?, ids}. content_type
// defaults to "video"; ids is a required 1..1000 list of positive integers
// (is_list — a JSON array, not an object).
func (a *Api) parseBatch(c *gin.Context, body map[string]any) (string, []int64, bool) {
	if !a.assertKnownKeys(c, body, "content_type", "ids") {
		return "", nil, false
	}

	contentType := "video"
	if raw, present := body["content_type"]; present {
		s, ok := raw.(string)
		if !ok || !contentgen.IsContentType(s) {
			a.invalid(c)
			return "", nil, false
		}
		contentType = s
	}

	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return "", nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 || len(arr) > idsMax {
		a.invalid(c)
		return "", nil, false
	}
	ids := make([]int64, 0, len(arr))
	for _, e := range arr {
		n, ok := int64Value(e)
		if !ok || n < 1 || n > contentIDMax {
			a.invalid(c)
			return "", nil, false
		}
		ids = append(ids, n)
	}
	return contentType, ids, true
}

// parseDataFields validates the generate data object (v11 check_data): keys ⊆
// the six DATA_KEYS, each value null or a scalar non-bool ≤ 255. It returns the
// trimmed 6-key vars map (absent/null → empty string), mirroring the v11
// controller's isset($data[$key]) ? trim((string) $data[$key]) : "" coercion.
func parseDataFields(raw any) (map[string]string, bool) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	allowed := make(map[string]struct{}, len(dataKeys))
	for _, k := range dataKeys {
		allowed[k] = struct{}{}
	}
	for k := range obj {
		if _, ok := allowed[k]; !ok {
			return nil, false
		}
	}

	vars := make(map[string]string, len(dataKeys))
	for _, key := range dataKeys {
		v, present := obj[key]
		if !present || v == nil {
			vars[key] = ""
			continue
		}
		s, ok := dataScalar(v)
		if !ok || utf8.RuneCountInString(s) > fieldMaxLen {
			return nil, false
		}
		vars[key] = strings.TrimSpace(s)
	}
	return vars, true
}

// dataScalar extracts a JSON scalar as a string (string/number only; bool, null
// and nested array/object are rejected), mirroring v11 check_data's
// `!is_scalar || is_bool` rejection (null is handled by the caller).
func dataScalar(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case json.Number:
		return t.String(), true
	default:
		return "", false
	}
}

// idParam parses the :id path parameter as a positive int64. The v11 route
// constrains :id to \d+, so a non-numeric / empty / zero / overflowing id never
// matches and surfaces as 404 not_found (not 422).
func (a *Api) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// ——— value helpers ———

// int64Value parses a JSON value as an exact integer (json.Number). ok=false
// when the value is not a JSON number or has a fractional part.
func int64Value(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}

// uintValue parses a JSON value as a non-negative integer within [0, max]
// (v11 strict_uint|between). ok=false for a negative / fractional / non-number /
// out-of-range value.
func uintValue(v any, max int64) (int64, bool) {
	n, ok := int64Value(v)
	if !ok || n < contentIDMin || n > max {
		return 0, false
	}
	return n, true
}
