// Package quota is the HTTP adapter for the D14 member AI quota endpoint (v11
// app/api/controller/UserAiQuota.php, app/api/route/route.php:340,
// reference/raw/trace.tsv V30769):
//
//	GET /api/users/me/quota
//
// It maps the already-implemented server/service/ai/quota slice
// (MemberQuotaService.Summary, service.go:180 — the v11
// AiMemberQuotaService::summary equivalent) onto HTTP. The adapter only
// performs the v11 controller-level duties: reject any query key (422
// validation_failed, the "未知查询键 422" 口径), resolve the OPTIONAL member
// identity (Bearer = member, otherwise guest → userID 0), delegate to the
// service, and emit the v11 front-end envelope
// {"status":"ok","data":<QuotaView>,"trace_id":"…"} /
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}.
//
// The response data is the service's QuotaView verbatim (it already carries the
// v11 snake_case JSON tags): enabled / logged_in / login_required /
// ai_login_required / total / left / used_today / resets_at. total/left/
// used_today are nil (JSON null) for a guest or a disabled quota — the frontend
// renders "登录后可用" or "不限" instead (14-ai.md D 节: 游客 userId<=0 不计
// 会员额度, summary(0) 报 login_required).
//
// Authentication: the endpoint is PUBLIC with optional login (v11 route
// route.php:340 carries no UserAuth middleware — the controller calls
// UserAuthService::resolveRequestUser itself and maps null → 0). The adapter
// never parses the token: the integrator injects a UserResolver (member token
// store + three-state re-check); a nil resolver treats every caller as a guest.
// The resolver maps an absent/invalid/expired token or a pending/banned member
// to ok=false → guest, exactly like v11 resolveRequestUser returning null.
//
// Error mapping (v11 ErrorCode.php):
//
//	validation_failed  422  (any query key present)
//	internal_error     500  (service/store failure; never echoes the error text)
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration into initBizRouter (shared wiring stays with the
// integrator, mounted on the /api group with no auth middleware upstream and
// BEFORE users/:id — v11 route.php comment), the member-auth UserResolver
// concrete wiring, and the production quota Store/GORM adapter plus the
// ConfigProvider/GroupResolver injection into server/service/ai/quota.Service.
// InitRouter exposes the route group for mounting and tests.
package quota

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"

	svcquota "github.com/flipped-aurora/gin-vue-admin/server/service/ai/quota"
	"github.com/gin-gonic/gin"
)

// QuotaPath is the endpoint path (v11 app/api/route/route.php:340).
const QuotaPath = "/api/users/me/quota"

// Machine codes this adapter emits directly. The quota service's Summary has no
// domain sentinels on the read path beyond a store failure, which maps to
// internal_error (500).
const (
	codeValidationFailed = "validation_failed"
	codeInternalError    = "internal_error"
)

// UserResolver resolves the optional member identity from the request,
// mirroring v11 UserAuthService::resolveRequestUser (Bearer = member, absent/
// invalid/expired token or a pending/banned member = guest). ok reports a valid
// member session; userID is the member id (0 when ok is false). A nil resolver
// treats every caller as a guest, matching the public optional-login contract.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint32, ok bool)
}

// Service is the minimal slice of svcquota.Service this adapter needs. A
// concrete *svcquota.Service satisfies it; exposing only Summary keeps the
// adapter structurally unable to reach the charge/refund mutation surface.
type Service interface {
	Summary(ctx context.Context, userID int64) (svcquota.QuotaView, error)
}

// Api is the HTTP adapter for GET /api/users/me/quota.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to treat every caller as a guest
// (the public optional-login contract); a nil svc is a programming error and
// panics immediately — the endpoint is never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("quota: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the endpoint onto the given router group. The caller owns
// the group prefix (normally /api) and must add no authentication middleware
// upstream — the endpoint is public with optional login (v11 UserAiQuota.php
// carries no UserAuth middleware). The integrator must register
// "users/me/quota" BEFORE "users/:id" (v11 route.php:340 comment), which this
// group's relative path expresses.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("users/me/quota", api.Show)
}

// Show handles GET /api/users/me/quota. It rejects any query key (422), resolves
// the optional member (guest → userID 0), delegates to the service's Summary and
// emits the QuotaView in the v11 front-end envelope.
func (a *Api) Show(c *gin.Context) {
	if !a.rejectAnyQueryKey(c) {
		return
	}

	userID := a.resolveUser(c)

	view, err := a.svc.Summary(c.Request.Context(), userID)
	if err != nil {
		// The read path has no domain sentinel: a store/config failure is a
		// genuine internal error and the underlying text is never echoed.
		a.writeError(c, http.StatusInternalServerError, codeInternalError)
		return
	}
	a.writeOK(c, view)
}

// resolveUser returns the member id for the request, defaulting to 0 (guest)
// when no resolver is wired or the resolver reports no valid session.
func (a *Api) resolveUser(c *gin.Context) int64 {
	if a.users == nil {
		return 0
	}
	uid, ok := a.users.ResolveUser(c)
	if !ok || uid == 0 {
		return 0
	}
	return int64(uid)
}

// rejectAnyQueryKey rejects any query key at all (v11 UserAiQuota::show's
// `$request->get() !== []` — the "未知查询键 422" 口径). It returns false after
// writing the 422 response.
func (a *Api) rejectAnyQueryKey(c *gin.Context) bool {
	if len(c.Request.URL.Query()) != 0 {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return false
	}
	return true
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

// writeOK emits the front-end success envelope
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

// writeError emits the front-end failure envelope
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
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}
