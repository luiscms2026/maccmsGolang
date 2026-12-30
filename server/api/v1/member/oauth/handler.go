// Package oauth is the HTTP adapter for the D08 third-party login (OAuth) and
// explicit binding endpoints (v11 app/api/controller/OAuth.php and
// app/api/controller/UserOAuth.php, route.php:534-539). It maps the
// already-implemented server/service/member/oauth slice (OAuthLoginService /
// OAuthBindingService equivalents) onto HTTP:
//
//	GET    /api/oauth/providers                — available providers (no credentials)
//	GET    /api/oauth/{provider}/authorize     — authorize URL + one-time state
//	GET    /api/oauth/{provider}/callback      — login/callback (state gate, openid race, email-conflict)
//	GET    /api/user/oauth-bindings            — the member's own bindings
//	POST   /api/user/oauth-bindings            — explicit bind (logged in)
//	DELETE /api/user/oauth-bindings/{id}       — unbind (logged in)
//
// The adapter only performs the v11 controller-level duties: parse the path/
// query/body shapes, resolve the authenticated member identity (bearerAuth),
// delegate to the service, and emit the v11 front-end envelope
// {"status":"ok","data":…,"trace_id":"…"} / {"status":"error","error":"<code>",
// "message":"<本地化>","trace_id":"…"} (gva.md 信封口径; the admin-side GVA
// envelope belongs to the cmsadmin adapter, not here).
//
// Authentication: providers/authorize/callback are anonymous (v11 OAuth.php
// carries no UserAuth middleware — callback is the browser's third-party
// redirect landing, it never bears our Authorization header); the three
// /api/user/oauth-bindings endpoints require the member bearer token. The
// adapter never parses the token itself: the integrator injects a UserResolver
// (member token store + three-state re-check) and mounts InitRouter on the
// /api group with the member-auth middleware upstream. A nil resolver denies
// every authenticated request (401); a resolver error (token store failure) is
// a dependency failure and maps to 503 dependency_unavailable.
//
// Error mapping (v11 ErrorCode.php state-mapping rows):
//
//	oauth_provider_unsupported      422
//	oauth_state_invalid             422
//	oauth_exchange_failed           422
//	oauth_last_binding_protected    422
//	oauth_bind_required             409
//	oauth_binding_duplicate         409
//	user_registration_disabled      403
//	not_found                       404
//	dependency_unavailable          503 (Retry-After: 3)
//
// Dependency failure: v11 OAuthStateStore maps a Valkey outage during state
// create/consume to ErrorCode::DependencyUnavailable (503 + Retry-After: 3).
// The service (server/service/member/oauth) passes a StateStore error through
// unchanged, so the integrator MUST wire the one-time state store through
// WrapStateStore; the adapter then recognises it with errors.Is and emits 503
// dependency_unavailable instead of 500 internal_error.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the member-auth UserResolver concrete wiring (member
// token store + auth.Service.ResolveUser), the per-provider drivers and the
// SSRF-guarded HTTP client, the Valkey-backed state store, the GORM user/
// user_oauth store and the site.url-derived redirect URI — all injected by the
// integrator. One inherited boundary (S0801, service-level): a freshly inserted
// binding is returned by service.Bind with an empty CreatedAt, so
// POST /api/user/oauth-bindings reports created_at as "" until the production
// GORM adapter fills it; the adapter only passes the value through and never
// fabricates a timestamp.
package oauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	svcoauth "github.com/flipped-aurora/gin-vue-admin/server/service/member/oauth"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:534-539).
const (
	ProvidersPath = "/api/oauth/providers"
	AuthorizePath = "/api/oauth/:provider/authorize"
	CallbackPath  = "/api/oauth/:provider/callback"
	BindingsPath  = "/api/user/oauth-bindings"
	BindingPath   = "/api/user/oauth-bindings/:id"
)

