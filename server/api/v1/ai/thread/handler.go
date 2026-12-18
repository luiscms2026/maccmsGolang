// Package thread is the HTTP adapter for the D14 AI find-movie session thread
// slice (v11 `app/api/controller/AiThreads.php`, issue #1178,
// reference/raw/trace.tsv V24030/V24068/V24090/V24108). It wires the already
// delivered service slice server/service/aichat/thread (AiThreadService's
// list / show / archive / delete, S1402) to gin:
//
//	GET    /api/ai/threads              — recent threads (capped at 20)
//	GET    /api/ai/threads/{id}         — thread detail + messages
//	POST   /api/ai/threads/{id}/archive — archive the owned thread
//	DELETE /api/ai/threads/{id}         — physical delete (thread + messages)
//
// The adapter only performs the v11 controller-level duties: switch the
// endpoints on/off (ai_search.enabled && ai_search.responses_enabled, otherwise
// 404 not_found), shape-validate the `?archived=` query (422 for an unknown
// query key or a value other than 0/1), resolve the owner (Bearer = member,
// otherwise guest by X-Client-Id — a non-empty malformed X-Client-Id is 422,
// an absent one is an anonymous guest that owns nothing), call the service, and
// map its sentinel errors 1:1 to the v11 envelope (not_found→404, everything
// else fails closed 500).
//
// Ownership (issue #1178): a thread that is not the caller's own is 404
// not_found, indistinguishable from a missing one (v11
// AiThreadService::findOwned). Deletion is a physical delete of the thread and
// all of its messages in one transaction (no soft-delete). This adapter never
// reads or serializes any secret; the response bodies carry only thread/message
// views, never user_id/client_id.
//
// Out of scope (recorded, not wired — component ≠ whole site): the production
// ai_thread / ai_thread_message GORM adapter, the member-token resolver, and the
// ai_search config scope / responses switch are injected by the integrator;
// this file does not register routes into the global router (shared wiring
// stays with the integrator). InitThreadRouter exposes the route group for
// mounting and tests. The caller owns the /api group prefix and must add no
// authentication middleware upstream (公开组).
package thread

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"

	svcthread "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/thread"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php, AiThreads controller).
const (
	// ThreadsPath is the list endpoint (GET).
	ThreadsPath = "/api/ai/threads"
	// ThreadPath is the single-thread endpoint (GET/DELETE); the trailing
	// `:id` is the outward thread uid (`thr_…`).
	ThreadPath = "/api/ai/threads/:id"
	// ThreadArchivePath is the archive endpoint (POST).
	ThreadArchivePath = "/api/ai/threads/:id/archive"
)

// UserResolver resolves the optional member identity from the request,
// mirroring v11 UserAuthService::resolveRequestUser (Bearer = member, absent/
// invalid/expired token or a pending/banned member = guest). ok reports a valid
// member session; userID is the member id (0 when ok is false). A nil resolver
// treats every caller as a guest, matching the public optional-login contract.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint32, ok bool)
}

// Switch reports whether the AI thread endpoints are switched on (v11
// AiThreads::assertEnabled(): ai_search.enabled && ai_search.responses_enabled).
// The integrator wires the already-delivered responses service, whose Enabled()
// method satisfies this interface; a nil switch reports disabled (the endpoints
// are off), matching the feature-switch default.
type Switch interface {
	Enabled() bool
}

// Api is the HTTP adapter for the four /api/ai/threads endpoints. It holds the
// prebuilt thread service plus the per-request member resolver and the
// responses feature switch; a missing service fails closed (500) instead of
// guessing.
type Api struct {
	service *svcthread.Service
	enabled Switch
	users   UserResolver
}

// NewApi builds the adapter. service is required (a nil one makes every handler
// fail closed with 500 internal_error); enabled may be nil to report the
// endpoints disabled (404 not_found); users may be nil to treat every caller as
// a guest.
func NewApi(service *svcthread.Service, enabled Switch, users UserResolver) *Api {
	return &Api{service: service, enabled: enabled, users: users}
}

