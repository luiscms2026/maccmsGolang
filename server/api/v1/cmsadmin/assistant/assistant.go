// Package assistant is the HTTP adapter for the D14 admin-console AI assistant /
// editor-assist / content-enhance slices (v11 app/admin/route/route.php:1621–1630,
// app/admin/controller/Assistant.php / EditorAssist.php / AiContentEnhance.php,
// reference/raw/routes.tsv 535-539, trace V44424/V44459/V44561/V03750/V03776).
// It maps the already-implemented service slice service/ai/assistant (S1409:
// AdminAssistantService.Status/Chat, EditorAssistService.Generate,
// AiContentEnhanceService.Status/Enhance) onto the route family:
//
//	GET  /admin/ai/assistant/status   Status         — 后台助手是否可用
//	POST /admin/ai/assistant/chat     Chat           — 后台助手提问
//	POST /admin/ai/editor-assist      Generate       — 编辑器 AI 写作/续写代理（固定 30 次/分）
//	GET  /admin/ai/content/enhance    Status         — 编辑页润色是否可用
//	POST /admin/ai/content/enhance    Enhance        — 编辑页字段 AI 润色
//
// Authentication: all five endpoints carry only AdminAuth (v11 route.php
// 1619-1630 comments: these endpoints deliberately do NOT mount a
// AdminPermission point, so a sub-admin is not denied by default after an
// upgrade). The finer access_scope=super gate is enforced inside the service
// via Admin.HasStar (the super-admin '*' permission point), mirroring v11
// AdminAssistantService::assertAccessAllowed. This adapter therefore resolves
// only the admin identity + permission set: a failed Resolve maps to 401
// unauthorized; a nil resolver is 403 (no identity); and the resolved
// Wildcard marker is passed as Admin.HasStar so the service returns 403
// forbidden when access_scope=super and the admin lacks '*'. editor-assist and
// content/enhance carry no '*' gate (login-only, v11 same).
//
// Request contract (v11 controllers + validators):
//
//   - chat body keys ⊆ {message, history, locale, menu_labels}; message must be
//     a string (default ""), history a JSON array (default []), locale one of
//     the nine admin UI languages (absent/null → nil), menu_labels a JSON array
//     of strings (default []). Extra keys are 422. The service re-sanitizes the
//     question/history/menu labels and rejects empty question / secret paste.
//   - editor-assist body keys ⊆ {system_prompt, user_prompt}; both optional
//     strings (default ""); the service truncates to 32000 chars and rejects
//     both-empty with 422.
//   - enhance body keys ⊆ {draft, field, title, content_type}; draft is a
//     required non-empty string ≤ 32000; field ∈ {blurb, content} (default
//     blurb); title an optional string ≤ 255 (default ""); content_type ∈
//     {video, article, topic} (default video).
//
// Sentinel-error mapping (v11 ErrorCode → HTTP status), via assistant.Code:
//
//	forbidden                 → 403
//	assistant_disabled        → 403
//	editor_ai_disabled        → 403
//	validation_failed         → 422
//	assistant_no_key          → 422
//	assistant_secret_paste    → 422
//	plugin_not_enabled        → 422
//	too_many_requests         → 429 + Retry-After
//	ai_daily_quota_exceeded   → 429
//	assistant_upstream_failed → 502
//	dependency_unavailable    → 503 + Retry-After
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0, HTTP 200), failure via writeError (code=7) with
// the v11 machine code kept in data.error and the correct HTTP status (mirrors
// the sibling cmsadmin adapters). The v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here.
//
// Scope honesty: this adapter does not register routes into the global router
// (shared wiring stays with the integrator); InitRouter exposes the route group
// for mounting and tests. The assistant service performs every outbound call
// through the injected ai/driver boundary and its per-admin rate limits through
// the injected RateLimiter (the shared SocialRateLimiter in production); the
// production ConfigProvider/EnvSnapshot/OutcomeLogger/knowledge-base dir and
// the real driver are not wired yet (待联调), so the adapter is exercised
// against synthetic fakes in tests.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	assistantsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ai/assistant"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Admin UI locale whitelist (v11 AdminAssistantChatValidate locale.in).
var validLocales = map[string]struct{}{
	"zh-Hans": {}, "zh-Hant": {}, "en": {}, "ja": {}, "ko": {}, "de": {}, "es": {}, "fr": {}, "pt": {},
}

