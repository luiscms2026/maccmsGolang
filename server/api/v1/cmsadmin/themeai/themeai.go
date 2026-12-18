// Package themeai is the HTTP adapter for the D14「主题 AI」slice
// (v11 app/admin/route/route.php:1291-1302, app/admin/controller/ThemeAi.php,
// reference/raw/routes.tsv 679-683, trace V40733/V40796/V40857/V40898/V40975).
// It maps the already-implemented service slice server/service/ai/themeai onto
// the /admin/theme-ai route family:
//
//	POST /admin/theme-ai/generate-design  GenerateDesign  — 201 {task_id}（入队，不调模型）
//	POST /admin/theme-ai/detect           Detect          — 201 {task_id}（文本/截图/网址）
//	POST /admin/theme-ai/generate-apply   GenerateApply   — 200（同步应用审阅后的检测结果，不调 AI）
//	POST /admin/theme-ai/generate-image   GenerateImage   — 201 {task_id}（Logo/头像，issue #27）
//	GET  /admin/theme-ai/tasks/:id        Task            — 200 任务轮询
//
// Permission points (v11 route.php:1291-1302): detect / generate-image / task
// require only theme_ai.generate; generate-design and generate-apply — because
// they create or publish a theme in place — additionally stack theme_design.write
// + theme_design.publish. This adapter ENFORCES that stack in-slice (review P1):
// a role holding only theme_ai.generate must NOT be able to create or publish a
// theme, so generate-design / generate-apply require the actor's Casbin set to
// authorize the endpoint action (theme_ai.generate) AND at least one action of
// each designer point (theme_design.write, theme_design.publish). The canonical
// (path, method) actions declared here are the same ones the integrator seeds
// into permissions.DefaultCatalog when registering the three points; this
// package only declares them and checks the resolved set, it never edits the
// shared catalog.
//
// Rate limiting is owned by the service (themeai.RateLimiter: per-admin shared
// fixed window 5/min + 50/hour, fail-closed on Valkey failure). The service
// consumes quota before enqueue; the adapter only maps the resulting sentinel
// errors (themeai.Code) to HTTP, including the real Retry-After header for 429
// and 503.
//
// Sentinel-error mapping (v11 ErrorCode → HTTP status):
//
//	validation_failed              → 422
//	not_found                      → 404
//	too_many_requests              → 429 + Retry-After
//	dependency_unavailable         → 503 + Retry-After
//	theme_ai_disabled              → 403
//	theme_ai_key_missing           → 422
//	theme_ai_image_disabled        → 403
//	theme_ai_image_key_missing     → 422
//
// The service also forwards *task.Error unchanged from its ai/task enqueue
// boundary (e.g. task.Enqueue's control-character / empty-prompt
// validation_failed); those codes are mapped here too so a cross-package
// validation failure surfaces as 422, never 500.
//
// Response envelope is the admin-side GVA envelope (code/data/msg): success via
// response.OkWithData (code=0) and enqueue endpoints with HTTP 201, failure via
// writeError (code=7) with the v11 machine code in data.error and the correct
// HTTP status (mirrors the sibling cmsadmin adapters). The v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here (raw/gva.md 信封口径).
//
// Scope honesty: this adapter does not register routes into the global router;
// InitThemeAiRouter exposes the route group for mounting and tests. The service
// slice persists/enqueues through injected boundaries (JobService / QueuePusher /
// ThemeDesignBoundary / TaskFinder); the production GORM/Valkey/D06 adapters are
// not wired yet (待联调), so the adapter is exercised against synthetic fakes in
// tests.
package themeai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"

	themeaisvc "github.com/flipped-aurora/gin-vue-admin/server/service/ai/themeai"
)