// Member page cookie names (v11 MemberPageCookie): the HttpOnly page token and
// the theme-script-readable token, both carrying the same member token value.
const (
	pageCookieName   = "cmsai_user_token"
	scriptCookieName = "mac_user_token"
)

// Browser-navigation redirect targets (v11 OAuthCallbackRedirect: success →
// /user/index, failure → /user/login?oauth_error=<code>).
const (
	loginRedirectPath = "/user/index"
	loginErrorPath    = "/user/login"
)

// dependencyRetryAfterSeconds is the v11 Retry-After for dependency_unavailable
// (OAuthStateStore::create/consume use Retry-After: 3).
const dependencyRetryAfterSeconds = 3

// maxBindingBodyBytes bounds the JSON request body of POST bindings. The real
// payload is three small strings; the limit stops an unbounded read.
const maxBindingBodyBytes = 1 << 20 // 1 MiB

// Machine codes this adapter emits directly (validation_failed, unauthenticated,
// not_found, dependency_unavailable, internal_error). The oauth-* codes are
// owned by the service and mapped through svcoauth.Code.
const (
	codeValidationFailed  = "validation_failed"
	codeUnauthenticated   = "unauthenticated"
	codeNotFound          = svcoauth.CodeNotFound
	codeDependencyUnavail = "dependency_unavailable"
	codeInternalError     = "internal_error"
)

// providerRe mirrors the v11 route pattern ['provider' => '[a-z]{1,20}']: a
// path/body provider value outside this shape is treated as a route non-match
// (404), while a well-shaped-but-unimplemented value is the service's
// oauth_provider_unsupported (422). The two checks are independent (v11 Q4).
var providerRe = regexp.MustCompile(`^[a-z]{1,20}$`)

// ErrDependencyUnavailable is the sentinel the adapter maps to 503
// dependency_unavailable + Retry-After: 3. The service surfaces StateStore
// failures verbatim, so the integrator wraps the one-time state store with
// WrapStateStore to attach this sentinel (v11 OAuthStateStore turns a Valkey
// outage into ErrorCode::DependencyUnavailable).
var ErrDependencyUnavailable = errors.New("oauth: dependency unavailable")

// WrapStateStore wraps a svcoauth.StateStore so that any Create/Consume failure
// carries ErrDependencyUnavailable (errors.Is). The integrator must wire the
// real Valkey-backed state store through this wrapper; otherwise a state-store
// outage inside authorize/callback/bind would surface as 500 internal_error
// instead of the v11 503 dependency_unavailable + Retry-After: 3.
func WrapStateStore(s svcoauth.StateStore) svcoauth.StateStore {
	return &dependencyStateStore{inner: s}
}

type dependencyStateStore struct {
	inner svcoauth.StateStore
}

func (d *dependencyStateStore) Create(ctx context.Context, provider string) (string, error) {
	if d.inner == nil {
		return "", fmt.Errorf("%w: oauth state store not configured", ErrDependencyUnavailable)
	}
	state, err := d.inner.Create(ctx, provider)
	if err != nil {
		return "", fmt.Errorf("%w: create oauth state: %v", ErrDependencyUnavailable, err)
	}
	return state, nil
}

func (d *dependencyStateStore) Consume(ctx context.Context, state string) (string, bool, error) {
	if d.inner == nil {
		return "", false, fmt.Errorf("%w: oauth state store not configured", ErrDependencyUnavailable)
	}
	provider, ok, err := d.inner.Consume(ctx, state)
	if err != nil {
		return "", false, fmt.Errorf("%w: consume oauth state: %v", ErrDependencyUnavailable, err)
	}
	return provider, ok, nil
}