// Request-shape bounds mirroring the v11 validators (AdminAssistantChatValidate /
// AdminEditorAssistValidate / AdminAiContentEnhanceValidate).
const (
	enhanceDraftMaxRunes = 32000 // AiContentEnhanceService::MAX_DRAFT_LENGTH
	enhanceTitleMaxRunes = 255   // title.string_if_present:255
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. The permission set carries the
// super-admin '*' Wildcard marker used for the assistant access_scope=super
// gate; editor-assist and content/enhance only need the id.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// AssistantService is the minimal slice of *assistantsvc.Service this adapter
// needs (status + chat). A concrete *assistantsvc.Service satisfies it.
type AssistantService interface {
	Status(ctx context.Context, admin assistantsvc.Admin) (assistantsvc.StatusResult, error)
	Chat(ctx context.Context, admin assistantsvc.Admin, question string, history []assistantsvc.HistoryInput, locale *string, menuLabels []string) (assistantsvc.ChatResult, error)
}

// EditorService is the minimal slice of *assistantsvc.EditorService this
// adapter needs (editor-assist generate).
type EditorService interface {
	Generate(ctx context.Context, adminID int64, systemPrompt, userPrompt string) (assistantsvc.EditorResult, error)
}

// EnhanceService is the minimal slice of *assistantsvc.EnhanceService this
// adapter needs (status + enhance).
type EnhanceService interface {
	Status() assistantsvc.EnhanceStatus
	Enhance(ctx context.Context, adminID int64, draft, field, title, contentType string) (assistantsvc.EnhanceResult, error)
}

// Api is the HTTP adapter for the /admin/ai assistant/editor-assist/enhance
// route family.
type Api struct {
	assistant AssistantService
	editor    EditorService
	enhance   EnhanceService
	actor     ActorResolver
}

// NewApi builds the adapter. actor may be nil to force default deny (403); any
// nil service is a programming error and panics immediately (the endpoints are
// never usable without their services).
func NewApi(assistantSvc AssistantService, editorSvc EditorService, enhanceSvc EnhanceService, actor ActorResolver) *Api {
	if assistantSvc == nil {
		panic("assistant: nil assistant service")
	}
	if editorSvc == nil {
		panic("assistant: nil editor service")
	}
	if enhanceSvc == nil {
		panic("assistant: nil enhance service")
	}
	return &Api{assistant: assistantSvc, editor: editorSvc, enhance: enhanceSvc, actor: actor}
}

// InitRouter mounts the /admin/ai assistant route family (v11 route.php
// 1621-1630) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("ai/assistant/status", api.AssistantStatus)
	group.POST("ai/assistant/chat", api.AssistantChat)
	group.POST("ai/editor-assist", api.EditorAssist)
	group.GET("ai/content/enhance", api.EnhanceStatus)
	group.POST("ai/content/enhance", api.Enhance)
}

// ——— handlers ———

