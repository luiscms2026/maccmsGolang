// Package sse is the HTTP adapter for the D11 SSE real-time push endpoints:
//
//	GET /api/sse/stream?channels=...     — the long-lived SSE stream
//	GET /api/social/realtime-config      — social realtime config discovery
//
// It maps the already-implemented server/service/sse infrastructure (SseHub,
// EventPublisher, EventWindow, SseConnectionLimiter) to HTTP. The adapter only
// performs the v11 controller-level duties
// (app/api/controller/Sse.php, app/api/controller/SocialRealtime.php):
//
//   - parse `?channels=` (comma-separated, trimmed, deduplicated; the raw
//     string is shape-validated to non-empty and ≤512 bytes, mirroring
//     SseStreamValidate require|max:512),
//   - parse the optional `Last-Event-ID` header (digits only, else nil),
//   - resolve the authenticated member id from the `Authorization: Bearer`
//     token (nil = guest; public room channels stay open to guests),
//   - resolve the `sse` config scope per request (enabled, connection cap,
//     heartbeat, lifetime),
//   - hand everything to SseHub.Stream and map its machine codes 1:1:
//     validation_failed→422, forbidden→403, sse_disabled→403,
//     sse_connection_limit_exceeded→503, dependency_unavailable→503.
//
// Disconnect semantics: the hub is handed a context detached from the request
// (context.WithoutCancel) so its deferred slot-lease Release always runs
// against a live context — with the raw request context, go-redis' ZRem fails
// on a canceled context and the Valkey connection slot would linger until TTL
// (45s), causing later connections to be falsely rejected 503. Disconnect
// detection is delegated to a wrapped Sink that fails the next Write once the
// request context is canceled, so the hub's live loop still stops promptly.
//
// The stream success headers (Content-Type text/event-stream, Cache-Control
// no-cache, X-Accel-Buffering no, X-Trace-Id) are written by SseHub through
// the HTTPSink; this adapter only emits the JSON error envelope when the hub
// fails before the 200 headers are committed.
//
// GET /api/social/realtime-config mirrors v11 SocialBroadcaster::realtimeConfig:
// it returns {"enabled":false} when the sse scope is disabled (short-circuit,
// the socialws plugin status is not even queried, matching PHP `||`) or when
// the socialws plugin is not enabled (plugin.status≠2); otherwise
// {"enabled":true, "sse_url":"/api/sse/stream", "heartbeat":<sse.heartbeat_sec>}.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests. The caller owns the /api group prefix and must add no
// authentication middleware — both endpoints are public (v11 Sse.php and
// SocialRealtime.php carry no UserAuth middleware; personal-channel ownership
// is enforced inside SseHub.authorizeChannels). The concrete config-scope
// read, member-token resolution and socialws status lookup are injected here
// as small interfaces so the slice is testable with httptest + MemStore and
// the production adapters can be wired by the integrator without touching this
// package.
package sse

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	svcsse "github.com/flipped-aurora/gin-vue-admin/server/service/sse"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:327 and SocialRealtime.php).
const (
	// StreamPath is the public SSE stream endpoint.
	StreamPath = "/api/sse/stream"
	// RealtimeConfigPath is the social realtime config discovery endpoint.
	RealtimeConfigPath = "/api/social/realtime-config"
	// SSEURL is the sse_url value returned by realtime-config (v11
	// SocialBroadcaster::SSE_URL).
	SSEURL = "/api/sse/stream"
)

// channelsMaxLen is v11 SseStreamValidate's channels.max (512 bytes): the raw
// `channels` query string is shape-checked before it is split into channels.
const channelsMaxLen = 512

// phpTrimChars is PHP trim()'s default character list, used to trim each
// comma-separated channel exactly as v11 parseChannels does.
const phpTrimChars = " \t\n\r\x00\x0B"

// ConfigProvider resolves the `sse` config scope per request (v11
// ConfigService::get('sse')). A non-nil error is a dependency failure mapped to
// 503 dependency_unavailable.
type ConfigProvider interface {
	Config(ctx context.Context) (svcsse.Config, error)
}

// UserResolver resolves the authenticated member id from the Bearer token
// (v11 UserAuthService::findUserByToken). id==nil means guest (absent, invalid
// or expired token, or a pending/banned account); only a store failure returns
// a non-nil error (mapped to 503 dependency_unavailable).
type UserResolver interface {
	Resolve(ctx context.Context, token string) (id *int64, err error)
}

