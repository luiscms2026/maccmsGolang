// Package push is the HTTP adapter for the D12 public Web Push slice
// (v11 app/api/controller/Push.php, reference/raw/routes.tsv 789–791):
//
//	GET    /api/push/vapid      Vapid — anonymous public key (enabled + vapid_public)
//	POST   /api/push/subscribe  Subscribe — optional login, idempotent upsert
//	DELETE /api/push/subscribe  Unsubscribe — optional login, idempotent delete
//
// All three routes are public (no auth middleware in v11 app/api/route/route.php
// 431–433); a logged-in member's subscription is attributed to their user id and
// a guest's to user_id=0 (0 is a valid anonymous owner, not a placeholder).
//
// This adapter only performs the v11 controller-level duties: shape-validate the
// body (endpoint/p256dh/auth, PushSubscribeValidate / PushUnsubscribeValidate),
// resolve the optional member identity, enforce the webpush readiness gate
// (PushReadiness::isReady -> 403 push_disabled), enforce the per-source-IP
// subscribe rate limit (SocialRateLimiter domain push_subscribe -> 429
// too_many_requests), then map the already-implemented service slices:
//
//   - subscription.Service.Subscribe  (endpoint https/loopback gate -> 422
//     push_endpoint_blocked, then the (user_id, endpoint(191)) idempotent upsert)
//   - unsubscribe.Service.Unsubscribe (exact (user_id, endpoint) delete, idempotent)
//   - webpush.Vapid.Public            (enabled + vapid_public only; the private
//     key and vapid_subject are not reachable through the VapidSource boundary)
//
// The order of checks mirrors v11 PushSubscriptionService::subscribe exactly:
// body shape (422) -> readiness (403) -> rate limit (429) -> endpoint gate (422)
// -> upsert. A request rejected by an earlier step never touches the store or a
// later check.
//
// Dependencies are injected as interfaces and left for the integrator to wire
// (the GORM push_subscription adapters, the config.webpush scope reader, the
// shared SocialRateLimiter, and the optional member-identity resolver). This file
// does not register routes into the global router (shared wiring stays with the
// integrator); InitRouter exposes the route group for mounting and tests.
//
// The frontend envelope mirrors v11 ApiResponse:
//
//	success  {"status":"ok","data":…,"trace_id":"…"}     (200)
//	deleted  (empty body)                                 (204)
//	failure  {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
package push

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/subscription"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/unsubscribe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/webpush"
	"github.com/gin-gonic/gin"
)

// rateDomainSubscribe is the v11 SocialRateLimiter domain for the subscribe
// entry (PushSubscriptionService::subscribe): one request per source IP per
// subscribe_timespan window.
const rateDomainSubscribe = "push_subscribe"

// Column width bounds mirroring push_subscription (endpoint varchar 512,
// p256dh/auth varchar 255) and v11 PushSubscribeValidate / PushUnsubscribeValidate
// (max in characters, think-validate mb_strlen semantics).
const (
	endpointMaxChars = 512
	keyMaxChars      = 255
)

// UserResolver resolves the optional member identity for a Web Push request,
// mirroring v11 UserAuthService::resolveRequestUser on a route without the
// UserAuth middleware. A logged-in member yields their id; a guest yields 0
// (user_id=0 is a valid anonymous owner). The concrete resolver is wired by the
// integrator; tests use a synthetic one. A nil resolver treats every request as
// a guest.
type UserResolver interface {
	ResolveUser(c *gin.Context) int64
}

// WebpushConfig is the slice of the config.webpush scope the three endpoints
// read (v11 ConfigService::get('webpush')). VapidPrivateKey and VapidSubject
// are deliberately absent: this public slice never reads them, so they cannot
// leak into any response by construction.
type WebpushConfig struct {
	Enabled           bool
	VapidPublicKey    string
	SubscribeTimespan int
}

// WebpushConfigSource reads the config.webpush scope on every call (v11 reads
// the scope fresh, never caching credentials on a singleton).
type WebpushConfigSource interface {
	Webpush(ctx context.Context) (WebpushConfig, error)
}

// RateLimiter is the fixed-window subscribe rate limit (v11
// SocialRateLimiter::assert, domain push_subscribe). Assert increments the
// (domain, identity) counter and returns a non-nil error over the limit; the
// adapter maps any non-nil result to 429 too_many_requests (v11 fail-closed).
// max<=0 or windowSec<=0 disables the limit.
type RateLimiter interface {
	Assert(domain, identity string, max, windowSec int) error
}

