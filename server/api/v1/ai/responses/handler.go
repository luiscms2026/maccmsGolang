// Package responses is the HTTP adapter for the D14 AI find-movie streaming
// slice (v11 `app/api/controller/AiResponses.php`, issue #1178/#1181,
// reference/raw/trace.tsv V23783/V23860/V23936). It wires the already-delivered
// service slices to gin:
//
//	POST /api/ai/responses                                  — SSE event stream
//	POST /api/ai/responses/client-tool-results              — SSE resume stream
//	POST /api/ai/responses/{response_id}/feedback           — JSON
//
// The adapter only performs the v11 controller-level duties: switch the
// endpoint on/off (`ai_search.enabled` && `ai_search.responses_enabled`),
// read/shape-validate the body, resolve the optional member identity
// (Bearer = member, otherwise guest by X-Client-Id), run the shared
// AiChatGate (the same gate as POST /api/ai/chat), map the service's machine
// codes 1:1 to the v11 error envelope, stream the SSE frames (event/data with
// a per-frame monotonic sequence_number, X-Accel-Buffering:no, Content-Language
// from the site language set), and detect client disconnect so the service can
// roll back (refund member credit, release a consumed client action, discard a
// freshly created empty session).
//
// Error mapping (the gate already carries status + code + Retry-After, the
// service returns sentinel *responses.Error / thread errors): not_found→404
// (disabled, or a thread/action/response that is not the caller's own —
// deliberately indistinguishable from a missing one), validation_failed→422,
// ai_thread_message_limit→409, ai_member_quota_exceeded→429,
// ai_client_action_consumed→409, ai_client_snapshot_invalid→422,
// ai_feedback_limit→429, plus the gate codes (too_many_requests→429 +
// Retry-After, unauthenticated→401, ai_chat_captcha_required→403,
// ai_chat_daily_exceeded→503, ai_chat_circuit_open→503). A response.failed
// mid-stream is NOT an HTTP error: it is an SSE frame carrying
// {code, retryable}.
//
// Secret handling: the AI API key lives in the ai_search config scope and is
// read only by the service's Driver, which places it solely in the
// Authorization header of the upstream call. This adapter never reads it, never
// logs it and never serializes it.
//
// Out of scope (recorded, not wired — component ≠ whole site): the production
// adapters for the ai_search config scope, the member-token resolver, the
// verify-challenge (captcha) checker, the site language set, and the GORM/
// Valkey persistence adapters are injected by the integrator; this file does
// not register routes into the global router (shared wiring stays with the
// integrator). InitResponsesRouter exposes the route group for mounting and
// tests. The caller owns the /api group prefix and must add no authentication
// middleware upstream (公开组).
package responses

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	svcchat "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/chat"
	svcresponses "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/responses"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:231-233).
const (
	// ResponsesPath is the public streaming endpoint.
	ResponsesPath = "/api/ai/responses"
	// ClientToolResultsPath is the client-action resume endpoint.
	ClientToolResultsPath = "/api/ai/responses/client-tool-results"
	// FeedbackPath is the per-response feedback endpoint (the trailing `:id`
	// is the response_id, `resp_[0-9a-f]{24}`).
	FeedbackPath = "/api/ai/responses/:id/feedback"
)

// maxBodyBytes bounds the JSON request body. The real payload is a question,
// an optional movie-context object and a small tool list, so anything near
// this bound is garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// defaultSiteLangSet is the factory default site language set used for the
// Content-Language response header (v11 config/lang.php `default_lang` /
// Lang::getLangSet() with no URL language prefix on the public API).
const defaultSiteLangSet = "zh-Hans"

// UserResolver resolves the optional member identity from the request,
// mirroring v11 UserAuthService::resolveRequestUser (Bearer = member, absent/
// invalid/expired token or a pending/banned member = guest). ok reports a valid
// member session; userID is the member id (0 when ok is false). A nil resolver
// treats every caller as a guest, matching the public optional-login contract.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint32, ok bool)
}

