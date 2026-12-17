// Package chatroom is the HTTP adapter for the D11 public chatroom endpoints
// (v11 app/api/controller/Chatroom.php, app/common/service/social/
// ChatroomService.php, reference/raw/trace.tsv V33494/V33577):
//
//	GET  /api/chatroom/messages — the `after_id` incremental fallback pull
//	POST /api/chatroom/messages — send a message (no pre-submit review,
//	                              status=1, Valkey mute gate, SSE publish)
//
// It maps the already-implemented service/social/chatroom slice
// (Service.Send / Service.Pull) to gin and emits the v11 front-end envelope
// {"status":"ok","data":…,"trace_id":"…"} (docs/contracts/conventions.md §2),
// not the GVA admin code/data/msg envelope. The adapter only performs the v11
// controller-level duties:
//
//   - parse `?vod_id=&after_id=&limit=` for GET (strict integers, the v11
//     ChatroomPullValidate rules, unknown-query-key rejection),
//   - bind the POST body to exactly {vod_id, content, name} (the v11
//     ChatroomSendValidate rules, unknown-body-key rejection),
//   - resolve the authenticated member from the `Authorization: Bearer` token
//     (nil = guest; the mute gate only applies to members),
//   - resolve the `chatroom` config scope per request (enabled, login,
//     history/mute bounds),
//   - hand everything to Service.Send/Pull and map the service's machine codes
//     1:1: chatroom_disabled→403, unauthenticated→401, chatroom_muted→403,
//     validation_failed→422, not_found→404, and any dependency failure (config
//     read, token resolution, or the Valkey mute authority / repository inside
//     the service) to 503 dependency_unavailable.
//
// The room dimension is the vod: a successful send publishes a
// chat.message_created event to room:vod:<vod_id> via the injected Broadcaster.
// A publish failure is swallowed by the service (logged, never rolled back,
// never a 503) — the HTTP response is still 200 with the persisted message
// (v11 SocialBroadcaster::publish() eats the exception the same way, issue
// #757).
//
// Out of scope here (recorded, not wired — component ≠ whole site): the send
// rate limit (SocialRateLimiter domain chatroom_send, fail-closed 429), the
// read rate limit (chatroom_read, default off), the word filter / black-keyword
// gate (shared WordFilterService → word_filter_rejected 422), the report
// endpoint (POST /api/chatroom/messages/{id}/report — the Go report service is
// not yet implemented), the `chat` dynamic record written after a member send
// (DynamicService), and the socialws plugin gate that the production
// Broadcaster applies before actually publishing. Those shared components wrap
// this slice in the HTTP adapter and map their own machine codes; the service's
// already-implemented Send/Pull codes are the only ones this adapter maps.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests. The caller owns the /api group prefix and must add no
// authentication middleware — both endpoints are public (v11 Chatroom.php
// carries no UserAuth middleware; the member identity is resolved per request
// so the mute gate can run, and a guest is only rejected by the service when
// config.chatroom.login=true).
package chatroom

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	svcchatroom "github.com/flipped-aurora/gin-vue-admin/server/service/social/chatroom"
	"github.com/gin-gonic/gin"
)

// MessagesPath is the public chatroom messages endpoint (v11 route.php:402-403).
const MessagesPath = "/api/chatroom/messages"

// maxBodyBytes bounds the JSON request body read by Send. The real payload is
// three small fields (vod_id int, content ≤500 runes, name ≤30 runes), so
// anything near this bound is already garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// ConfigProvider resolves the `chatroom` config scope per request (v11
// ConfigService::get('chatroom')). A non-nil error is a dependency failure
// mapped to 503 dependency_unavailable.
type ConfigProvider interface {
	Config(ctx context.Context) (svcchatroom.Config, error)
}

// UserResolver resolves the authenticated member from the Bearer token (v11
// UserAuthService::findUserByToken). A nil *Viewer means guest (absent, invalid
// or expired token, or a pending/banned member); only a store failure returns a
// non-nil error (mapped to 503 dependency_unavailable).
type UserResolver interface {
	Resolve(ctx context.Context, token string) (*svcchatroom.Viewer, error)
}

// Api is the HTTP adapter for the two public chatroom endpoints. It holds the
// chatroom service's dependencies (repository, mute-authority cache, SSE
// broadcaster, logger) plus the two per-request dependencies; a missing
// dependency fails closed (503) instead of guessing.
type Api struct {
	repo      svcchatroom.Repository
	cache     svcchatroom.Cache
	broadcast svcchatroom.Broadcaster
	log       svcchatroom.Logger
	config    ConfigProvider
	users     UserResolver
}

// NewApi builds the adapter. repo/cache/broadcast/log feed a fresh,
// request-scoped chatroom.Service on every request (the service carries a
// per-request config closure, so it must never be shared across requests); a
// nil repo/cache/broadcast/log is handled by the service's documented no-op /
// fail-closed fallbacks. config and users feed the per-request config read and
// member resolution; a nil config or users is fail-closed at request time (503),
// never a placeholder success.
func NewApi(repo svcchatroom.Repository, cache svcchatroom.Cache, broadcast svcchatroom.Broadcaster, log svcchatroom.Logger, config ConfigProvider, users UserResolver) *Api {
	return &Api{repo: repo, cache: cache, broadcast: broadcast, log: log, config: config, users: users}
}