// Canonical Casbin actions for the theme-ai endpoints (v11 route.php:1291-1302).
// A role holding theme_ai.generate carries exactly these (path, method) policies;
// the super-admin Wildcard authorizes all of them via Set.Allows. The integrator
// registers these same (path, method) pairs when seeding the theme_ai.generate
// point.
var (
	actionGenerateDesign = permissions.Action{Path: "/admin/theme-ai/generate-design", Method: http.MethodPost}
	actionDetect         = permissions.Action{Path: "/admin/theme-ai/detect", Method: http.MethodPost}
	actionGenerateApply  = permissions.Action{Path: "/admin/theme-ai/generate-apply", Method: http.MethodPost}
	actionGenerateImage  = permissions.Action{Path: "/admin/theme-ai/generate-image", Method: http.MethodPost}
	actionTask           = permissions.Action{Path: "/admin/theme-ai/tasks/:id", Method: http.MethodGet}
)

// v11 permission-point names (v11 route.php:1291-1302). theme_ai.generate is
// also declared by the service as themeaisvc.PermissionGenerate; the two
// designer points are declared here because this adapter is the first consumer
// of the stacked requirement and the integrator needs the canonical names.
const (
	// PointThemeAIGenerate authorizes detect / generate-image / task polling,
	// and is the base point for generate-design / generate-apply.
	PointThemeAIGenerate = "theme_ai.generate"
	// PointThemeDesignWrite is the designer write point stacked on
	// generate-design / generate-apply.
	PointThemeDesignWrite = "theme_design.write"
	// PointThemeDesignPublish is the designer publish point stacked on
	// generate-design / generate-apply.
	PointThemeDesignPublish = "theme_design.publish"
)

// themeDesignWriteActions / themeDesignPublishActions are the v11
// theme_design.write / theme_design.publish point action sets
// (route.php:1261,1263,1265,1269,1271,1277). generate-design / generate-apply
// stack these two points on top of theme_ai.generate (route.php:1291-1299), so a
// role holding only theme_ai.generate must NOT be able to create or publish a
// theme. Because the sibling D06 themedesign adapter may register a subset of
// these actions while its endpoints land incrementally, the gate requires the
// actor to authorize AT LEAST ONE action of each designer point — a point is
// granted whole, so any holder authorizes all of its registered actions — which
// rejects theme_ai.generate-only roles without over-coupling to D06's exact
// registered action count.
var (
	themeDesignWriteActions = []permissions.Action{
		{Path: "/admin/theme-design/:dir/draft", Method: http.MethodPut},
		{Path: "/admin/theme-design/:dir/rollback", Method: http.MethodPost},
		{Path: "/admin/theme-design/:dir/page-builder/init-page", Method: http.MethodPost},
	}
	themeDesignPublishActions = []permissions.Action{
		{Path: "/admin/theme-design/create-from-preset", Method: http.MethodPost},
		{Path: "/admin/theme-design/:dir/publish", Method: http.MethodPost},
		{Path: "/admin/theme-design/:dir/activate", Method: http.MethodPost},
	}
)

// Field-shape bounds mirroring the v11 validators (AdminThemeAi*Validate).
const (
	newNameMax      = 60
	urlMax          = 2000
	fontFamilyMax   = 200
	imageMessageMax = 600
)

// regexes mirroring the v11 validators.
var (
	// newDirRe is AdminThemeAiGenerateDesignValidate.new_dir / ApplyValidate.new_dir.
	newDirRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	// imageDataRe is AdminThemeAiDetectValidate.image_data: optional
	// data:<mime>, prefix then one-or-more base64 characters.
	imageDataRe = regexp.MustCompile(`^(?:data:[^,]+,)?[A-Za-z0-9+/=\r\n]+$`)
	// taskIDRe is the v11 route pattern \d{1,20}.
	taskIDRe = regexp.MustCompile(`^\d{1,20}$`)
)

// detectImageTypes is AdminThemeAiDetectValidate.image_type enum.
var detectImageTypes = []string{"image/png", "image/jpeg", "image/webp", "image/gif"}

// detectModes is AdminThemeAiDetectValidate.mode enum.
var detectModes = []string{"text", "image", "url"}

