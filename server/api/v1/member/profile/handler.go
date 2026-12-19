// Package profile is the HTTP adapter for the D08 frontend member profile
// edit endpoint (v11 app/api/controller/User.php updateProfile,
// app/api/route/route.php:265, reference/raw/trace.tsv V07373):
//
//	PUT /api/user/profile
//
// It maps the already-implemented server/service/member/profileedit slice
// (Service.UpdateProfile, service.go:88 — the v11 UserProfileService::
// updateProfile equivalent) onto HTTP. The adapter only performs the v11
// controller-level duties: resolve the authenticated member identity
// (bearerAuth), decode the JSON body into the free-form key/value map the
// service validates, delegate to the service, and emit the v11 front-end
// envelope {"status":"ok","data":{},"trace_id":"…"} /
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
// (gva.md 信封口径; the admin-side GVA envelope belongs to the cmsadmin
// adapter, not here).
//
// The service owns every validation rule — the adapter never re-implements
// them. v11 updateProfile accepts only the top-level keys nick_name / qq /
// email / phone / question / answer (密保问答); any unknown key, a nickname
// over 30 runes or with invisible/control characters, a malformed email, a
// non-5..15-digit qq or a non-5..20-digit phone is validation_failed (422).
// The question/answer pair must be submitted together (a bare non-empty
// question is a half submission → 422); an empty string clears a field; a
// request that validates to zero attributes (e.g. a bare question with a blank
// answer, the v10 user_info_panel default) is a successful no-op that never
// touches the store. Login `name` is never modified.
//
// Error mapping (reference/raw/errors.tsv):
//
//	validation_failed       422   (unknown key / format violation / bad body)
//	unauthenticated         401   (adapter auth gate)
//	dependency_unavailable  503   (store failure; Retry-After: 3)
//
// Authentication: the endpoint is bearerAuth (v11 route-level UserAuth
// middleware). The adapter never parses the token itself: the integrator
// injects a UserResolver (member token store + three-state re-check) and
// mounts InitRouter on the /api group with the member-auth middleware
// upstream. A nil resolver denies every request (401); a resolver error
// (token-store failure) and a store failure both map to 503
// dependency_unavailable.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the concrete member-auth UserResolver wiring (member
// token store + auth.Service.ResolveUser mapped to profileedit.User), the
// production GORM user-table Store adapter (profileedit.Store, with the
// updated_at stamping) and the group/access sources the Summary half needs —
// all injected by the integrator. InitRouter exposes the route group for
// mounting and tests; this file does not register routes into the global
// router (shared wiring stays with the integrator).
package profile

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profileedit"
	"github.com/gin-gonic/gin"
)

// Endpoint path (v11 app/api/route/route.php:265).
const UpdateProfilePath = "/api/user/profile"

// maxBodyBytes bounds the JSON request body. The real payload is a handful of
// short strings, so anything near this bound is already garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// dependencyRetryAfterSeconds is the v11 Retry-After for dependency_unavailable
// (a token-store failure during member resolution or a profile-store failure
// are both access-control/persistence dependency failures; the same value the
// sibling member adapters use).
const dependencyRetryAfterSeconds = 3

// Machine codes this adapter emits directly. The service owns
// validation_failed (via profileedit.Code) and the store-failure path is
// mapped to dependency_unavailable here.
const (
	codeValidationFailed      = "validation_failed"
	codeUnauthenticated       = "unauthenticated"
	codeDependencyUnavailable = "dependency_unavailable"
)

// Service is the minimal slice of profileedit.Service this adapter needs. A
// concrete *profileedit.Service satisfies it; exposing only UpdateProfile
// keeps the adapter structurally unable to reach the Summary (read) half.
type Service interface {
	UpdateProfile(ctx context.Context, u profileedit.User, data map[string]any) error
}