// InitRouter mounts both endpoints onto the given router group. The caller owns
// the /api group prefix and must add no authentication middleware upstream
// (公开组).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("chatroom/messages", api.Pull)
	group.POST("chatroom/messages", api.Send)
}

// service builds a fresh request-scoped chatroom.Service bound to cfg. The
// service's config closure must be per request, so it is rebuilt here rather
// than shared across concurrent requests.
func (a *Api) service(cfg svcchatroom.Config) *svcchatroom.Service {
	return svcchatroom.New(a.repo, a.cache, a.broadcast, a.log, func() svcchatroom.Config { return cfg })
}

// Pull handles GET /api/chatroom/messages. It shape-validates the query (v11
// ChatroomPullValidate + unknown-key rejection), resolves the chatroom config,
// then delegates to Service.Pull and maps its machine codes.
func (a *Api) Pull(c *gin.Context) {
	if !a.rejectUnknownQueryKeys(c, "vod_id", "after_id", "limit") {
		return
	}
	vodID, ok := a.intQuery(c, "vod_id", true, 1)
	if !ok {
		return
	}
	afterID, ok := a.intQuery(c, "after_id", false, 0)
	if !ok {
		return
	}
	limit, ok := a.intQuery(c, "limit", false, 1)
	if !ok {
		return
	}

	cfg, ok := a.resolveConfig(c)
	if !ok {
		return
	}

	rows, err := a.service(cfg).Pull(c.Request.Context(), vodID, afterID, int(limit))
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]messageView, 0, len(rows))
	for i := range rows {
		items = append(items, messageViewFrom(rows[i]))
	}
	a.writeOK(c, items)
}

// Send handles POST /api/chatroom/messages. It shape-validates the body (v11
// ChatroomSendValidate + unknown-key rejection), resolves the member (nil =
// guest), resolves the chatroom config, then delegates to Service.Send and maps
// its machine codes. The order mirrors v11 Chatroom::store: validate → resolve
// user → service.send (which reads config first internally).
func (a *Api) Send(c *gin.Context) {
	req, ok := a.bindSendPayload(c)
	if !ok {
		return
	}

	viewer, ok := a.resolveViewer(c)
	if !ok {
		return
	}

	cfg, ok := a.resolveConfig(c)
	if !ok {
		return
	}

	dto, err := a.service(cfg).Send(c.Request.Context(), viewer, c.ClientIP(), req)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, messageViewFrom(*dto))
}