// imageKinds is AdminThemeAiGenerateImageValidate.kind enum.
var imageKinds = []string{"logo", "avatar"}

// Service is the minimal slice of *themeaisvc.Service this adapter needs. A
// concrete *themeaisvc.Service satisfies it; defining the interface here keeps
// the adapter decoupled and lets tests inject a fake for the error paths.
type Service interface {
	GenerateDesign(ctx context.Context, adminID int64, in themeaisvc.GenerateDesignInput) (int64, error)
	Detect(ctx context.Context, adminID int64, in themeaisvc.DetectInput) (int64, error)
	GenerateImage(ctx context.Context, adminID int64, in themeaisvc.GenerateImageInput) (int64, error)
	ApplyDetected(ctx context.Context, in themeaisvc.ApplyInput) (themeaisvc.ApplyOutcome, error)
	TaskView(ctx context.Context, id int64) (themeaisvc.TaskView, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Api is the HTTP adapter for the /admin/theme-ai route family.
type Api struct {
	svc   Service
	actor ActorResolver
}

// NewApi builds the adapter. actor may be nil to force default deny (403); a
// nil svc is a programming error and panics immediately (mirroring the sibling
// themedesign adapter) — the endpoint is never usable without a service.
func NewApi(svc Service, actor ActorResolver) *Api {
	if svc == nil {
		panic("themeai: nil service")
	}
	return &Api{svc: svc, actor: actor}
}

// InitThemeAiRouter mounts the /admin/theme-ai route family (v11 route.php
// 1291-1302) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitThemeAiRouter(group *gin.RouterGroup, api *Api) {
	group.POST("theme-ai/generate-design", api.GenerateDesign)
	group.POST("theme-ai/detect", api.Detect)
	group.POST("theme-ai/generate-apply", api.GenerateApply)
	group.POST("theme-ai/generate-image", api.GenerateImage)
	group.GET("theme-ai/tasks/:id", api.Task)
}

// ——— handlers ———

// GenerateDesign handles POST /admin/theme-ai/generate-design (v11
// ThemeAi::generateDesign): enqueue a design task, returning {task_id} with 201.
// The service never calls the model. Requires theme_ai.generate +
// theme_design.write + theme_design.publish (v11 route.php:1291-1294). Request
// body keys are whitelisted to spec/new_name/new_dir; spec is required
// non-empty; new_name ≤ 60 runes; new_dir must be lowercase-alphanumeric-
// underscore-hyphen starting with a letter.
func (a *Api) GenerateDesign(c *gin.Context) {
	adminID, ok := a.authorizedStacked(c, actionGenerateDesign)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	if !a.assertKnownKeys(c, body, "spec", "new_name", "new_dir") {
		return
	}
	in, ok := a.parseGenerateDesign(c, body)
	if !ok {
		return
	}
	id, err := a.svc.GenerateDesign(c.Request.Context(), int64(adminID), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeCreated(c, gin.H{"task_id": id})
}

// Detect handles POST /admin/theme-ai/detect (v11 ThemeAi::detect): enqueue a
// text / image / url detection task, returning {task_id} with 201. Requires
// theme_ai.generate. Request body keys are whitelisted to
// mode/spec/image_type/image_data/url; the service owns the mode-specific
// semantic checks (empty text spec, image type/data/8MB, empty url).
func (a *Api) Detect(c *gin.Context) {
	adminID, ok := a.authorized(c, actionDetect)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	if !a.assertKnownKeys(c, body, "mode", "spec", "image_type", "image_data", "url") {
		return
	}
	in, ok := a.parseDetect(c, body)
	if !ok {
		return
	}
	id, err := a.svc.Detect(c.Request.Context(), int64(adminID), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeCreated(c, gin.H{"task_id": id})
}

// GenerateApply handles POST /admin/theme-ai/generate-apply (v11
// ThemeAi::generateApply): synchronously apply an already-reviewed detection
// result (colors / font_family / font_size) onto the current theme draft,
// writing the theme object through the D06 boundary — no AI call and no rate
// limit. Requires theme_ai.generate + theme_design.write + theme_design.publish
// (v11 route.php:1296-1299). Returns the ApplyOutcome with 200. Request body
// keys are whitelisted to colors/font_family/font_size/new_name/new_dir; an
// empty body (v11 `(array) post()` on no payload) applies the default
// font_size=16, matching v11.
func (a *Api) GenerateApply(c *gin.Context) {
	if _, ok := a.authorizedStacked(c, actionGenerateApply); !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	if !a.assertKnownKeys(c, body, "colors", "font_family", "font_size", "new_name", "new_dir") {
		return
	}
	in, ok := a.parseApply(c, body)
	if !ok {
		return
	}
	out, err := a.svc.ApplyDetected(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(out, c)
}

// GenerateImage handles POST /admin/theme-ai/generate-image (v11 ThemeAi::
// generateImage, issue #27): enqueue a logo/avatar generation task, returning
// {task_id} with 201. Requires theme_ai.generate. Request body keys are
// whitelisted to kind/message; kind is required in logo|avatar; message ≤ 600
// runes. Invalid kind/message is 422 and does NOT consume the rate limit (v11
// validates before the limiter).
func (a *Api) GenerateImage(c *gin.Context) {
	adminID, ok := a.authorized(c, actionGenerateImage)
	if !ok {
		return
	}
	body, ok := a.decodeObject(c)
	if !ok {
		return
	}
	if !a.assertKnownKeys(c, body, "kind", "message") {
		return
	}
	in, ok := a.parseGenerateImage(c, body)
	if !ok {
		return
	}
	id, err := a.svc.GenerateImage(c.Request.Context(), int64(adminID), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeCreated(c, gin.H{"task_id": id})
}

// Task handles GET /admin/theme-ai/tasks/:id (v11 ThemeAi::task): poll one
// theme task. Requires theme_ai.generate. A missing row or a non-theme_ai scope
// is 404 not_found; a non-numeric / overflowing id is 404 (the v11 route
// constrains :id to \d{1,20}, so a non-matching id never reaches the controller).
func (a *Api) Task(c *gin.Context) {
	if _, ok := a.authorized(c, actionTask); !ok {
		return
	}
	id, ok := a.idParam(c)
	if !ok {
		return
	}
	view, err := a.svc.TaskView(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(view, c)
}

// ——— permission gate ———

// resolveActor resolves the actor (identity + permission set) and writes the
// 401/403 failure response on any failure, returning ok=false. A nil resolver
// denies (403); a failed Resolve is 401; a nil set denies (403, default deny).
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

// authorized applies the endpoint's canonical Casbin action (detect /
// generate-image / task, all requiring only theme_ai.generate). It runs before
// any validation and before any service call.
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

// authorizedStacked applies the v11 three-point stack for generate-design /
// generate-apply: theme_ai.generate (the endpoint action) AND theme_design.write
// AND theme_design.publish. A role holding only theme_ai.generate is 403 — it
// must not be able to create or publish a theme in place. The super-admin
// Wildcard still authorizes everything via Set.Allows.
func (a *Api) authorizedStacked(c *gin.Context, action permissions.Action) (uint, bool) {
	id, set, ok := a.resolveActor(c)
	if !ok {
		return 0, false
	}
	if !set.Allows(action) ||
		!authorizesAny(set, themeDesignWriteActions) ||
		!authorizesAny(set, themeDesignPublishActions) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, false
	}
	return id, true
}

// authorizesAny reports whether the set authorizes at least one of the given
// actions (with super-admin Wildcard expansion). It is the point-presence check:
// a permission point is granted whole, so a role holding theme_design.write (or
// theme_design.publish) authorizes every one of that point's registered actions.
func authorizesAny(set *permissions.Set, actions []permissions.Action) bool {
	if set == nil {
		return false
	}
	for _, a := range actions {
		if set.Allows(a) {
			return true
		}
	}
	return false
}

// ——— error mapping ———

// serviceCode extracts the v11 machine code from the known error packages the
// themeai service can surface: its own *themeai.Error sentinels first, then the
// ai/task *task.Error it forwards unchanged from the enqueue boundary (e.g.
// task.Enqueue's control-character / empty-prompt validation_failed). Any other
// error yields "" and maps to 500 internal_error.
func serviceCode(err error) string {
	if c := themeaisvc.Code(err); c != "" {
		return c
	}
	return task.Code(err)
}

// writeServiceError maps the themeai service errors (themeai.Code, plus the
// ai/task codes the service forwards) to v11 machine codes and HTTP statuses,
// emitting the GVA code/data/msg envelope. The 429/503 cases carry a real
// Retry-After header. Anything unrecognized (a persistence or wiring failure) is
// 500 internal_error without leaking detail.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch serviceCode(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case "validation_failed":
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case "too_many_requests":
		a.writeRateLimited(c, themeaisvc.RetryAfter(err))
	case "dependency_unavailable":
		a.writeDependencyUnavailable(c, themeaisvc.RetryAfter(err))
	case "theme_ai_disabled":
		a.writeError(c, http.StatusForbidden, "theme_ai_disabled", "主题 AI 功能未启用")
	case "theme_ai_key_missing":
		a.writeError(c, http.StatusUnprocessableEntity, "theme_ai_key_missing", "主题 AI 未配置密钥")
	case "theme_ai_image_disabled":
		a.writeError(c, http.StatusForbidden, "theme_ai_image_disabled", "主题 AI 生图功能未启用")
	case "theme_ai_image_key_missing":
		a.writeError(c, http.StatusUnprocessableEntity, "theme_ai_image_key_missing", "主题 AI 生图未配置密钥")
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

// writeCreated writes the 201 envelope with data (v11 ApiResponse::ok(..., 201)).
func (a *Api) writeCreated(c *gin.Context, data any) {
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: data, Msg: "成功"})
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
// preservation. An empty (or whitespace-only) body is the v11 equivalent of
// `(array) $this->request->post()` on no payload — an empty object, so
// generate-apply falls through to the default font_size=16 instead of 422. A
// malformed body or a non-object body yields 422.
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

// parseGenerateDesign validates the generate-design body: spec required
// non-empty string, new_name optional string ≤ 60 runes, new_dir optional
// string matching ^[a-z][a-z0-9_-]{0,31}$.
func (a *Api) parseGenerateDesign(c *gin.Context, body map[string]any) (themeaisvc.GenerateDesignInput, bool) {
	var in themeaisvc.GenerateDesignInput

	spec, ok := requiredString(body, "spec")
	if !ok {
		a.invalid(c)
		return in, false
	}
	in.Spec = spec

	if raw, present := body["new_name"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > newNameMax {
			a.invalid(c)
			return in, false
		}
		in.NewName = &s
	}

	if raw, present := body["new_dir"]; present {
		s, ok := stringField(raw)
		if !ok || !newDirRe.MatchString(s) {
			a.invalid(c)
			return in, false
		}
		in.NewDir = &s
	}
	return in, true
}

// parseDetect validates the detect body: mode optional in text|image|url
// (default text), spec optional string, image_type optional in the four types,
// image_data optional base64-shaped string, url optional string ≤ 2000 runes.
// The service owns the mode-specific semantic checks.
func (a *Api) parseDetect(c *gin.Context, body map[string]any) (themeaisvc.DetectInput, bool) {
	in := themeaisvc.DetectInput{Mode: "text"}

	if raw, present := body["mode"]; present {
		s, ok := stringField(raw)
		if !ok || !contains(detectModes, s) {
			a.invalid(c)
			return in, false
		}
		in.Mode = s
	}

	if raw, present := body["spec"]; present {
		s, ok := stringField(raw)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Spec = s
	}

	if raw, present := body["image_type"]; present {
		s, ok := stringField(raw)
		if !ok || !contains(detectImageTypes, s) {
			a.invalid(c)
			return in, false
		}
		in.ImageType = &s
	}

	if raw, present := body["image_data"]; present {
		s, ok := stringField(raw)
		if !ok || !imageDataRe.MatchString(s) {
			a.invalid(c)
			return in, false
		}
		in.ImageData = &s
	}

	if raw, present := body["url"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > urlMax {
			a.invalid(c)
			return in, false
		}
		in.URL = &s
	}
	return in, true
}

// parseApply validates the generate-apply body: colors optional object (string
// values only; non-string values are ignored by the service's whitelist
// sanitizer), font_family optional string ≤ 200 runes, font_size optional
// integer 12..22 (default 16), new_name optional string ≤ 60 runes, new_dir
// optional string matching ^[a-z][a-z0-9_-]{0,31}$.
func (a *Api) parseApply(c *gin.Context, body map[string]any) (themeaisvc.ApplyInput, bool) {
	in := themeaisvc.ApplyInput{FontSize: 16}

	if raw, present := body["colors"]; present {
		obj, ok := raw.(map[string]any)
		if !ok {
			a.invalid(c)
			return in, false
		}
		colors := make(map[string]string, len(obj))
		for k, v := range obj {
			if s, ok := v.(string); ok {
				colors[k] = s
			}
			// non-string values are silently ignored (v11 validHex is_string guard).
		}
		in.Colors = colors
	}

	if raw, present := body["font_family"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > fontFamilyMax {
			a.invalid(c)
			return in, false
		}
		in.FontFamily = s
	}

	if raw, present := body["font_size"]; present {
		n, ok := intField(raw)
		if !ok || n < 12 || n > 22 {
			a.invalid(c)
			return in, false
		}
		in.FontSize = n
	}

	if raw, present := body["new_name"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > newNameMax {
			a.invalid(c)
			return in, false
		}
		in.NewName = &s
	}

	if raw, present := body["new_dir"]; present {
		s, ok := stringField(raw)
		if !ok || !newDirRe.MatchString(s) {
			a.invalid(c)
			return in, false
		}
		in.NewDir = &s
	}
	return in, true
}

// parseGenerateImage validates the generate-image body: kind required in
// logo|avatar, message optional string ≤ 600 runes.
func (a *Api) parseGenerateImage(c *gin.Context, body map[string]any) (themeaisvc.GenerateImageInput, bool) {
	var in themeaisvc.GenerateImageInput

	raw, present := body["kind"]
	if !present {
		a.invalid(c)
		return in, false
	}
	kind, ok := stringField(raw)
	if !ok || !contains(imageKinds, kind) {
		a.invalid(c)
		return in, false
	}
	in.Kind = kind

	if raw, present := body["message"]; present {
		s, ok := stringField(raw)
		if !ok || utf8.RuneCountInString(s) > imageMessageMax {
			a.invalid(c)
			return in, false
		}
		in.Message = s
	}
	return in, true
}

// idParam parses the :id path parameter as a positive 1..20 digit integer (the
// v11 route pattern \d{1,20}). A non-matching / overflowing id is 404 not_found
// (a non-matching id never reaches the controller in v11).
func (a *Api) idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	if !taskIDRe.MatchString(raw) {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// ——— value helpers ———

// requiredString extracts a present, non-empty string field (v11 `require`).
func requiredString(body map[string]any, key string) (string, bool) {
	raw, present := body[key]
	if !present {
		return "", false
	}
	s, ok := raw.(string)
	if !ok || s == "" {
		return "", false
	}
	return s, true
}

// stringField extracts a JSON string value.
func stringField(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// intField extracts an exact integer (json.Number). ok=false for a non-number
// or a fractional value.
func intField(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return int(i), true
}

// contains reports whether s is in list.
func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}