// UserResolver resolves the authenticated member identity for a bearer-auth
// request (v11 UserAuthService::resolveRequestUser + the already-loaded User
// model). A valid member session yields (user, true, nil) — only user.ID is
// consumed by UpdateProfile; an absent/invalid/expired token or a
// pending/banned member yields (zero, false, nil) → 401; only a token-store
// failure returns a non-nil error → 503 dependency_unavailable. The concrete
// resolver is wired by the integrator.
type UserResolver interface {
	ResolveUser(c *gin.Context) (u profileedit.User, ok bool, err error)
}

// Api is the HTTP adapter for PUT /api/user/profile.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc is a programming error and panics immediately — the endpoint is
// never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("profile: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the endpoint onto the given router group. The caller owns
// the group prefix (normally /api) and any upstream middleware (the bearer
// token extraction + member resolution is the integrator's wiring); this
// adapter performs the resolution through its UserResolver, never by parsing
// the Authorization header itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.PUT("user/profile", api.UpdateProfile)
}

// UpdateProfile handles PUT /api/user/profile (V07373). It resolves the member
// (401 for a guest, 503 for a resolver/token-store failure), decodes the body
// into the key/value map the service validates (422 for a non-object or
// malformed body), delegates to the service, and maps validation failures to
// 422 and a store failure to 503 dependency_unavailable. Success returns an
// empty data object (v11 ApiResponse::ok((object) [], traceId)).
func (a *Api) UpdateProfile(c *gin.Context) {
	u, ok, err := a.resolveUser(c)
	if err != nil {
		a.writeDependencyError(c)
		return
	}
	if !ok || u.ID == 0 {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return
	}

	body, ok := a.bindBody(c)
	if !ok {
		return
	}

	if err := a.svc.UpdateProfile(c.Request.Context(), u, body); err != nil {
		a.writeServiceError(c, err)
		return
	}

	// v11 ApiResponse::ok((object) [], traceId) — an empty data object.
	a.writeOK(c, gin.H{})
}

// resolveUser resolves the member identity, defaulting to deny when no
// resolver is wired (nil resolver → (zero, false, nil) → 401).
func (a *Api) resolveUser(c *gin.Context) (profileedit.User, bool, error) {
	if a.users == nil {
		return profileedit.User{}, false, nil
	}
	return a.users.ResolveUser(c)
}

// bindBody decodes the JSON request body into the free-form key/value map the
// service validates. A malformed JSON body, a body over maxBodyBytes, trailing
// data or a non-object top-level value (array / string / number / boolean) is
// validation_failed (422), mirroring the v11 (array) $request->put() result
// whose cast of a scalar/array yields a non-allowed key 0..n. A JSON "null"
// body and an empty/whitespace-only body decode to the empty map — v11
// json_decode on an empty string or null casts to [] and updateProfile then
// validates to zero attributes, a successful no-op.
func (a *Api) bindBody(c *gin.Context) (map[string]any, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.writeValidationFailed(c)
		return nil, false
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, true
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeValidationFailed(c)
		return nil, false
	}
	if raw == nil {
		raw = map[string]any{}
	}
	return raw, true
}

// writeServiceError maps a service error to (HTTP status, machine code). A
// validation failure is 422; anything else (the only other path is a
// profile-store failure) is 503 dependency_unavailable and never echoes the
// underlying error text.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := profileedit.Code(err); code == profileedit.CodeValidationFailed {
		a.writeError(c, http.StatusUnprocessableEntity, code)
		return
	}
	a.writeDependencyError(c)
}

// writeValidationFailed writes the 422 validation_failed envelope.
func (a *Api) writeValidationFailed(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
}

// writeDependencyError writes the 503 dependency_unavailable envelope with the
// v11 Retry-After (used for the member-resolver token-store failure and the
// profile-store failure).
func (a *Api) writeDependencyError(c *gin.Context) {
	c.Header("Retry-After", strconv.Itoa(dependencyRetryAfterSeconds))
	a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable)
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
func (a *Api) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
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
	case codeValidationFailed:
		return "参数校验失败"
	case codeUnauthenticated:
		return "请先登录"
	case codeDependencyUnavailable:
		return "依赖服务暂时不可用，请稍后重试"
	default:
		return "内部错误"
	}
}