// Service is the minimal slice of oauth.Service this adapter needs. A concrete
// *svcoauth.Service satisfies it; exposing only these methods keeps the adapter
// structurally unable to reach anything beyond the front-end login/binding
// surface.
type Service interface {
	AvailableProviders() []string
	Authorize(ctx context.Context, provider string) (svcoauth.AuthorizeOut, error)
	Callback(ctx context.Context, provider, code, state, ip string) (svcoauth.CallbackOut, error)
	Bind(ctx context.Context, u svcoauth.User, provider, code, state string) (svcoauth.BindingOut, error)
	List(ctx context.Context, u svcoauth.User) ([]svcoauth.BindingOut, error)
	Unbind(ctx context.Context, u svcoauth.User, id uint64) error
}

// UserResolver resolves the authenticated member identity for a bearer-auth
// request (v11 UserAuthService::resolveRequestUser). A valid member session
// yields (uid, true, nil); an absent/invalid/expired token or a pending/banned
// member yields (0, false, nil) → 401; only a token-store failure returns a
// non-nil error → 503 dependency_unavailable (conventions.md: member token
// revocation / transport RedisException is an access-control dependency
// failure). The concrete resolver is wired by the integrator.
type UserResolver interface {
	ResolveUser(c *gin.Context) (uid uint32, ok bool, err error)
}

// Api is the HTTP adapter for all six oauth/binding endpoints.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every authenticated
// request (401); a nil svc is a programming error and panics immediately — the
// endpoints are never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("oauth: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the six endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware; this
// adapter performs no token parsing of its own. The three binding endpoints
// must be mounted behind the member-auth middleware by the integrator.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("oauth/providers", api.Providers)
	group.GET("oauth/:provider/authorize", api.Authorize)
	group.GET("oauth/:provider/callback", api.Callback)
	group.GET("user/oauth-bindings", api.ListBindings)
	group.POST("user/oauth-bindings", api.CreateBinding)
	group.DELETE("user/oauth-bindings/:id", api.DeleteBinding)
}

// Providers handles GET /api/oauth/providers: the currently-advertised provider
// names (v11 availableProviders). Never any credential.
func (a *Api) Providers(c *gin.Context) {
	a.writeOK(c, gin.H{"providers": a.svc.AvailableProviders()})
}

// Authorize handles GET /api/oauth/{provider}/authorize: a well-shaped provider
// is delegated to the service, which creates the one-time state and builds the
// authorize URL.
func (a *Api) Authorize(c *gin.Context) {
	provider := c.Param("provider")
	if !providerRe.MatchString(provider) {
		a.writeError(c, http.StatusNotFound, codeNotFound)
		return
	}
	out, err := a.svc.Authorize(c.Request.Context(), provider)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	if isBrowserNavigation(c) && c.Query("mode") == "page" {
		c.Redirect(http.StatusFound, out.AuthorizeURL)
		return
	}
	a.writeOK(c, gin.H{"authorize_url": out.AuthorizeURL, "state": out.State})
}

// Callback handles GET /api/oauth/{provider}/callback?code=&state=. It validates
// the required query shape, delegates to the service (state gate, openid unique
// first-login race, email-conflict guidance) and then either emits the JSON
// envelope or — for a browser whole-page navigation (Accept: text/html, no
// X-Requested-With) — a 302 to /user/index with the member cookies, or to
// /user/login?oauth_error=<code> on failure (v11 OAuthCallbackRedirect).
func (a *Api) Callback(c *gin.Context) {
	provider := c.Param("provider")
	if !providerRe.MatchString(provider) {
		// Route non-match (v11 router pattern): plain 404, not a redirect.
		a.writeError(c, http.StatusNotFound, codeNotFound)
		return
	}
	browser := isBrowserNavigation(c)

	code := c.Query("code")
	state := c.Query("state")
	if code == "" || state == "" {
		a.finishCallbackError(c, browser, http.StatusUnprocessableEntity, codeValidationFailed)
		return
	}

	out, err := a.svc.Callback(c.Request.Context(), provider, code, state, c.ClientIP())
	if err != nil {
		httpStatus, machine := a.serviceError(err)
		a.finishCallbackError(c, browser, httpStatus, machine)
		return
	}
	a.finishCallbackSuccess(c, browser, out)
}