// SiteLangProvider resolves the site language set for the Content-Language
// response header (v11 Lang::getLangSet(), default zh-Hans). A nil provider,
// or one that returns an empty/whitespace set, falls back to
// defaultSiteLangSet.
type SiteLangProvider interface {
	LangSet(c *gin.Context) string
}

// Api is the HTTP adapter for the three /api/ai/responses endpoints. It holds
// the shared chat gate plus the streaming responses service and the
// per-request member resolver and site language provider; a missing gate or
// service fails closed (500) instead of guessing.
type Api struct {
	gate     *svcchat.Gate
	service  *svcresponses.Service
	users    UserResolver
	siteLang SiteLangProvider
}

// NewApi builds the adapter. gate and service are required (a nil one makes the
// handler fail closed with 500 internal_error); users may be nil to treat every
// caller as a guest; siteLang may be nil to fall back to the zh-Hans default.
func NewApi(gate *svcchat.Gate, service *svcresponses.Service, users UserResolver, siteLang SiteLangProvider) *Api {
	return &Api{gate: gate, service: service, users: users, siteLang: siteLang}
}

// InitResponsesRouter mounts the three endpoints onto the given router group.
// The caller owns the group prefix (normally /api) and must add no
// authentication middleware upstream — the endpoints are public with optional
// login (v11 AiResponses.php carries no UserAuth middleware; membership only
// changes the gate's require_login / anonymous-window branches and the
// member-quota charge). Route registration into the global router is the
// integrator's job.
func InitResponsesRouter(group *gin.RouterGroup, api *Api) {
	group.POST("ai/responses", api.Create)
	group.POST("ai/responses/client-tool-results", api.ClientToolResults)
	group.POST("ai/responses/:id/feedback", api.Feedback)
}