// InitThreadRouter mounts the four thread endpoints onto the given router
// group. The caller owns the group prefix (normally /api) and must add no
// authentication middleware upstream — the endpoints are public with optional
// login (v11 AiThreads.php carries no UserAuth middleware; membership only
// changes the ownership scope). Route registration into the global router is
// the integrator's job.
func InitThreadRouter(group *gin.RouterGroup, api *Api) {
	group.GET("ai/threads", api.List)
	group.GET("ai/threads/:id", api.Show)
	group.POST("ai/threads/:id/archive", api.Archive)
	group.DELETE("ai/threads/:id", api.Delete)
}

// isEnabled reports the v11 assertEnabled() gate: disabled → 404 not_found.
func (a *Api) isEnabled() bool {
	return a.enabled != nil && a.enabled.Enabled()
}

// List handles GET /api/ai/threads: switch on (404), validate the `?archived=`
// query (422), resolve the owner (422 for a malformed X-Client-Id), then return
// the owner's recent threads (capped at 20, most-recently-active first).
func (a *Api) List(c *gin.Context) {
	if a.service == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.isEnabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}
	archived, ok := a.bindArchived(c)
	if !ok {
		return
	}
	owner, ok := a.resolveOwner(c)
	if !ok {
		return
	}

	items, err := a.service.List(c.Request.Context(), owner, archived)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeList(c, items)
}

// Show handles GET /api/ai/threads/{id}: switch on (404), resolve the owner
// (422), then return the owned thread plus its messages (404 when the thread is
// not the caller's own — or does not exist — or the uid is malformed).
func (a *Api) Show(c *gin.Context) {
	if a.service == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.isEnabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}
	owner, ok := a.resolveOwner(c)
	if !ok {
		return
	}

	detail, err := a.service.Show(c.Request.Context(), owner, c.Param("id"))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeShow(c, detail)
}

// Archive handles POST /api/ai/threads/{id}/archive: switch on (404), resolve
// the owner (422), mark the owned thread archived (404 when not owned), then
// return 204 No Content (v11 ApiResponse::noContent — no body, X-Trace-Id
// header only).
func (a *Api) Archive(c *gin.Context) {
	if a.service == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.isEnabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}
	owner, ok := a.resolveOwner(c)
	if !ok {
		return
	}

	if err := a.service.Archive(c.Request.Context(), owner, c.Param("id")); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeNoContent(c)
}

// Delete handles DELETE /api/ai/threads/{id}: switch on (404), resolve the
// owner (422), physically delete the owned thread and all of its messages in
// one transaction (404 when not owned), then return 204 No Content.
func (a *Api) Delete(c *gin.Context) {
	if a.service == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.isEnabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}
	owner, ok := a.resolveOwner(c)
	if !ok {
		return
	}

	if err := a.service.Delete(c.Request.Context(), owner, c.Param("id")); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeNoContent(c)
}

// resolveOwner builds the ThreadOwner for the request (v11
// AiThreadOwner::fromRequest): a valid member session wins; otherwise the
// caller is a guest identified by X-Client-Id — an absent/empty header is an
// anonymous guest (owns nothing), a non-empty header that does not match the
// client-id shape is 422 validation_failed.
func (a *Api) resolveOwner(c *gin.Context) (svcthread.ThreadOwner, bool) {
	if a.users != nil {
		if uid, ok := a.users.ResolveUser(c); ok && uid != 0 {
			return svcthread.Member(int64(uid)), true
		}
	}
	owner, err := svcthread.GuestFromClientID(c.GetHeader("X-Client-Id"))
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcthread.ThreadOwner{}, false
	}
	return owner, true
}

// bindArchived validates the GET /api/ai/threads query string (v11
// AiThreads::index): the only allowed key is `archived`, whose value must be
// exactly "0" or "1" (`in_array(..., ['0','1'], true)`); an absent key defaults
// to "0" (active). Any other key, a non-"0"/"1" value, or a duplicated key is
// 422 validation_failed.
func (a *Api) bindArchived(c *gin.Context) (archived, ok bool) {
	q := c.Request.URL.Query()
	for k := range q {
		if k != "archived" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return false, false
		}
	}
	vals, present := q["archived"]
	if !present {
		return false, true
	}
	if len(vals) != 1 || (vals[0] != "0" && vals[0] != "1") {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return false, false
	}
	return vals[0] == "1", true
}