// ListBindings handles GET /api/user/oauth-bindings: the member's own bindings
// (v11 OAuthBindingService::list, ascending id), mapped to the snake_case
// OauthBindingItem shape (id + provider + created_at).
func (a *Api) ListBindings(c *gin.Context) {
	uid, ok, err := a.resolveUser(c)
	if err != nil {
		a.writeDependencyError(c)
		return
	}
	if !ok {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return
	}

	items, err := a.svc.List(c.Request.Context(), svcoauth.User{ID: uid})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]bindingItem, 0, len(items))
	for _, b := range items {
		out = append(out, bindingItem{ID: b.ID, Provider: b.Provider, CreatedAt: b.CreatedAt})
	}
	a.writeOK(c, gin.H{"items": out})
}

// CreateBinding handles POST /api/user/oauth-bindings: explicit bind of a
// completed third-party authorization to the logged-in member.
func (a *Api) CreateBinding(c *gin.Context) {
	uid, ok, err := a.resolveUser(c)
	if err != nil {
		a.writeDependencyError(c)
		return
	}
	if !ok {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return
	}

	req, err := bindBindingRequest(c)
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return
	}

	out, err := a.svc.Bind(c.Request.Context(), svcoauth.User{ID: uid}, req.Provider, req.Code, req.State)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"id": out.ID, "provider": out.Provider, "created_at": out.CreatedAt})
}

// DeleteBinding handles DELETE /api/user/oauth-bindings/{id}: unbind. Success is
// 204 no content (v11 ApiResponse::noContent).
func (a *Api) DeleteBinding(c *gin.Context) {
	raw := c.Param("id")
	// v11 checks the '\d+' route pattern before the UserAuth middleware: a
	// non-digit {id} is a route non-match (404) independent of auth. A digit
	// string of any length matches the route, so auth still runs first; an id
	// that overflows uint64 is then, after auth, not_found (no binding row can
	// hold it) — the same ordering as ThinkPHP's pattern → UserAuth → controller.
	if !bindingIDShape(raw) {
		a.writeError(c, http.StatusNotFound, codeNotFound)
		return
	}

	uid, ok, err := a.resolveUser(c)
	if err != nil {
		a.writeDependencyError(c)
		return
	}
	if !ok {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return
	}

	id, ok := parseBindingID(raw)
	if !ok {
		a.writeError(c, http.StatusNotFound, codeNotFound)
		return
	}

	if err := a.svc.Unbind(c.Request.Context(), svcoauth.User{ID: uid}, id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeNoContent(c)
}

// resolveUser resolves the member identity, defaulting to deny when no resolver
// is wired (nil resolver → (0,false,nil) → 401).
func (a *Api) resolveUser(c *gin.Context) (uint32, bool, error) {
	if a.users == nil {
		return 0, false, nil
	}
	return a.users.ResolveUser(c)
}

// bindingIDShape reports whether the {id} path segment matches the v11 route
// pattern '\d+' (one or more ASCII digits). It is the route non-match check
// only; whether the digits actually parse into a uint64 is decided after auth.
func bindingIDShape(raw string) bool {
	if raw == "" {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return false
		}
	}
	return true
}