// AssistantStatus handles GET /admin/ai/assistant/status (v11 Assistant::status):
// the access_scope=super gate applies exactly as it does to chat, then
// enabled = admin_assistant.enabled && merged api_key != "".
func (a *Api) AssistantStatus(c *gin.Context) {
	admin, ok := a.resolveAdmin(c)
	if !ok {
		return
	}
	res, err := a.assistant.Status(c.Request.Context(), admin)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// AssistantChat handles POST /admin/ai/assistant/chat (v11 Assistant::chat):
// one knowledge-base + LLM call returning {reply, citations}. The service
// enforces the v11 order: access gate → enabled → api_key → rate limit →
// sanitize question → secret-paste → history/menu → retrieve → model call.
func (a *Api) AssistantChat(c *gin.Context) {
	admin, ok := a.resolveAdmin(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	question, history, locale, menuLabels, ok := a.parseChat(c, body)
	if !ok {
		return
	}
	res, err := a.assistant.Chat(c.Request.Context(), admin, question, history, locale, menuLabels)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// EditorAssist handles POST /admin/ai/editor-assist (v11 EditorAssist::generate):
// the rich-text editor write/continue proxy, fixed 30/min per admin (enforced
// in the service). Login-only, no '*' gate.
func (a *Api) EditorAssist(c *gin.Context) {
	adminID, ok := a.resolveAdminID(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	systemPrompt, userPrompt, ok := a.parseEditor(c, body)
	if !ok {
		return
	}
	res, err := a.editor.Generate(c.Request.Context(), adminID, systemPrompt, userPrompt)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// EnhanceStatus handles GET /admin/ai/content/enhance (v11 AiContentEnhance::
// status): available = aicontent plugin active && ai_content channel has secret
// + endpoint. Login-only.
func (a *Api) EnhanceStatus(c *gin.Context) {
	if _, ok := a.resolveAdminID(c); !ok {
		return
	}
	response.OkWithData(a.enhance.Status(), c)
}

// Enhance handles POST /admin/ai/content/enhance (v11 AiContentEnhance::enhance):
// plugin gate → 30/min rate limit → empty draft → channel credentials → daily
// budget → model call. It never writes the content table. Login-only.
func (a *Api) Enhance(c *gin.Context) {
	adminID, ok := a.resolveAdminID(c)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	draft, field, title, contentType, ok := a.parseEnhance(c, body)
	if !ok {
		return
	}
	res, err := a.enhance.Enhance(c.Request.Context(), adminID, draft, field, title, contentType)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// ——— actor resolution ———

// resolveActor resolves the admin identity (id) and permission set, writing the
// 401/403 failure response and returning ok=false on denial. Unlike the
// point-gated sibling adapters, a resolved nil set is not denied here: these
// endpoints carry no permission point (v11 only AdminAuth), so a nil set only
// yields HasStar=false for the access_scope=super gate.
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
	return id, set, true
}

// resolveAdmin resolves the identity and builds the service Admin value with
// HasStar = the resolved super-admin Wildcard marker.
func (a *Api) resolveAdmin(c *gin.Context) (assistantsvc.Admin, bool) {
	id, set, ok := a.resolveActor(c)
	if !ok {
		return assistantsvc.Admin{}, false
	}
	return assistantsvc.Admin{ID: int64(id), HasStar: set != nil && set.IsWildcard()}, true
}

// resolveAdminID resolves just the admin id (editor-assist / content/enhance
// carry no '*' gate).
func (a *Api) resolveAdminID(c *gin.Context) (int64, bool) {
	id, _, ok := a.resolveActor(c)
	if !ok {
		return 0, false
	}
	return int64(id), true
}

// ——— error mapping ———

// writeServiceError maps the assistant service sentinel errors (assistant.Code)
// to v11 machine codes and HTTP statuses, then emits the GVA code/data/msg
// envelope. The 429 too_many_requests and 503 dependency cases carry a real
// Retry-After header; ai_daily_quota_exceeded is 429 without one (a daily
// ceiling, not a fixed-window rate limit). Anything unrecognized (a wiring or
// persistence failure) is 500 internal_error without leaking detail.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch assistantsvc.Code(err) {
	case assistantsvc.CodeForbidden:
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
	case assistantsvc.CodeAssistantDisabled:
		a.writeError(c, http.StatusForbidden, "assistant_disabled", "后台助手未启用")
	case assistantsvc.CodeEditorAiDisabled:
		a.writeError(c, http.StatusForbidden, "editor_ai_disabled", "编辑器 AI 未启用")
	case assistantsvc.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case assistantsvc.CodeAssistantNoKey:
		a.writeError(c, http.StatusUnprocessableEntity, "assistant_no_key", "AI 通道未配置密钥")
	case assistantsvc.CodeAssistantSecretPaste:
		a.writeError(c, http.StatusUnprocessableEntity, "assistant_secret_paste", "请勿粘贴密钥或私钥")
	case assistantsvc.CodePluginNotEnabled:
		a.writeError(c, http.StatusUnprocessableEntity, "plugin_not_enabled", "插件未启用")
	case assistantsvc.CodeTooManyRequests:
		a.writeRateLimited(c, assistantsvc.RetryAfter(err))
	case assistantsvc.CodeAiDailyQuotaExceeded:
		a.writeError(c, http.StatusTooManyRequests, "ai_daily_quota_exceeded", "AI 每日调用额度已用完")
	case assistantsvc.CodeAssistantUpstreamFailed:
		a.writeError(c, http.StatusBadGateway, "assistant_upstream_failed", "AI 上游调用失败")
	case assistantsvc.CodeDependencyUnavailable:
		a.writeDependencyUnavailable(c, assistantsvc.RetryAfter(err))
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
// then fail 422). A malformed body or a non-object body yields 422.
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

// isBlank reports whether a raw JSON value is null or the empty string — the
// two shapes think-validate skips non-require rules for (null/” skip, so they
// take the field's default). For the optional string/array/enum fields here the
// default coincides for null and ""; the one v11 distinction (an explicit empty
// locale string vs absent locale, which only changes a diagnostic prompt line)
// is collapsed to nil and noted in the package doc.
func isBlank(raw any) bool {
	if raw == nil {
		return true
	}
	s, ok := raw.(string)
	return ok && s == ""
}

// parseChat validates the chat body: {message?, history?, locale?, menu_labels?}.
// message defaults to ""; history defaults to []; locale defaults to nil;
// menu_labels defaults to []. Any extra key, non-string message, non-array
// history/menu_labels, non-string menu-label item, or unsupported locale is 422.
func (a *Api) parseChat(c *gin.Context, body map[string]any) (string, []assistantsvc.HistoryInput, *string, []string, bool) {
	if !a.assertKnownKeys(c, body, "message", "history", "locale", "menu_labels") {
		return "", nil, nil, nil, false
	}

	question := ""
	if raw, present := body["message"]; present && !isBlank(raw) {
		s, ok := raw.(string)
		if !ok {
			a.invalid(c)
			return "", nil, nil, nil, false
		}
		question = s
	}

	history := []assistantsvc.HistoryInput{}
	if raw, present := body["history"]; present && !isBlank(raw) {
		arr, ok := raw.([]any)
		if !ok {
			a.invalid(c)
			return "", nil, nil, nil, false
		}
		history = coerceHistory(arr)
	}

	var locale *string
	if raw, present := body["locale"]; present && !isBlank(raw) {
		s, ok := raw.(string)
		if !ok {
			a.invalid(c)
			return "", nil, nil, nil, false
		}
		if _, ok := validLocales[s]; !ok {
			a.invalid(c)
			return "", nil, nil, nil, false
		}
		locale = &s
	}

	menuLabels := []string{}
	if raw, present := body["menu_labels"]; present && !isBlank(raw) {
		arr, ok := raw.([]any)
		if !ok {
			a.invalid(c)
			return "", nil, nil, nil, false
		}
		labels := make([]string, 0, len(arr))
		for _, e := range arr {
			s, ok := e.(string)
			if !ok {
				a.invalid(c)
				return "", nil, nil, nil, false
			}
			labels = append(labels, s)
		}
		menuLabels = labels
	}

	return question, history, locale, menuLabels, true
}

// coerceHistory mirrors v11 sanitizeHistory's input coercion: each JSON object
// contributes its string "role" and stringified "content"; a non-object entry
// contributes empty role+content and is dropped by the service's role
// whitelist. The service still re-sanitizes (tail-10, role whitelist, strip
// tags, length) defensively.
func coerceHistory(arr []any) []assistantsvc.HistoryInput {
	out := make([]assistantsvc.HistoryInput, 0, len(arr))
	for _, e := range arr {
		obj, ok := e.(map[string]any)
		if !ok {
			out = append(out, assistantsvc.HistoryInput{})
			continue
		}
		role := ""
		if r, ok := obj["role"].(string); ok {
			role = r
		}
		content := ""
		if cv, present := obj["content"]; present {
			content = stringifyContent(cv)
		}
		out = append(out, assistantsvc.HistoryInput{Role: role, Content: content})
	}
	return out
}

// stringifyContent mirrors PHP (string) coercion for a history content value:
// string/number pass through, true → "1", everything else (false/null/object/
// array) → "" (the item is then dropped by the service).
func stringifyContent(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "1"
		}
		return ""
	default:
		return ""
	}
}

// parseEditor validates the editor-assist body: {system_prompt?, user_prompt?}.
// Both are optional strings defaulting to ""; a non-string value is 422. The
// service truncates to 32000 chars and rejects both-empty with 422.
func (a *Api) parseEditor(c *gin.Context, body map[string]any) (string, string, bool) {
	if !a.assertKnownKeys(c, body, "system_prompt", "user_prompt") {
		return "", "", false
	}

	systemPrompt := ""
	if raw, present := body["system_prompt"]; present && !isBlank(raw) {
		s, ok := raw.(string)
		if !ok {
			a.invalid(c)
			return "", "", false
		}
		systemPrompt = s
	}

	userPrompt := ""
	if raw, present := body["user_prompt"]; present && !isBlank(raw) {
		s, ok := raw.(string)
		if !ok {
			a.invalid(c)
			return "", "", false
		}
		userPrompt = s
	}

	return systemPrompt, userPrompt, true
}

// parseEnhance validates the enhance body: {draft, field?, title?, content_type?}.
// draft is required, a non-empty string ≤ 32000; field ∈ {blurb, content}
// (default blurb); title an optional string ≤ 255 (default ""); content_type ∈
// {video, article, topic} (default video).
func (a *Api) parseEnhance(c *gin.Context, body map[string]any) (string, string, string, string, bool) {
	if !a.assertKnownKeys(c, body, "draft", "field", "title", "content_type") {
		return "", "", "", "", false
	}

	raw, present := body["draft"]
	if !present || isBlank(raw) {
		a.invalid(c)
		return "", "", "", "", false
	}
	draft, ok := raw.(string)
	if !ok || utf8.RuneCountInString(draft) > enhanceDraftMaxRunes {
		a.invalid(c)
		return "", "", "", "", false
	}

	field := "blurb"
	if raw, present := body["field"]; present && !isBlank(raw) {
		s, ok := raw.(string)
		if !ok || (s != "blurb" && s != "content") {
			a.invalid(c)
			return "", "", "", "", false
		}
		field = s
	}

	title := ""
	if raw, present := body["title"]; present && !isBlank(raw) {
		s, ok := raw.(string)
		if !ok || utf8.RuneCountInString(s) > enhanceTitleMaxRunes {
			a.invalid(c)
			return "", "", "", "", false
		}
		title = strings.TrimSpace(s)
	}

	contentType := "video"
	if raw, present := body["content_type"]; present && !isBlank(raw) {
		s, ok := raw.(string)
		if !ok || (s != "video" && s != "article" && s != "topic") {
			a.invalid(c)
			return "", "", "", "", false
		}
		contentType = s
	}

	return draft, field, title, contentType, true
}