// SocialwsStatus reports whether the socialws plugin is enabled
// (plugin.status==2, v11 SocialBroadcaster::pluginEnabled). A non-nil error is
// a dependency failure mapped to 503 dependency_unavailable.
type SocialwsStatus interface {
	Enabled(ctx context.Context) (bool, error)
}

// Api is the HTTP adapter for both SSE endpoints. It holds the prebuilt
// *svcsse.SseHub (bound to a store + node + subscription source factory) plus
// the three per-request dependencies; a missing dependency fails closed (503)
// instead of guessing.
type Api struct {
	hub      *svcsse.SseHub
	config   ConfigProvider
	users    UserResolver
	socialws SocialwsStatus
}

// NewApi builds the adapter. hub is required for the stream endpoint; config
// and users feed the stream, config and socialws feed realtime-config. Any nil
// dependency is fail-closed at request time (503 dependency_unavailable), never
// a placeholder success.
func NewApi(hub *svcsse.SseHub, config ConfigProvider, users UserResolver, socialws SocialwsStatus) *Api {
	return &Api{hub: hub, config: config, users: users, socialws: socialws}
}

// InitRouter mounts both endpoints onto the given router group. The caller
// owns the /api group prefix and must add no authentication middleware upstream
// (公开组).
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("sse/stream", api.Stream)
	group.GET("social/realtime-config", api.RealtimeConfig)
}

// Stream handles GET /api/sse/stream?channels=...
func (a *Api) Stream(c *gin.Context) {
	tid := traceID(c)

	// Cheap shape validation first (v11 Sse.php validates before any config or
	// token-store access), so a malformed request is 422 even when a dependency
	// is down.
	channels, ok := a.parseChannels(c, c.Query("channels"), tid)
	if !ok {
		return
	}

	// Resolve the optional member identity from the Bearer token (nil = guest).
	var userID *int64
	if token := bearerToken(c); token != "" {
		if a.users == nil {
			a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
			return
		}
		id, err := a.users.Resolve(c.Request.Context(), token)
		if err != nil {
			a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
			return
		}
		userID = id
	}

	lastEventID := parseLastEventID(c)

	if a.config == nil || a.hub == nil {
		a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
		return
	}
	cfg, err := a.config.Config(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
		return
	}

	// Hand the hub a context detached from the request so its deferred
	// slot-lease Release runs against a live context even after the client
	// disconnected (with the raw request context, go-redis' ZRem fails on a
	// canceled context and the Valkey slot lingers until TTL). Disconnect
	// detection is delegated to the wrapped sink below.
	detached := context.WithoutCancel(c.Request.Context())
	sink := &requestContextSink{
		inner: svcsse.NewHTTPSink(c.Writer),
		ctx:   c.Request.Context(),
	}

	err = a.hub.Stream(detached, svcsse.StreamRequest{
		Channels:      channels,
		CurrentUserID: userID,
		LastEventID:   lastEventID,
		TraceID:       tid,
		Config:        cfg,
	}, sink)
	if err != nil {
		if c.Writer.Written() {
			// The 200 headers were already committed and the stream began; a
			// replay/live write failure after that point (client disconnect)
			// cannot be mapped to a JSON error.
			return
		}
		code := svcsse.Code(err)
		if code == "" {
			code = "internal_error"
		}
		a.writeError(c, statusFor(code), code, tid)
	}
}

// RealtimeConfig handles GET /api/social/realtime-config.
func (a *Api) RealtimeConfig(c *gin.Context) {
	tid := traceID(c)

	if a.config == nil {
		a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
		return
	}

	cfg, err := a.config.Config(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
		return
	}

	// v11 SocialBroadcaster::realtimeConfig short-circuits on `!enabled` before
	// querying the plugin status (PHP `||`): a disabled SSE scope must not touch
	// socialws, so a socialws failure (or a nil socialws dependency) must not
	// 503 when SSE is already off.
	if !cfg.Enabled {
		a.writeOK(c, gin.H{"enabled": false}, tid)
		return
	}

	if a.socialws == nil {
		a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
		return
	}
	enabled, err := a.socialws.Enabled(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusServiceUnavailable, svcsse.CodeDependencyUnavailable, tid)
		return
	}

	if !enabled {
		a.writeOK(c, gin.H{"enabled": false}, tid)
		return
	}

	a.writeOK(c, gin.H{
		"enabled":   true,
		"sse_url":   SSEURL,
		"heartbeat": cfg.HeartbeatSec,
	}, tid)
}