// parseBindingID parses an already shape-valid {id} into a uint64. It returns
// ok=false only when the digit string overflows uint64 (no binding can hold it),
// which the caller reports as not_found after auth.
func parseBindingID(raw string) (uint64, bool) {
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// isBrowserNavigation mirrors v11 OAuth::isBrowserNavigation: Accept contains
// "text/html" (case-insensitive) and there is no X-Requested-With header
// (fetch/XHR always set one; a bare address-bar/third-party redirect does not).
func isBrowserNavigation(c *gin.Context) bool {
	accept := c.GetHeader("Accept")
	xhr := c.GetHeader("X-Requested-With")
	return strings.Contains(strings.ToLower(accept), "text/html") && xhr == ""
}

// finishCallbackSuccess emits the callback success: a 302 to /user/index with
// both member cookies for a browser navigation, otherwise the JSON envelope
// with the HttpOnly page cookie (v11 OAuth::callback / OAuthCallbackRedirect).
func (a *Api) finishCallbackSuccess(c *gin.Context, browser bool, out svcoauth.CallbackOut) {
	if browser {
		tid := traceID(c)
		c.Header("X-Trace-Id", tid)
		a.setMemberCookies(c, out.Token, out.ExpiresIn, true)
		c.Redirect(http.StatusFound, loginRedirectPath)
		return
	}
	a.setMemberCookies(c, out.Token, out.ExpiresIn, false)
	a.writeOK(c, gin.H{
		"status":     out.Status,
		"created":    out.Created,
		"token":      out.Token,
		"expires_in": out.ExpiresIn,
	})
}

// finishCallbackError emits the callback failure: a 302 to
// /user/login?oauth_error=<code> for a browser navigation, otherwise the JSON
// error envelope. Mirroring v11 OAuthCallbackRedirect, only ApiException/
// ValidateException failures (the known machine codes) become a 302; a genuine
// internal failure (500) propagates as the JSON error envelope, never a
// redirect.
func (a *Api) finishCallbackError(c *gin.Context, browser bool, httpStatus int, machine string) {
	tid := traceID(c)
	if browser {
		if httpStatus == http.StatusInternalServerError {
			a.writeErrorTrace(c, httpStatus, machine, tid)
			return
		}
		// v11 OAuthCallbackRedirect::toLogin is a bare 302 — no Retry-After on a
		// redirect, even for dependency_unavailable.
		c.Header("X-Trace-Id", tid)
		c.Redirect(http.StatusFound, loginErrorPath+"?oauth_error="+url.QueryEscape(machine))
		return
	}
	if httpStatus == http.StatusServiceUnavailable {
		c.Header("Retry-After", strconv.Itoa(dependencyRetryAfterSeconds))
	}
	a.writeErrorTrace(c, httpStatus, machine, tid)
}

// setMemberCookies writes the member page token (always) and, when script is
// true, the theme-script-readable token (v11 MemberPageCookie::issue /
// issueScriptToken): Path=/, SameSite=Lax, HttpOnly for the page token only,
// Secure only when the request is TLS, MaxAge = the token expires_in.
func (a *Api) setMemberCookies(c *gin.Context, token string, expiresIn int, script bool) {
	if token == "" {
		return
	}
	secure := c.Request.TLS != nil
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     pageCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   expiresIn,
		Secure:   secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	if script {
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     scriptCookieName,
			Value:    token,
			Path:     "/",
			MaxAge:   expiresIn,
			Secure:   secure,
			HttpOnly: false,
			SameSite: http.SameSiteLaxMode,
		})
	}
}

// serviceError maps a service error to (HTTP status, machine code). A wrapped
// StateStore outage (ErrDependencyUnavailable) maps to 503 first; known oauth-*
// sentinels map 1:1; anything unrecognised is internal_error (500) and never
// echoes the underlying error text.
func (a *Api) serviceError(err error) (int, string) {
	if errors.Is(err, ErrDependencyUnavailable) {
		return http.StatusServiceUnavailable, codeDependencyUnavail
	}
	if code := svcoauth.Code(err); code != "" {
		return statusFor(code), code
	}
	return http.StatusInternalServerError, codeInternalError
}

// writeServiceError writes the error envelope for a service error, adding the
// v11 Retry-After header for a dependency failure (503).
func (a *Api) writeServiceError(c *gin.Context, err error) {
	httpStatus, machine := a.serviceError(err)
	if httpStatus == http.StatusServiceUnavailable {
		c.Header("Retry-After", strconv.Itoa(dependencyRetryAfterSeconds))
	}
	a.writeError(c, httpStatus, machine)
}