// Create handles POST /api/ai/responses: switch the endpoint on (404), bind and
// shape-validate the body (422), resolve the owner (422 for a malformed
// X-Client-Id), run the gate, prepare the turn (404/409/429 as a plain error
// envelope — they happen before the stream starts, v11 prepare()), then stream
// the SSE frames. A failure after the stream starts is emitted as
// response.failed, never as an HTTP error.
func (a *Api) Create(c *gin.Context) {
	if a.service == nil || a.gate == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.service.Enabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	body, ok := a.readBody(c)
	if !ok {
		return
	}
	req, err := svcresponses.ParseRequest(body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	owner, ok := a.resolveOwner(c)
	if !ok {
		return
	}

	if err := a.gate.AssertAllowed(c.Request.Context(), req.Input, c.RemoteIP(), owner.IsMember(), c.GetHeader("X-Verify-Token")); err != nil {
		a.writeGateError(c, err)
		return
	}

	turn, err := a.service.Prepare(c.Request.Context(), owner, req)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.stream(c, turn)
}

// ClientToolResults handles POST /api/ai/responses/client-tool-results: switch
// the endpoint on (404), require a non-empty string `action` (422, v11 runs the
// gate with mb_substr(action, 0, 40) as the "question"), resolve the owner, run
// the gate, then prepare the resume turn (validation/not_found/409 as a plain
// error envelope) and stream the continuation frames.
func (a *Api) ClientToolResults(c *gin.Context) {
	if a.service == nil || a.gate == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.service.Enabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	body, ok := a.readBody(c)
	if !ok {
		return
	}
	action, ok := actionFromBody(body)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	owner, ok := a.resolveOwner(c)
	if !ok {
		return
	}

	if err := a.gate.AssertAllowed(c.Request.Context(), truncateRunes(action, 40), c.RemoteIP(), owner.IsMember(), c.GetHeader("X-Verify-Token")); err != nil {
		a.writeGateError(c, err)
		return
	}

	turn, err := a.service.ClientToolResults(c.Request.Context(), owner, body)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.stream(c, turn)
}

// Feedback handles POST /api/ai/responses/{response_id}/feedback: switch the
// endpoint on (404), resolve the owner (422 for a malformed X-Client-Id), then
// submit (validation_failed→422, not_found→404, ai_feedback_limit→429) and
// return the v11 success envelope. Unlike create/client-tool-results there is
// no gate and no Content-Language (v11 AiResponses::feedback()).
func (a *Api) Feedback(c *gin.Context) {
	if a.service == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !a.service.Enabled() {
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	body, ok := a.readBody(c)
	if !ok {
		return
	}
	owner, ok := a.resolveOwner(c)
	if !ok {
		return
	}

	row, err := a.service.Feedback(c.Request.Context(), owner, c.Param("id"), body)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeFeedbackOK(c, row)
}

// resolveOwner builds the ThreadOwner for the request (v11
// AiThreadOwner::fromRequest): a valid member session wins; otherwise the
// caller is a guest identified by X-Client-Id — an absent/empty header is an
// anonymous guest, a non-empty header that does not match the client-id shape
// is 422 validation_failed.
func (a *Api) resolveOwner(c *gin.Context) (svcresponses.ThreadOwner, bool) {
	if a.users != nil {
		if uid, ok := a.users.ResolveUser(c); ok && uid != 0 {
			return svcresponses.ThreadOwner{UserID: int64(uid)}, true
		}
	}
	clientID := c.GetHeader("X-Client-Id")
	if clientID != "" && !svcresponses.ValidClientID(clientID) {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcresponses.ThreadOwner{}, false
	}
	return svcresponses.ThreadOwner{ClientID: clientID}, true
}

// readBody reads and size-bounds the JSON request body (v11 the controller
// reads the raw post body). An over-large or unreadable body is 422
// validation_failed.
func (a *Api) readBody(c *gin.Context) ([]byte, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return nil, false
	}
	return data, true
}

// stream writes the SSE response headers, then hands the turn to the service's
// Run with a FrameWriter over a disconnect-aware sink (v11 AiResponses::stream
// + AiResponseEventWriter). The 200 status and headers are committed before the
// first frame, every frame is flushed immediately (real-time, not a single
// blob), and a cancelled request context (client disconnect) surfaces as
// ErrClientDisconnected so the service rolls back silently without emitting
// response.failed to a dead connection.
func (a *Api) stream(c *gin.Context, turn *svcresponses.ResponseTurn) {
	tid := traceID(c)
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Header("X-Trace-Id", tid)
	c.Header("Content-Language", a.siteLangSet(c))
	c.Status(http.StatusOK)

	sink := &streamSink{w: c.Writer, ctx: c.Request.Context()}
	a.service.Run(c.Request.Context(), turn, svcresponses.NewFrameWriter(sink, nil))
	_ = sink.flush()
}

// streamSink adapts the gin response writer for the FrameWriter: it fails the
// next write with ErrClientDisconnected once the request context is cancelled
// (the client disconnected), and flushes after each successful write so frames
// reach the client immediately.
type streamSink struct {
	w   http.ResponseWriter
	ctx context.Context
}

func (s *streamSink) Write(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, svcresponses.ErrClientDisconnected
	}
	n, err := s.w.Write(p)
	if err == nil {
		if f, ok := s.w.(http.Flusher); ok {
			f.Flush()
		}
	}
	return n, err
}

func (s *streamSink) flush() error {
	if s.ctx.Err() != nil {
		return svcresponses.ErrClientDisconnected
	}
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

// actionFromBody extracts the `action` field for the client-tool-results gate
// (v11: action must be a non-empty string, checked before the gate runs). The
// full body shape (response_id/action_id/ok/…) is validated later by the
// service; this handler only needs the action for the gate's length check.
func actionFromBody(body []byte) (string, bool) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", false
	}
	action, ok := raw["action"].(string)
	if !ok || action == "" {
		return "", false
	}
	return action, true
}

// writeGateError maps a chat gate failure to the v11 machine code, HTTP status
// and (for the rate limit) the Retry-After header. The status/code/RetryAfter
// are already carried by the *svcchat.Error; a non-chat error is a programming
// error and fails closed with 500.
func (a *Api) writeGateError(c *gin.Context, err error) {
	status := svcchat.Status(err)
	code := svcchat.Code(err)
	if status == 0 || code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if retry := svcchat.RetryAfter(err); retry > 0 {
		c.Header("Retry-After", strconv.Itoa(retry))
	}
	a.writeError(c, status, code)
}