// requestContextSink wraps the underlying Sink and fails the next Write once
// the request context is canceled (client disconnect). It pairs with the
// detached context handed to SseHub.Stream: the hub's deferred Release must run
// against a live context (see Stream), so disconnect detection is moved here —
// the hub's live loop exits as soon as it next writes (a heartbeat or event)
// after the request context is canceled, instead of waiting for a write to a
// dead connection to fail on its own.
type requestContextSink struct {
	inner svcsse.Sink
	ctx   context.Context
}

func (s *requestContextSink) Start(status int, headers map[string]string) error {
	return s.inner.Start(status, headers)
}

func (s *requestContextSink) Write(frame []byte) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	return s.inner.Write(frame)
}

// parseChannels shape-validates the raw `channels` query string (non-empty,
// ≤512 bytes, mirroring SseStreamValidate require|max:512) and splits it into
// the trimmed, empty-filtered, de-duplicated channel list (v11 parseChannels).
// The per-channel format and the ≤16-channel cap are validated downstream by
// SseHub.authorizeChannels; an empty list after filtering is therefore still
// rejected (validation_failed) by the hub.
func (a *Api) parseChannels(c *gin.Context, param, tid string) ([]string, bool) {
	if param == "" {
		a.writeError(c, http.StatusUnprocessableEntity, svcsse.CodeValidationFailed, tid)
		return nil, false
	}
	if len(param) > channelsMaxLen {
		a.writeError(c, http.StatusUnprocessableEntity, svcsse.CodeValidationFailed, tid)
		return nil, false
	}
	parts := strings.Split(param, ",")
	seen := make(map[string]struct{}, len(parts))
	channels := make([]string, 0, len(parts))
	for _, p := range parts {
		ch := strings.Trim(p, phpTrimChars)
		if ch == "" {
			continue
		}
		if _, dup := seen[ch]; dup {
			continue
		}
		seen[ch] = struct{}{}
		channels = append(channels, ch)
	}
	return channels, true
}

// parseLastEventID reads the optional Last-Event-ID header: a non-empty,
// all-digit value is parsed to an int64; anything else (absent, empty, or
// non-digit) is nil = first connection with no replay (v11 Sse.php).
func parseLastEventID(c *gin.Context) *int64 {
	h := c.GetHeader("Last-Event-ID")
	if h == "" || !allDigits(h) {
		return nil
	}
	n, err := strconv.ParseInt(h, 10, 64)
	if err != nil {
		// Digit string overflows int64: an id beyond any real event, so treat as
		// no replay rather than saturating (defensive, degenerate case).
		return nil
	}
	return &n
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

// bearerTokenRe matches v11 UserAuthService::bearerToken
// (/^Bearer\s+(.+)$/i): "Bearer" case-insensitive, then at least one ASCII
// whitespace character (PHP \s = space/tab/newline/CR/form-feed/vertical-tab),
// then at least one captured character.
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

// statusFor maps an SSE machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case svcsse.CodeForbidden, svcsse.CodeSSEDisabled:
		return http.StatusForbidden
	case svcsse.CodeValidationFailed:
		return http.StatusUnprocessableEntity
	case svcsse.CodeSSEConnectionLimitExceeded, svcsse.CodeDependencyUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.*).
func messageFor(code string) string {
	switch code {
	case svcsse.CodeValidationFailed:
		return "参数校验失败"
	case svcsse.CodeForbidden:
		return "没有权限执行此操作"
	case svcsse.CodeSSEDisabled:
		return "实时推送功能已被站长关闭"
	case svcsse.CodeSSEConnectionLimitExceeded:
		return "当前实时连接数已达上限，请稍后重试"
	case svcsse.CodeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "内部错误"
	}
}

// writeOK emits the v11 front-end success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *Api) writeOK(c *gin.Context, data any, tid string) {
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
func (a *Api) writeError(c *gin.Context, httpStatus int, code, tid string) {
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}