// Api is the HTTP adapter for the three public Web Push endpoints. It holds the
// two stores, the config source, the rate limiter and the identity resolver; a
// nil config source / rate limiter / store fails its endpoint closed (500)
// instead of panicking or silently succeeding.
type Api struct {
	cfg   WebpushConfigSource
	rate  RateLimiter
	subs  subscription.Store
	unsub unsubscribe.Store
	users UserResolver
}

// NewApi builds the adapter. users may be nil to treat every request as a guest.
func NewApi(cfg WebpushConfigSource, rate RateLimiter, subs subscription.Store, unsub unsubscribe.Store, users UserResolver) *Api {
	return &Api{cfg: cfg, rate: rate, subs: subs, unsub: unsub, users: users}
}

// InitRouter mounts the three public Web Push endpoints onto the given router
// group. The caller owns the group prefix (normally /api) and any upstream
// middleware; identity resolution is performed through the adapter's
// UserResolver, never by parsing the Authorization header here.
func InitRouter(group *gin.RouterGroup, api *Api) {
	push := group.Group("push")
	push.GET("vapid", api.Vapid)
	push.POST("subscribe", api.Subscribe)
	push.DELETE("subscribe", api.Unsubscribe)
}

// vapidSource adapts the shared WebpushConfigSource to the webpush.VapidSource
// boundary so the vapid endpoint reuses webpush.Vapid.Public verbatim.
type vapidSource struct{ cfg WebpushConfigSource }

func (v vapidSource) PublicConfig(ctx context.Context) (bool, string, error) {
	cfg, err := v.cfg.Webpush(ctx)
	if err != nil {
		return false, "", err
	}
	return cfg.Enabled, cfg.VapidPublicKey, nil
}