// writeServiceError maps a responses/thread service failure to the v11 machine
// code and HTTP status. The code is already carried by the sentinel error; a
// non-coded error is a programming error and fails closed with 500.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := svcresponses.Code(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeError(c, serviceStatus(code), code)
}

// serviceStatus maps a responses/thread machine code to its HTTP status
// (v11 ErrorCode::httpStatus).
func serviceStatus(code string) int {
	switch code {
	case svcresponses.CodeNotFound:
		return http.StatusNotFound
	case svcresponses.CodeValidationFailed, svcresponses.CodeClientSnapshotInvalid:
		return http.StatusUnprocessableEntity
	case svcresponses.CodeThreadMessageLimit, svcresponses.CodeClientActionConsumed:
		return http.StatusConflict
	case svcresponses.CodeMemberQuotaExceeded, svcresponses.CodeFeedbackLimit:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// siteLangSet resolves the Content-Language value: the injected site language
// set (v11 Lang::getLangSet()), or the factory default zh-Hans when the
// provider is nil or returns empty.
func (a *Api) siteLangSet(c *gin.Context) string {
	if a.siteLang != nil {
		if v := strings.TrimSpace(a.siteLang.LangSet(c)); v != "" {
			return v
		}
	}
	return defaultSiteLangSet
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

// feedbackView is the wire shape of the feedback row (v11
// AiResponseFeedbackService::present): id/response_id/kind/rating/reason/
// detail/created_at/updated_at. thread_id/user_id/client_id are deliberately
// not exposed.
type feedbackView struct {
	ID         int64          `json:"id"`
	ResponseID string         `json:"response_id"`
	Kind       string         `json:"kind"`
	Rating     *string        `json:"rating"`
	Reason     string         `json:"reason"`
	Detail     map[string]any `json:"detail"`
	CreatedAt  string         `json:"created_at"`
	UpdatedAt  string         `json:"updated_at"`
}

// feedbackViewFromRow projects a service FeedbackRow onto the wire view.
// rating is null when empty (v11 present()); detail is the already-normalized
// map (empty object, never null).
func feedbackViewFromRow(row *svcresponses.FeedbackRow) feedbackView {
	var rating *string
	if row.Rating != "" {
		r := row.Rating
		rating = &r
	}
	return feedbackView{
		ID:         row.ID,
		ResponseID: row.ResponseID,
		Kind:       row.Kind,
		Rating:     rating,
		Reason:     row.Reason,
		Detail:     row.Detail,
		CreatedAt:  row.CreatedAt,
		UpdatedAt:  row.UpdatedAt,
	}
}

// writeFeedbackOK emits the v11 front-end success envelope for the feedback
// submit (v11 ApiResponse::ok, no Content-Language).
func (a *Api) writeFeedbackOK(c *gin.Context, row *svcresponses.FeedbackRow) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     feedbackViewFromRow(row),
		"trace_id": tid,
	})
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
	case "ai_chat_captcha_required":
		return "请先完成验证码验证后再继续提问"
	case "ai_chat_daily_exceeded":
		return "今日 AI 调用预算已用完，请明日再试"
	case "ai_chat_circuit_open":
		return "AI 服务暂时不可用，请稍后再试"
	case "ai_thread_message_limit":
		return "本会话的消息已达上限，请新建会话"
	case "ai_member_quota_exceeded":
		return "今日 AI 用量已用完，请明天再试"
	case "ai_client_action_consumed":
		return "该播放动作已处理过"
	case "ai_client_snapshot_invalid":
		return "播放状态与站内数据不符，请刷新后重试"
	case "ai_feedback_limit":
		return "对这条回答的报错次数已达上限"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}

// truncateRunes truncates s to at most n UTF-8 runes (mb_substr(s, 0, n)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

var _ io.Writer = (*streamSink)(nil)