// writeDependencyError writes the 503 dependency_unavailable envelope with the
// v11 Retry-After (used for the member-resolver token-store failure).
func (a *Api) writeDependencyError(c *gin.Context) {
	c.Header("Retry-After", strconv.Itoa(dependencyRetryAfterSeconds))
	a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavail)
}

// bindingItem is the snake_case JSON shape of a user_oauth binding returned by
// the list endpoint (v11 OauthBindingItem: id + provider + created_at). It
// exists because svcoauth.BindingOut carries no json tags — putting it on the
// wire verbatim would leak Go field names (ID/Provider/CreatedAt) instead of
// the contract's id/provider/created_at.
type bindingItem struct {
	ID        uint64 `json:"id"`
	Provider  string `json:"provider"`
	CreatedAt string `json:"created_at"`
}

// bindingRequest is the POST /api/user/oauth-bindings body (v11 UserOAuth::
// create validate provider/code/state require|string — no unknown-key
// rejection, matching OauthBindingCreateRequest's absent
// additionalProperties:false).
type bindingRequest struct {
	Provider string `json:"provider"`
	Code     string `json:"code"`
	State    string `json:"state"`
}

// bindBindingRequest decodes the request body: a wrong JSON type, a body over
// maxBindingBodyBytes, a trailing second JSON document or a missing/empty
// provider/code/state are all 422 validation_failed. Unknown keys are ignored,
// exactly like v11's require|string validate (no array_diff_key here).
func bindBindingRequest(c *gin.Context) (*bindingRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBindingBodyBytes)
	var req bindingRequest
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	// Reject a second JSON value / trailing garbage.
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("oauth: trailing data")
	}
	if req.Provider == "" || req.Code == "" || req.State == "" {
		return nil, errors.New("oauth: missing required field")
	}
	return &req, nil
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

// writeNoContent emits a 204 with the X-Trace-Id response header (v11
// ApiResponse::noContent).
func (a *Api) writeNoContent(c *gin.Context) {
	c.Header("X-Trace-Id", traceID(c))
	c.Status(http.StatusNoContent)
}

// writeError emits the front-end failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string) {
	a.writeErrorTrace(c, httpStatus, code, traceID(c))
}

// writeErrorTrace is writeError with a caller-provided trace id, so a single
// response (e.g. a browser 302) carries exactly one id.
func (a *Api) writeErrorTrace(c *gin.Context, httpStatus int, code, tid string) {
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}

// statusFor maps a machine code to its v11 HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case svcoauth.CodeProviderUnsupported, svcoauth.CodeStateInvalid,
		svcoauth.CodeExchangeFailed, svcoauth.CodeLastBindingProtected:
		return http.StatusUnprocessableEntity
	case svcoauth.CodeBindRequired, svcoauth.CodeBindingDuplicate:
		return http.StatusConflict
	case svcoauth.CodeRegistrationDisabled:
		return http.StatusForbidden
	case svcoauth.CodeNotFound:
		return http.StatusNotFound
	case codeDependencyUnavail:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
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
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	case "dependency_unavailable":
		return "依赖服务暂时不可用，请稍后重试"
	case svcoauth.CodeProviderUnsupported:
		return "该第三方登录方式暂不支持"
	case svcoauth.CodeStateInvalid:
		return "登录状态已失效或不合法，请重新发起登录"
	case svcoauth.CodeExchangeFailed:
		return "第三方授权码换取失败或已过期，请重新登录"
	case svcoauth.CodeBindRequired:
		return "该邮箱已注册，请先登录后在账号设置中绑定"
	case svcoauth.CodeBindingDuplicate:
		return "该第三方账号已绑定其它会员"
	case svcoauth.CodeLastBindingProtected:
		return "这是当前唯一的登录方式，无法解绑，请先设置密码"
	case svcoauth.CodeRegistrationDisabled:
		return "会员注册功能已被站长关闭"
	default:
		return "内部错误"
	}
}
