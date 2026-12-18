// Package image is the HTTP adapter for the D14 member AI text-to-image
// endpoints (v11 app/api/controller/MemberAi.php, routes.tsv 470-472,
// reference/raw/trace.tsv V30337/V30421/V30464):
//
//	POST /api/ai/images           Create (202)
//	GET  /api/ai/images/statuses  Statuses
//	GET  /api/ai/images/{id}      Show
//
// The business rules (the switch check, the prompt/thread_id shape, the
// concurrency gate, the quota charge and the read-back ownership scoping) all
// live in the already-implemented service slice
// server/service/ai/memberimage (Create/Show/Statuses, service.go — the v11
// MemberAiImageService equivalent). This adapter only performs the v11
// controller-level duties: resolve the authenticated member identity
// (bearerAuth, 401 for a guest), shape-validate the request (unknown-key
// rejection, strict types, thread_id pattern, ids format, path id), then map
// the service's sentinel errors to the v11 machine codes.
//
// Every endpoint is bearerAuth (v11 route-level UserAuth middleware, routes.tsv
// 470-472). The identity is resolved before any request parsing, so a guest is
// rejected 401 without ever touching the store. The frontend envelope mirrors
// v11 ApiResponse:
//
//	success  {"status":"ok","data":…,"trace_id":"…"}          (200 / 202)
//	failure  {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Error mapping (v11 ErrorCode.php + errors.tsv):
//
//	unauthenticated        401  (guest / nil resolver)
//	validation_failed      422  (unknown key, wrong type, bad thread_id/ids, id list > 50)
//	not_found              404  (Show on a non-owned or missing id)
//	ai_member_image_disabled   403
//	ai_member_image_busy       429
//	ai_member_quota_exceeded   429
//	internal_error         500  (store/repository failure; never echoes the error text)
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration into initBizRouter (shared wiring stays with the
// integrator), the member-auth UserResolver concrete wiring, and the production
// Repository/GORM adapter plus the ConfigProvider injection into
// server/service/ai/memberimage.Service. The v11 createImage() additionally
// resolves-or-creates an AI-chat thread (AiThreadService::resolveOrCreateForImage,
// appendImageTurn, discardIfEmpty) before/after the image create — that is the
// aichat thread slice's surface, not memberimage.Service's, and is left to the
// integrator wiring the two slices together. InitRouter exposes the route group
// for mounting and tests.
package image

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	memberimage "github.com/flipped-aurora/gin-vue-admin/server/service/ai/memberimage"
	"github.com/gin-gonic/gin"
)

// Route paths (v11 app/api/route/route.php:242-244), relative to the caller's
// group prefix (normally /api).
const (
	CreatePath   = "ai/images"
	StatusesPath = "ai/images/statuses"
	ShowPath     = "ai/images/:id"
)

// Machine codes emitted by this adapter (the domain codes are referenced via
// the memberimage package's exported constants so the adapter and service share
// one source of truth).
const (
	codeValidationFailed = "validation_failed"
	codeUnauthenticated  = "unauthenticated"
	codeNotFound         = "not_found"
	codeInternalError    = "internal_error"
)