// threadView is the wire shape of the v11 thread present() view: the id is the
// outward uid, status is folded into archived, and user_id/client_id are hidden.
type threadView struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	SearchMode     string `json:"search_mode"`
	Archived       bool   `json:"archived"`
	MessageCount   int    `json:"message_count"`
	LastResponseID string `json:"last_response_id"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// messageView is the wire shape of the v11 show() message mapping. payload is
// best-effort decoded JSON (null for NULL/invalid), the #1179 images refresh is
// a cross-service concern left to the integrator.
type messageView struct {
	ID         int64  `json:"id"`
	ResponseID string `json:"response_id"`
	Role       string `json:"role"`
	Content    string `json:"content"`
	Payload    any    `json:"payload"`
	CreatedAt  string `json:"created_at"`
}

// threadDetailView is the wire shape of show(): the thread view plus its
// messages ordered id ascending.
type threadDetailView struct {
	threadView
	Messages []messageView `json:"messages"`
}

func threadViewFrom(v svcthread.ThreadView) threadView {
	return threadView{
		ID:             v.ID,
		Title:          v.Title,
		SearchMode:     v.SearchMode,
		Archived:       v.Archived,
		MessageCount:   v.MessageCount,
		LastResponseID: v.LastResponseID,
		CreatedAt:      v.CreatedAt,
		UpdatedAt:      v.UpdatedAt,
	}
}

func threadViewsFrom(rows []svcthread.ThreadView) []threadView {
	out := make([]threadView, 0, len(rows))
	for _, r := range rows {
		out = append(out, threadViewFrom(r))
	}
	return out
}

func messageViewFrom(m svcthread.MessageView) messageView {
	return messageView{
		ID:         m.ID,
		ResponseID: m.ResponseID,
		Role:       m.Role,
		Content:    m.Content,
		Payload:    m.Payload,
		CreatedAt:  m.CreatedAt,
	}
}

func messageViewsFrom(rows []svcthread.MessageView) []messageView {
	out := make([]messageView, 0, len(rows))
	for _, m := range rows {
		out = append(out, messageViewFrom(m))
	}
	return out
}

func threadDetailFrom(d svcthread.ThreadDetail) threadDetailView {
	return threadDetailView{
		threadView: threadViewFrom(d.ThreadView),
		Messages:   messageViewsFrom(d.Messages),
	}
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

// writeList emits the v11 front-end success envelope for the list
// {"status":"ok","data":{"items":[…]},…} with the X-Trace-Id header.
func (a *Api) writeList(c *gin.Context, items []svcthread.ThreadView) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status": "ok",
		"data": gin.H{
			"items": threadViewsFrom(items),
		},
		"trace_id": tid,
	})
}

// writeShow emits the v11 front-end success envelope for the detail
// {"status":"ok","data":{…thread view + messages},…} with the X-Trace-Id
// header.
func (a *Api) writeShow(c *gin.Context, detail svcthread.ThreadDetail) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     threadDetailFrom(detail),
		"trace_id": tid,
	})
}

// writeNoContent emits the v11 204 No Content response (v11
// ApiResponse::noContent): no body, X-Trace-Id header only.
func (a *Api) writeNoContent(c *gin.Context) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.Status(http.StatusNoContent)
}

// writeServiceError maps a thread service failure to the v11 machine code and
// HTTP status. The code is already carried by the sentinel error; a non-coded
// error is a programming error and fails closed with 500.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := svcthread.Code(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeError(c, serviceStatus(code), code)
}

// serviceStatus maps a thread machine code to its HTTP status (v11
// ErrorCode::httpStatus).
func serviceStatus(code string) int {
	switch code {
	case svcthread.ErrNotFound.Code:
		return http.StatusNotFound
	case svcthread.ErrValidation.Code:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// writeError emits the v11 front-end failure envelope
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

// messageFor returns the zh-Hans message for a machine code, matching v11
// app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "forbidden":
		return "没有权限执行此操作"
	case "not_found":
		return "请求的资源不存在"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
