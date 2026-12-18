// Package password is the HTTP adapter for the D08 frontend member password
// change endpoint (v11 app/api/controller/User.php changePassword,
// app/api/route/route.php:266, reference/raw/trace.tsv V07476):
//
//	PUT /api/user/password
//
// It maps the already-implemented server/service/member/password slice
// (Service.ChangePassword, service.go:107 — the v11 UserProfileService::
// changePassword equivalent) onto HTTP. The adapter only performs the v11
// controller-level duties: resolve the authenticated member identity
// (bearerAuth), shape-validate the body (old_password/new_password
// require|string), delegate to the service, and emit the v11 front-end
// envelope {"status":"ok","data":{},"trace_id":"…"} /
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
// (gva.md 信封口径; the admin-side GVA envelope belongs to the cmsadmin
// adapter, not here).
//
// Request body (v11 User::changePassword `require|string` validate — no
// unknown-key rejection, exactly like OauthBindingCreateRequest's absent
// additionalProperties:false):
//
//	{"old_password":"…","new_password":"…"}
//
// A missing, empty or non-string old_password/new_password is validation_failed
// (422). A whitespace-only password is NOT rejected here — require does not
// trim — it is passed to the service, where it fails old-password
// verification as old_password_incorrect (v11 parity).
//
// Error mapping (v11 ErrorCode.php state-mapping rows):
//
//	old_password_incorrect      422
//	password_too_weak          422
//	validation_failed          422
//	too_many_requests          429 (Retry-After: window)
//	unauthenticated            401
//	dependency_unavailable     503 (Retry-After: 3)
//
// Authentication: the endpoint is bearerAuth (v11 route-level UserAuth
// middleware). The adapter never parses the token itself: the integrator
// injects a UserResolver (member token store + three-state re-check) and
// mounts InitRouter on the /api group with the member-auth middleware
// upstream. The resolver returns the member's CURRENT stored password hash
// (the already-loaded user model, exactly v11 changePassword(User $user, …)
// which does not re-read the row) — never the plaintext. A nil resolver
// denies every request (401); a resolver error (token store failure) is a
// dependency failure and maps to 503 dependency_unavailable.
//
// Retry-After for 429: v11 sets Retry-After to the remaining fixed-window TTL
// for the exhausted case (max(1, ttl)) and to the full window for the
// Valkey-down fail-closed case. The service collapses both into the same
// ErrTooManyRequests sentinel and does not expose the remaining TTL, so the
// adapter emits the full window (service.RateLimitWindow = 900) — exact for
// the fail-closed path and the conservative upper bound for the exhausted
// path (v11's own ttl() fallback is the same window value).
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the member-auth UserResolver concrete wiring (member
// token store + auth.Service.ResolveUser → the current stored hash), the
// Valkey-backed fixed-window rate limiter, the production GORM user-table
// Store adapter and the production token invalidator (auth.Service) — all
// injected by the integrator. The service-layer rate-limit key, strength
// policy and error sentinels are owned by server/service/member/password.
package password

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	svcpassword "github.com/flipped-aurora/gin-vue-admin/server/service/member/password"
	"github.com/gin-gonic/gin"
)

// Endpoint path (v11 app/api/route/route.php:266).
const ChangePasswordPath = "/api/user/password"

// maxBodyBytes bounds the JSON request body. The real payload is two short
// strings; the limit stops an unbounded read.
const maxBodyBytes = 1 << 20 // 1 MiB

// dependencyRetryAfterSeconds is the Retry-After for dependency_unavailable
// (a token-store failure during member resolve is an access-control
// dependency failure; the same value the oauth adapter uses).
const dependencyRetryAfterSeconds = 3

// Machine codes this adapter emits directly (validation_failed,
// unauthenticated, dependency_unavailable, internal_error). The
// old_password_incorrect / password_too_weak / too_many_requests codes are
// owned by the service and mapped through svcpassword.Code.
const (
	codeValidationFailed  = "validation_failed"
	codeUnauthenticated   = "unauthenticated"
	codeDependencyUnavail = "dependency_unavailable"
	codeInternalError     = "internal_error"
)

// Service is the minimal slice of svcpassword.Service this adapter needs. A
// concrete *svcpassword.Service satisfies it; exposing only ChangePassword
// keeps the adapter structurally unable to reach anything beyond the front-end
// password-change surface.
type Service interface {
	ChangePassword(ctx context.Context, u svcpassword.User, oldPassword, newPassword string) error
}