// Vapid handles GET /api/push/vapid (anonymous). It returns exactly
// {enabled: 1|0, vapid_public: string}: the private key and vapid_subject never
// appear because VapidPublicView has no field for them.
func (a *Api) Vapid(c *gin.Context) {
	if a.cfg == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	view, err := webpush.NewVapid(vapidSource{a.cfg}).Public(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	enabled := 0
	if view.Enabled {
		enabled = 1
	}
	a.writeOK(c, gin.H{"enabled": enabled, "vapid_public": view.VapidPublic})
}

// Subscribe handles POST /api/push/subscribe. Order of checks mirrors v11:
// body shape (422 validation_failed) -> readiness (403 push_disabled) -> rate
// limit (429 too_many_requests) -> endpoint gate + upsert (422
// push_endpoint_blocked / 204). On success it returns 204 with no body.
func (a *Api) Subscribe(c *gin.Context) {
	p, ok := a.bindSubscribePayload(c)
	if !ok {
		return
	}
	if a.cfg == nil || a.rate == nil || a.subs == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}

	cfg, err := a.cfg.Webpush(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if !isReady(cfg) {
		a.writeError(c, http.StatusForbidden, "push_disabled")
		return
	}

	if err := a.rate.Assert(rateDomainSubscribe, "ip:"+rateLimitBucket(c.ClientIP()), 1, cfg.SubscribeTimespan); err != nil {
		a.writeError(c, http.StatusTooManyRequests, "too_many_requests")
		return
	}

	userID := a.resolveUser(c)
	if err := subscription.New(a.subs).Subscribe(c.Request.Context(), userID, p.Endpoint, p.P256DH, p.Auth, c.GetHeader("User-Agent")); err != nil {
		a.writeSubscribeError(c, err)
		return
	}
	a.writeNoContent(c)
}

// Unsubscribe handles DELETE /api/push/subscribe. It shape-validates the
// endpoint, resolves the optional owner, then deletes the exact (user_id,
// endpoint) row. It is not rate limited and not readiness-gated (v11
// Push::unsubscribe), and a missing row is still 204 (idempotent).
func (a *Api) Unsubscribe(c *gin.Context) {
	p, ok := a.bindUnsubscribePayload(c)
	if !ok {
		return
	}
	if a.unsub == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	userID := a.resolveUser(c)
	if err := unsubscribe.New(a.unsub).Unsubscribe(c.Request.Context(), userID, p.Endpoint); err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	a.writeNoContent(c)
}

// resolveUser resolves the optional member identity: 0 for a guest (nil
// resolver or a resolver that returns 0), otherwise the member id.
func (a *Api) resolveUser(c *gin.Context) int64 {
	if a.users == nil {
		return 0
	}
	return a.users.ResolveUser(c)
}

// --- request shapes ---

// subscribePayload mirrors v11 PushSubscribeValidate keys (endpoint/p256dh/auth,
// all required; endpoint ≤512 chars and a valid URL; p256dh/auth ≤255 chars).
type subscribePayload struct {
	Endpoint string `json:"endpoint"`
	P256DH   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

func (p subscribePayload) valid() bool {
	if !validEndpoint(p.Endpoint) {
		return false
	}
	if p.P256DH == "" || utf8.RuneCountInString(p.P256DH) > keyMaxChars {
		return false
	}
	if p.Auth == "" || utf8.RuneCountInString(p.Auth) > keyMaxChars {
		return false
	}
	return true
}

// unsubscribePayload mirrors v11 PushUnsubscribeValidate (endpoint required,
// valid URL, ≤512 chars).
type unsubscribePayload struct {
	Endpoint string `json:"endpoint"`
}

func (p unsubscribePayload) valid() bool {
	return validEndpoint(p.Endpoint)
}

// validEndpoint applies the v11 require|url|max:512 shape rule: non-empty, at
// most 512 characters, and a URL with a scheme and host. It does NOT enforce the
// https scheme or reject literal-IP hosts — that is the service's
// assertEndpointAllowed gate (which maps to push_endpoint_blocked, not
// validation_failed).
func validEndpoint(endpoint string) bool {
	if endpoint == "" || utf8.RuneCountInString(endpoint) > endpointMaxChars {
		return false
	}
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme != "" && u.Host != ""
}

func (a *Api) bindSubscribePayload(c *gin.Context) (subscribePayload, bool) {
	var p subscribePayload
	if err := c.ShouldBindJSON(&p); err != nil || !p.valid() {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return subscribePayload{}, false
	}
	return p, true
}

func (a *Api) bindUnsubscribePayload(c *gin.Context) (unsubscribePayload, bool) {
	var p unsubscribePayload
	if err := c.ShouldBindJSON(&p); err != nil || !p.valid() {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return unsubscribePayload{}, false
	}
	return p, true
}

// writeSubscribeError maps the subscription service's sentinel errors to v11
// machine codes (push_endpoint_blocked -> 422; anything else -> 500).
func (a *Api) writeSubscribeError(c *gin.Context, err error) {
	if subscription.Code(err) == subscription.CodePushEndpointBlocked {
		a.writeError(c, http.StatusUnprocessableEntity, "push_endpoint_blocked")
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// --- pure helpers ---

// isReady ports v11 PushReadiness::isReady: the webpush switch is on AND the
// public key is non-empty (after trimming). Used by the subscribe readiness gate
// and mirrored by webpush.Vapid.Public for the vapid endpoint.
func isReady(cfg WebpushConfig) bool {
	return cfg.Enabled && strings.TrimSpace(cfg.VapidPublicKey) != ""
}

// rateLimitBucket ports v11 ClientIp::rateLimitBucket: IPv4 (and an
// IPv4-mapped IPv6, unmapped) is used verbatim; a non-mapped IPv6 is aggregated
// to its /64 prefix (first 8 bytes hex + "::/64"); an invalid address is
// returned verbatim. The aggregation keeps IPv6 privacy-extension addresses
// under one counter without collapsing unrelated prefixes.
func rateLimitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr.Is4() {
		return ip
	}
	if addr.Is4In6() {
		return addr.Unmap().String()
	}
	b := addr.As16()
	return hex.EncodeToString(b[:8]) + "::/64"
}

// --- envelope (v11 ApiResponse) ---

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

// messageFor returns the zh-Hans message for a machine code (v11
// app/lang/zh-Hans.php error.* entries).
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "push_endpoint_blocked":
		return "该推送订阅地址不允许使用（内网、回环或保留地址，或非 https 协议）"
	case "push_disabled":
		return "站长未开启推送功能"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}

func (a *Api) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{"status": "ok", "data": data, "trace_id": tid})
}

func (a *Api) writeNoContent(c *gin.Context) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.Status(http.StatusNoContent)
}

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