// messageView is the wire shape of one chat_message (v11 ChatroomService::
// formatPublic): id, vod_id, user_id, user_name, content, created_at — no
// ip/status/report. The snake_case JSON tags match v11 exactly (the service's
// MessageDTO deliberately carries no tags and stays transport-agnostic).
type messageView struct {
	ID        int64  `json:"id"`
	VodID     int64  `json:"vod_id"`
	UserID    int64  `json:"user_id"`
	UserName  string `json:"user_name"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

func messageViewFrom(d svcchatroom.MessageDTO) messageView {
	return messageView{
		ID:        d.ID,
		VodID:     d.VodID,
		UserID:    d.UserID,
		UserName:  d.UserName,
		Content:   d.Content,
		CreatedAt: d.CreatedAt,
	}
}

// bindSendPayload reads the JSON body once (bounded) and applies the v11
// ChatroomSendValidate shape rules this adapter owns: only vod_id/content/name
// keys; vod_id required integer >0; content required non-empty string ≤
// ContentColLen runes; name optional string ≤ GuestNameMaxLen runes. Returns
// false after writing the 422 response.
func (a *Api) bindSendPayload(c *gin.Context) (svcchatroom.SendRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcchatroom.SendRequest{}, false
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcchatroom.SendRequest{}, false
	}
	for k := range raw {
		if k != "vod_id" && k != "content" && k != "name" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return svcchatroom.SendRequest{}, false
		}
	}

	var req svcchatroom.SendRequest

	v, present := raw["vod_id"]
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcchatroom.SendRequest{}, false
	}
	vodID, ok := parsePositiveInt(v)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcchatroom.SendRequest{}, false
	}
	req.VodID = vodID

	cv, present := raw["content"]
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcchatroom.SendRequest{}, false
	}
	var content string
	if err := json.Unmarshal(cv, &content); err != nil || content == "" || utf8.RuneCountInString(content) > svcchatroom.ContentColLen {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return svcchatroom.SendRequest{}, false
	}
	req.Content = content

	if nv, present := raw["name"]; present {
		var name string
		if err := json.Unmarshal(nv, &name); err != nil || utf8.RuneCountInString(name) > svcchatroom.GuestNameMaxLen {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return svcchatroom.SendRequest{}, false
		}
		req.Name = name
	}

	return req, true
}

// parsePositiveInt accepts a JSON integer or a digit-only JSON string and
// requires it to be > 0 (v11 think-validate `integer|gt:0`). null, floats,
// booleans, negatives, zero and non-digit strings are rejected.
func parsePositiveInt(raw json.RawMessage) (int64, bool) {
	t := bytes.TrimSpace(raw)
	if bytes.Equal(t, []byte("null")) {
		return 0, false
	}
	var n int64
	if err := json.Unmarshal(t, &n); err == nil {
		return n, n > 0
	}
	var s string
	if err := json.Unmarshal(t, &s); err == nil {
		if !allDigits(s) {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil && n > 0
	}
	return 0, false
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit
// (v11 ctype_digit).
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// intQuery reads an integer query parameter and applies the v11 think-validate
// `integer` + range rules. required means the key must be present; a non-integer
// or out-of-range value (n < min) is 422. Returns false after writing the 422.
func (a *Api) intQuery(c *gin.Context, name string, required bool, min int64) (int64, bool) {
	raw, present := c.GetQuery(name)
	if !present {
		if required {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return 0, false
		}
		return 0, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < min {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, false
	}
	return n, true
}

// rejectUnknownQueryKeys rejects any query key not in allowed (v11
// array_diff_key on the validated query). Returns false after writing the 422.
func (a *Api) rejectUnknownQueryKeys(c *gin.Context, allowed ...string) bool {
	for k := range c.Request.URL.Query() {
		known := false
		for _, want := range allowed {
			if k == want {
				known = true
				break
			}
		}
		if !known {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return false
		}
	}
	return true
}

// resolveConfig resolves the chatroom config scope. A nil provider or a read
// failure is a dependency failure → 503 dependency_unavailable (fail-closed).
func (a *Api) resolveConfig(c *gin.Context) (svcchatroom.Config, bool) {
	if a.config == nil {
		a.writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		return svcchatroom.Config{}, false
	}
	cfg, err := a.config.Config(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		return svcchatroom.Config{}, false
	}
	return cfg, true
}

// resolveViewer resolves the optional member identity from the Bearer token
// (nil = guest). A resolver failure is a dependency failure → 503
// dependency_unavailable; a nil resolver with a token present fails closed the
// same way. Without a token the request is a guest (no resolver call).
func (a *Api) resolveViewer(c *gin.Context) (*svcchatroom.Viewer, bool) {
	token := bearerToken(c)
	if token == "" {
		return nil, true
	}
	if a.users == nil {
		a.writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		return nil, false
	}
	v, err := a.users.Resolve(c.Request.Context(), token)
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		return nil, false
	}
	return v, true
}

// writeServiceError maps the chatroom service's sentinel errors to v11 machine
// codes and HTTP statuses; any other error (Valkey mute authority, repository)
// is a dependency failure → 503 dependency_unavailable. The underlying error
// text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := svcchatroom.Code(err); code != "" {
		a.writeError(c, statusFor(code), code)
		return
	}
	a.writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
}

// phpTrimChars is PHP trim()'s default character list, used to trim the Bearer
// token exactly as v11 UserAuthService::bearerToken does.
const phpTrimChars = " \t\n\r\x00\x0B"

// bearerTokenRe matches v11 UserAuthService::bearerToken
// (/^Bearer\s+(.+)$/i).
var bearerTokenRe = regexp.MustCompile(`(?i)^Bearer[ \t\n\r\f\v]+(.+)$`)

// bearerToken extracts the trimmed token from the Authorization header, or ""
// when the header is absent or does not match the Bearer shape (v11
// UserAuthService::bearerToken).
func bearerToken(c *gin.Context) string {
	m := bearerTokenRe.FindStringSubmatch(c.GetHeader("Authorization"))
	if m == nil {
		return ""
	}
	return strings.Trim(m[1], phpTrimChars)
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

// statusFor maps a chatroom machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case svcchatroom.CodeUnauthenticated:
		return http.StatusUnauthorized
	case svcchatroom.CodeChatroomDisabled, svcchatroom.CodeChatroomMuted:
		return http.StatusForbidden
	case svcchatroom.CodeValidationFailed:
		return http.StatusUnprocessableEntity
	case svcchatroom.CodeNotFound:
		return http.StatusNotFound
	default:
		return http.StatusServiceUnavailable
	}
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*). The full i18n layer is out of scope for this
// slice.
func messageFor(code string) string {
	switch code {
	case svcchatroom.CodeChatroomDisabled:
		return "站长已关闭聊天室功能"
	case svcchatroom.CodeChatroomMuted:
		return "你已被禁言，暂时无法在聊天室发言"
	case svcchatroom.CodeUnauthenticated:
		return "请先登录"
	case svcchatroom.CodeValidationFailed:
		return "参数校验失败"
	case svcchatroom.CodeNotFound:
		return "请求的资源不存在"
	case "dependency_unavailable":
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "内部错误"
	}
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *Api) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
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