// UserResolver resolves the authenticated member identity and its CURRENT
// stored password hash for a bearer-auth request (v11
// UserAuthService::resolveRequestUser + the already-loaded User model). A
// valid member session yields (user, true, nil) where user.Password is the
// stored hash (bcrypt or a v10 legacy form); an absent/invalid/expired token
// or a pending/banned member yields (zero, false, nil) → 401; only a
// token-store failure returns a non-nil error → 503 dependency_unavailable.
// The concrete resolver is wired by the integrator; it must never return the
// plaintext password, only the stored hash.
type UserResolver interface {
	ResolveUser(c *gin.Context) (u svcpassword.User, ok bool, err error)
}

// Api is the HTTP adapter for PUT /api/user/password.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc is a programming error and panics immediately — the endpoint is
// never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("password: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the endpoint onto the given router group. The caller owns
// the group prefix (normally /api) and any upstream middleware (the bearer
// token extraction + member resolution is the integrator's wiring); this
// adapter performs the resolution through its UserResolver, never by parsing
// the Authorization header itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.PUT("user/password", api.ChangePassword)
}

// ChangePassword handles PUT /api/user/password. It resolves the member (401
// for a guest, 503 for a resolver/token-store failure), shape-validates the
// body, delegates to the service, and maps the service's sentinel errors to
// the v11 machine codes.
func (a *Api) ChangePassword(c *gin.Context) {
	u, ok, err := a.resolveUser(c)
	if err != nil {
		a.writeDependencyError(c)
		return
	}
	if !ok || u.ID == 0 {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return
	}

	req, err := bindPasswordRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return
	}

	if err := a.svc.ChangePassword(c.Request.Context(), u, req.OldPassword, req.NewPassword); err != nil {
		a.writeServiceError(c, err)
		return
	}

	// v11 ApiResponse::ok((object) [], traceId) — an empty data object.
	a.writeOK(c, gin.H{})
}

// resolveUser resolves the member identity, defaulting to deny when no
// resolver is wired (nil resolver → (zero, false, nil) → 401).
func (a *Api) resolveUser(c *gin.Context) (svcpassword.User, bool, error) {
	if a.users == nil {
		return svcpassword.User{}, false, nil
	}
	return a.users.ResolveUser(c)
}

// passwordRequest is the PUT body (v11 old_password/new_password
// require|string — no unknown-key rejection).
type passwordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

// bindPasswordRequest decodes the request body: a wrong JSON type, a body
// over maxBodyBytes, a trailing second JSON document or a missing/empty
// old_password/new_password are all validation_failed. Unknown keys are
// ignored, exactly like v11's require|string validate (no array_diff_key).
func bindPasswordRequest(c *gin.Context) (*passwordRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	var req passwordRequest
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	// Reject a second JSON value / trailing garbage.
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("password: trailing data")
	}
	if req.OldPassword == "" || req.NewPassword == "" {
		return nil, errors.New("password: missing required field")
	}
	return &req, nil
}

// writeServiceError maps a service error to (HTTP status, machine code). A
// known sentinel maps 1:1 (429 + Retry-After for too_many_requests); anything
// unrecognised is internal_error (500) and never echoes the underlying error
// text.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := svcpassword.Code(err)
	switch code {
	case svcpassword.CodeTooManyRequests:
		// v11 fail-closed: Retry-After = window (900). The service collapses
		// Valkey-down and window-exhausted into the same sentinel without the
		// remaining TTL, so the full window is used (exact for the fail-closed
		// path, conservative upper bound + v11 ttl() fallback otherwise).
		c.Header("Retry-After", strconv.Itoa(svcpassword.RateLimitWindow))
		a.writeError(c, http.StatusTooManyRequests, code)
	case svcpassword.CodeOldPasswordIncorrect, svcpassword.CodePasswordTooWeak, svcpassword.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, code)
	default:
		a.writeError(c, http.StatusInternalServerError, codeInternalError)
	}
}

// writeDependencyError writes the 503 dependency_unavailable envelope with the
// v11 Retry-After (used for the member-resolver token-store failure).
func (a *Api) writeDependencyError(c *gin.Context) {
	c.Header("Retry-After", strconv.Itoa(dependencyRetryAfterSeconds))
	a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavail)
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
	case "unauthenticated":
		return "请先登录"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	case "dependency_unavailable":
		return "依赖服务暂时不可用，请稍后重试"
	case svcpassword.CodeOldPasswordIncorrect:
		return "原密码不正确"
	case svcpassword.CodePasswordTooWeak:
		return "密码强度不足，至少 8 位且需同时包含字母和数字"
	case svcpassword.CodeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	default:
		return "内部错误"
	}
}