// maxBodyBytes bounds the JSON request body read by Create. The real payload is
// a prompt (≤ member_image_prompt_max runes, default 1000) plus an optional
// thread_id, so anything near this bound is already garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// threadIDPattern is the v11 thread_id shape: 1-64 chars of [A-Za-z0-9_-]
// (identical to memberimage's own unexported guard; the adapter re-checks it at
// the controller boundary exactly like v11 MemberAi::createImage does before
// touching the service).
var threadIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// statusesIDsPattern is the v11 imageStatuses() ids shape: one or more
// comma-separated positive integers of at most 19 digits each.
var statusesIDsPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}(,[1-9][0-9]{0,18})*$`)

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check) is wired by the integrator; member auth is a separate
// model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint32, ok bool)
}

// Service is the minimal slice of memberimage.Service this adapter needs. A
// concrete *memberimage.Service satisfies it; exposing only Create/Show/Statuses
// keeps the adapter structurally unable to reach the worker-side Refund mutation
// surface.
type Service interface {
	Create(ctx context.Context, userID int64, prompt string, threadID *string) (memberimage.Task, error)
	Show(ctx context.Context, userID, id int64) (memberimage.Task, error)
	Statuses(ctx context.Context, userID int64, ids []int64) ([]memberimage.Task, error)
}

// Api is the HTTP adapter for the three member image endpoints. It holds the
// service and the identity resolver; a nil resolver denies every request (401),
// and a nil service is a programming error (NewApi panics) because the endpoint
// is never usable without it.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401).
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("image: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the three endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware; this
// adapter performs the member resolution through its UserResolver, never by
// parsing the Authorization header itself. The static "ai/images/statuses" leaf
// is registered before the parameterized "ai/images/:id" for clarity (gin's
// radix tree already prioritizes the static segment, matching v11 where
// /api/ai/images/statuses must not be swallowed by /api/ai/images/:id).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST(CreatePath, api.Create)
	group.GET(StatusesPath, api.Statuses)
	group.GET(ShowPath, api.Show)
}

// taskView is the wire shape of one member image task, mirroring v11
// MemberAiImageService::rows()'s public view.
type taskView struct {
	ID        int64   `json:"id"`
	Status    string  `json:"status"`
	URL       *string `json:"url"`
	Error     *string `json:"error"`
	ThreadID  *string `json:"thread_id"`
	CreatedAt string  `json:"created_at"`
}

func taskViewFrom(t memberimage.Task) taskView {
	return taskView{
		ID:        t.ID,
		Status:    string(t.Status),
		URL:       t.URL,
		Error:     t.Error,
		ThreadID:  t.ThreadID,
		CreatedAt: t.CreatedAt,
	}
}

// Create handles POST /api/ai/images. It resolves the member (401 when a
// guest), binds and validates the body (only prompt/thread_id, prompt a string,
// thread_id null-or-string matching the v11 pattern), then delegates to the
// service and maps its sentinels. Success is 202 with the queued task view.
func (a *Api) Create(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	prompt, threadID, ok := a.bindCreateBody(c)
	if !ok {
		return
	}

	task, err := a.svc.Create(c.Request.Context(), userID, prompt, threadID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, http.StatusAccepted, taskViewFrom(task))
}

// bindCreateBody reads the JSON body once (bounded), rejects unknown keys and
// wrong types, then returns the prompt and the optional thread id. It mirrors
// v11 MemberAi::createImage(): array_diff_key against [prompt, thread_id],
// prompt must be a string, thread_id must be null or a string matching
// ^[A-Za-z0-9_-]{1,64}$. Prompt shape (empty/over-long/disallowed char) is the
// service's concern and surfaces as validation_failed 422.
func (a *Api) bindCreateBody(c *gin.Context) (prompt string, threadID *string, ok bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", nil, false
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", nil, false
	}
	for k := range raw {
		if k != "prompt" && k != "thread_id" {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
			return "", nil, false
		}
	}

	promptRaw, hasPrompt := raw["prompt"]
	if !hasPrompt || isJSONNull(promptRaw) {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", nil, false
	}
	if err := json.Unmarshal(promptRaw, &prompt); err != nil {
		// number, bool, object, array → not a string (v11 !is_string).
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", nil, false
	}

	if threadRaw, hasThread := raw["thread_id"]; hasThread {
		if isJSONNull(threadRaw) {
			threadID = nil
		} else {
			var s string
			if err := json.Unmarshal(threadRaw, &s); err != nil {
				a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
				return "", nil, false
			}
			if !threadIDPattern.MatchString(s) {
				a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
				return "", nil, false
			}
			threadID = &s
		}
	}

	return prompt, threadID, true
}

// Statuses handles GET /api/ai/images/statuses. It resolves the member, rejects
// any query key other than ids and a malformed ids value (422), delegates to
// the service and emits {"items":[…]}. The service preserves the request order
// (after de-duplication) and enforces the ≤50 id bound (422).
func (a *Api) Statuses(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	ids, ok := a.bindStatusesIDs(c)
	if !ok {
		return
	}

	tasks, err := a.svc.Statuses(c.Request.Context(), userID, ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]taskView, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, taskViewFrom(t))
	}
	a.writeOK(c, http.StatusOK, gin.H{"items": items})
}

// bindStatusesIDs validates the ids query parameter (v11 imageStatuses(): the
// only allowed key is ids, which must be a comma-separated list of positive
// integers) and returns the parsed int64 slice. A 19-digit id that overflows
// int64 is rejected 422 here (v11 intval clamps it and the look-up silently
// omits it — a defensive, unobservable-in-practice difference for real task
// ids).
func (a *Api) bindStatusesIDs(c *gin.Context) ([]int64, bool) {
	for k := range c.Request.URL.Query() {
		if k != "ids" {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
			return nil, false
		}
	}

	raw, present := c.GetQuery("ids")
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, false
	}
	if !statusesIDsPattern.MatchString(raw) {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return nil, false
	}

	parts := strings.Split(raw, ",")
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// Show handles GET /api/ai/images/{id}. It resolves the member, rejects any
// query key (422), parses the path id (a non-numeric or non-positive id does
// not address any row and maps to 404, mirroring v11 (int)$id → 0 → not_found),
// then delegates to the service and maps its sentinels.
func (a *Api) Show(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return
	}

	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		a.writeError(c, http.StatusNotFound, codeNotFound)
		return
	}

	task, err := a.svc.Show(c.Request.Context(), userID, id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, http.StatusOK, taskViewFrom(task))
}

// resolveUser resolves the member identity and enforces bearerAuth. It returns
// false after writing the 401 failure response for a guest (absent/invalid/
// expired token or a pending/banned member) or a nil resolver (default deny).
func (a *Api) resolveUser(c *gin.Context) (int64, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return 0, false
	}
	userID, ok := a.users.ResolveUser(c)
	if !ok || userID == 0 {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return 0, false
	}
	return int64(userID), true
}

// writeServiceError maps the memberimage sentinel errors to v11 machine codes
// and HTTP statuses. Any other error falls back to a generic internal_error —
// the underlying error text is never echoed, so no internal detail can leak.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch memberimage.Code(err) {
	case memberimage.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, memberimage.CodeValidationFailed)
	case memberimage.CodeNotFound:
		a.writeError(c, http.StatusNotFound, memberimage.CodeNotFound)
	case memberimage.CodeDisabled:
		a.writeError(c, http.StatusForbidden, memberimage.CodeDisabled)
	case memberimage.CodeBusy:
		a.writeError(c, http.StatusTooManyRequests, memberimage.CodeBusy)
	case memberimage.CodeQuotaExceeded:
		a.writeError(c, http.StatusTooManyRequests, memberimage.CodeQuotaExceeded)
	default:
		a.writeError(c, http.StatusInternalServerError, codeInternalError)
	}
}

// isJSONNull reports whether raw is the JSON literal null.
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// traceIDRe matches a valid trace id: exactly 32 lowercase hex chars (v11
// TraceId::PATTERN).
var traceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated (v11 TraceId::resolve).
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDRe.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *Api) writeOK(c *gin.Context, httpStatus int, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(httpStatus, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "not_found":
		return "请求的资源不存在"
	case "ai_member_image_disabled":
		return "会员 AI 绘图未开启"
	case "ai_member_image_busy":
		return "进行中的绘图任务太多，请等当前任务完成后再试"
	case "ai_member_quota_exceeded":
		return "今日 AI 用量已用完，请明天再试"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
