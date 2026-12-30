// Package auth is the HTTP adapter for the D08 frontend member authentication
// endpoints (v11 app/api/controller/Auth.php register/login/logout/me/
// registerCheck, app/api/route/route.php:26-29,34,
// reference/raw/trace.tsv V06301/V06586/V06731/V06788/V06905):
//
//	POST /api/auth/register         — account-password registration (V06301)
//	POST /api/auth/login            — credential login (V06586)
//	POST /api/auth/logout           — bearer-auth logout (V06731)
//	GET  /api/auth/me               — bearer-auth current member (V06788)
//	POST /api/auth/register/check   — name/email availability + captcha (V06905)
//
// The business rules live in the already-implemented service slices
// server/service/member/registration (Register — the registration gate /
// validation / review-status slice), server/service/member/auth (Login /
// Logout / ResolveUser — the credential-token lifecycle slice),
// server/service/member/authlimit (the login fixed-window limiter) and
// server/service/member/profileedit (Summary — the /me extension envelope).
// This adapter only performs the v11 controller-level duties: shape-validate
// the JSON body (require|string|max:N exactly as the v11 Auth validate rules),
// resolve the authenticated member identity (bearerAuth), delegate to the
// services, and emit the v11 frontend envelope
// {"status":"ok","data":…,"trace_id":"…"} / {"status":"error","error":"<code>",
// "message":"<本地化>","trace_id":"…"} (gva.md 信封口径).
//
// Error mapping (v11 ErrorCode.php state-mapping rows, errors.tsv):
//
//	invalid_credentials               401
//	unauthenticated                   401
//	user_registration_disabled        403
//	captcha_service_unavailable       503
//	dependency_unavailable            503 (Retry-After: 3)
//	too_many_requests                 429 (Retry-After: limiter window)
//	user_register_ip_daily_limit_exceeded 429
//	captcha_invalid / validation_failed / user_name_duplicate /
//	user_email_duplicate / user_phone_duplicate / word_filter_rejected /
//	password_too_weak / sms_verify_code_invalid / mail_verify_code_invalid /
//	email_host_not_allowed            all 422
//
// Success shapes (v11 Auth::register/login/me + UserAuthService::issueToken):
//
//	register  {"status":"ok","data":{"token":"<64-hex>","expires_in":7200},…}
//	          (reg_status=false → data={"pending":true}, no token)
//	login     {"status":"ok","data":{"token":"<64-hex>","expires_in":7200,"user":{id,name,email}},…}
//	logout    {"status":"ok","data":{},…}
//	me        {"status":"ok","data":{id,name,nick_name,qq,email,phone,
//	          primary_group,groups,vip_end_at,points,invite_code,portrait,
//	          portrait_thumb},…}
//	check     {"status":"ok","data":{},…}
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the member-auth bearer middleware (token extraction +
// auth.Service.ResolveUser three-state re-check), the production GORM user-table
// adapters, the Valkey token store / fixed-window counter, the graphic-captcha
// store, the bcrypt hasher, invite resolution (server/service/member/invite),
// points granting, notification, the register strict_rate_limit limiter and the
// POST /api/auth/register/code (V06972) endpoint (blocked on the 12-notify
// stub). This file does not register routes into the global router (shared
// wiring stays with the integrator); InitRouter exposes the route group for
// mounting and tests.
//
// Recorded differences from v11 (see the login/register notes):
//   - login rate limiting runs through the injected authlimit limiter with the
//     account dimension keyed by sha256(lowercase(normalized name)) (userID=0),
//     because auth.Service.Login performs the account lookup internally and
//     does not expose the resolved id; v11 keys the account dimension by the
//     member id. The name is trimmed before both Check and OnSuccess (the same
//     strings.Trim(name, phpTrimChars) auth.Service.Login applies), so padded
//     variants of one name cannot split the account buckets. The limiter is
//     optional (nil = no rate limiting, login still works).
//   - the strict-mode limiter cleanup (OnSuccess) runs after auth.Service.Login
//     has already issued the token, so a counter-backend failure during cleanup
//     surfaces 429 with the token already written (v11 clears the dimensions
//     before issuing the token). A successful login otherwise matches v11.
//   - invite_code / uid in the register body are accepted but not processed:
//     invite resolution is a separate slice (server/service/member/invite) and
//     registration.Request carries no invite fields.
package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	svcauth "github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/authlimit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profileedit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/registration"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:26-29,34).
const (
	RegisterPath      = "/api/auth/register"
	LoginPath         = "/api/auth/login"
	LogoutPath        = "/api/auth/logout"
	MePath            = "/api/auth/me"
	RegisterCheckPath = "/api/auth/register/check"
)

// maxBodyBytes bounds the JSON request body. The real payload is a handful of
// short strings, so anything near this bound is already garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// dependencyRetryAfterSeconds is the v11 Retry-After for dependency_unavailable
// (a token-store failure during member resolution / logout / summary is an
// access-control dependency failure; the same value the sibling member
// adapters use).
const dependencyRetryAfterSeconds = 3

// v11 machine codes (reference/raw/errors.tsv). The service packages' Code()
// functions return exactly these strings, so the adapter maps them 1:1.
const (
	codeValidationFailed                 = "validation_failed"
	codeUnauthenticated                  = "unauthenticated"
	codeInvalidCredentials               = "invalid_credentials"
	codeCaptchaInvalid                   = "captcha_invalid"
	codeCaptchaServiceUnavailable        = "captcha_service_unavailable"
	codeTooManyRequests                  = "too_many_requests"
	codeUserNameDuplicate                = "user_name_duplicate"
	codeUserEmailDuplicate               = "user_email_duplicate"
	codeUserPhoneDuplicate               = "user_phone_duplicate"
	codeUserRegistrationDisabled         = "user_registration_disabled"
	codeUserRegisterIpDailyLimitExceeded = "user_register_ip_daily_limit_exceeded"
	codeWordFilterRejected               = "word_filter_rejected"
	codePasswordTooWeak                  = "password_too_weak"
	codeSmsVerifyCodeInvalid             = "sms_verify_code_invalid"
	codeMailVerifyCodeInvalid            = "mail_verify_code_invalid"
	codeEmailHostNotAllowed              = "email_host_not_allowed"
	codeDependencyUnavailable            = "dependency_unavailable"
	codeInternalError                    = "internal_error"
)

// RegisterService is the minimal slice of registration.Service this adapter
// needs for /api/auth/register. A concrete *registration.Service satisfies it.
type RegisterService interface {
	Register(ctx context.Context, req registration.Request) (*registration.Result, error)
}

// TokenIssuer mints the 64-hex token for a just-registered active account
// (v11 UserAuthService::issueToken: bin2hex(random_bytes(32)) + token store +
// reverse index). The auth slice performs the same work inside Login but does
// not expose it standalone; the integrator wires a small adapter over the
// member token store (e.g. a public Issue method on *member/auth.Service). A
// nil issuer is a programming error — /register cannot sign in without it.
type TokenIssuer interface {
	Issue(ctx context.Context, userID uint32) (token string, expiresIn int, err error)
}

// LoginService is the minimal slice of auth.Service this adapter needs for
// /api/auth/login. A concrete *svcauth.Service satisfies it.
type LoginService interface {
	Login(ctx context.Context, name, password, ip string, captchaID, captchaCode *string) (svcauth.LoginOut, error)
}

// LoginLimiter is the login fixed-window limiter (v11
// UserAuthService::loginReturningUser's strict three-dimension or v10
// single-IP limiter). A concrete *authlimit.Limiter satisfies it. It is
// optional: a nil limiter disables login rate limiting entirely, and Login
// still works (the adapter records the wiring as the integrator's concern).
type LoginLimiter interface {
	Check(ctx context.Context, name string, userID uint32, ip string, strict bool) error
	OnSuccess(ctx context.Context, name string, userID uint32, ip string, strict bool) error
}

// LoginConfig is the resolved `user` scope needed for one login's rate-limit
// mode. The zero value is the v10 single-IP mode (the v11 default).
type LoginConfig struct {
	// StrictRateLimit is user.strict_rate_limit: true selects the three
	// strict dimensions, false the v10 single-IP dimension.
	StrictRateLimit bool
}

// LoginConfigProvider returns the resolved login config for one request,
// mirroring ConfigService::get('user').strict_rate_limit. A nil provider
// yields the zero config (v10 mode).
type LoginConfigProvider func() LoginConfig

// LogoutService is the minimal slice of auth.Service this adapter needs for
// /api/auth/logout. A concrete *svcauth.Service satisfies it.
type LogoutService interface {
	Logout(ctx context.Context, token string) error
}

// TokenResolver returns the raw bearer token for the logout request (v11
// UserAuthService::bearerToken). ok=false means there is no bearer token to
// invalidate → 401. The concrete resolver is wired by the integrator; the
// adapter never parses the Authorization header itself.
type TokenResolver interface {
	BearerToken(c *gin.Context) (token string, ok bool)
}

// Member is the full member identity /api/auth/me needs: the base identity
// (id/name/nick_name/qq/email/phone) plus the summary-source columns
// (vip_end_at/points/invite_code/portrait/portrait_thumb). The integrator
// wires the member token store + auth.Service.ResolveUser + the user-row load.
type Member struct {
	ID            uint32
	Name          string
	NickName      string
	QQ            string
	Email         string
	Phone         string
	VipEndAt      *time.Time
	Points        uint32
	InviteCode    string
	Portrait      string
	PortraitThumb string
}

// MeResolver resolves the authenticated member for /api/auth/me (bearerAuth).
// A valid session yields (member, true, nil); an absent/invalid/expired token
// or a pending/banned member yields (zero, false, nil) → 401; a token-store
// failure yields a non-nil error → 503 dependency_unavailable.
type MeResolver interface {
	ResolveUser(c *gin.Context) (Member, bool, error)
}

// Summarizer is the minimal slice of profileedit.Service this adapter needs for
// /api/auth/me (v11 UserProfileService::summary). A concrete
// *profileedit.Service satisfies it.
type Summarizer interface {
	Summary(ctx context.Context, u profileedit.User) (profileedit.SummaryOut, error)
}

// RegisterChecker reports name/email availability for /api/auth/register/check
// (v11 UserAuthService::assertNameAvailable / assertEmailAvailable: a plain
// exact-match `user` lookup, no status filter). The integrator wires it to the
// member table (name via the uk_name collation, email via idx_email).
type RegisterChecker interface {
	NameExists(ctx context.Context, name string) (bool, error)
	EmailExists(ctx context.Context, email string) (bool, error)
}

// CaptchaVerifier is the graphic-captcha verifier for /api/auth/register/check
// type=captcha (v11 CaptchaService::verify). A non-nil error means the captcha
// backend is unavailable → captcha_service_unavailable 503; ok=false means a
// wrong/missing answer → captcha_invalid 422. A concrete
// *member/captcha.Service satisfies it.
type CaptchaVerifier interface {
	Verify(ctx context.Context, id, code string) (bool, error)
}

// IPResolver returns the client source address for one request (v11
// ClientIp::resolve). A nil resolver falls back to gin's ClientIP.
type IPResolver func(c *gin.Context) string

// Api is the HTTP adapter for the five frontend member authentication endpoints.
type Api struct {
	register RegisterService
	issuer   TokenIssuer
	login    LoginService
	limiter  LoginLimiter
	loginCfg LoginConfigProvider
	logout   LogoutService
	tokens   TokenResolver
	me       MeResolver
	summary  Summarizer
	check    RegisterChecker
	captcha  CaptchaVerifier
	ip       IPResolver
}

// Deps bundles the adapter's injectable dependencies. Required services (nil =
// programming error, NewApi panics) are the register/login/logout/me/check
// surfaces; the login limiter, its config provider and the IP resolver are
// optional (nil = rate limiting disabled / gin ClientIP).
type Deps struct {
	Register RegisterService
	Issuer   TokenIssuer
	Login    LoginService
	Limiter  LoginLimiter
	LoginCfg LoginConfigProvider
	Logout   LogoutService
	Tokens   TokenResolver
	Me       MeResolver
	Summary  Summarizer
	Check    RegisterChecker
	Captcha  CaptchaVerifier
	IP       IPResolver
}

// NewApi builds the adapter. Required services must be non-nil (panic
// otherwise — the endpoints are never usable without them); the limiter,
// config provider and IP resolver fall back to safe defaults.
func NewApi(d Deps) *Api {
	if d.Register == nil {
		panic("auth: nil register service")
	}
	if d.Issuer == nil {
		panic("auth: nil token issuer")
	}
	if d.Login == nil {
		panic("auth: nil login service")
	}
	if d.Logout == nil {
		panic("auth: nil logout service")
	}
	if d.Tokens == nil {
		panic("auth: nil token resolver")
	}
	if d.Me == nil {
		panic("auth: nil me resolver")
	}
	if d.Summary == nil {
		panic("auth: nil summarizer")
	}
	if d.Check == nil {
		panic("auth: nil register checker")
	}
	if d.Captcha == nil {
		panic("auth: nil captcha verifier")
	}
	if d.LoginCfg == nil {
		d.LoginCfg = func() LoginConfig { return LoginConfig{} }
	}
	return &Api{
		register: d.Register,
		issuer:   d.Issuer,
		login:    d.Login,
		limiter:  d.Limiter,
		loginCfg: d.LoginCfg,
		logout:   d.Logout,
		tokens:   d.Tokens,
		me:       d.Me,
		summary:  d.Summary,
		check:    d.Check,
		captcha:  d.Captcha,
		ip:       d.IP,
	}
}

// InitRouter mounts the five endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware (the
// bearer token extraction + member resolution is the integrator's wiring);
// register / login / register/check are anonymous, logout / me are bearerAuth
// and must be mounted behind the member-auth middleware by the integrator.
func InitRouter(group *gin.RouterGroup, api *Api) {
	auth := group.Group("auth")
	auth.POST("register", api.Register)
	auth.POST("login", api.Login)
	auth.POST("logout", api.Logout)
	auth.GET("me", api.Me)
	auth.POST("register/check", api.RegisterCheck)
}

// clientIP returns the resolved client source address for the request.
func (a *Api) clientIP(c *gin.Context) string {
	if a.ip != nil {
		return a.ip(c)
	}
	return c.ClientIP()
}

// --- POST /api/auth/register ---

// Register handles POST /api/auth/register. It shape-validates the body,
// delegates to registration.Register, and on success issues a token (active
// account) or returns pending:true (review-status account, no token).
func (a *Api) Register(c *gin.Context) {
	raw, ok := a.bindBody(c)
	if !ok {
		return
	}
	name, ok := requireString(raw, "name", 0)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	password, ok := requireString(raw, "password", 0)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	captchaID, ok := optionalString(raw, "captcha_id", 64)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	captchaCode, ok := optionalString(raw, "captcha_code", 20)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	phone, ok := optionalString(raw, "phone", 20)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	smsCode, ok := optionalString(raw, "sms_code", 20)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	email, ok := optionalString(raw, "email", 120)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	mailCode, ok := optionalString(raw, "mail_code", 20)
	if !ok {
		a.writeValidationFailed(c)
		return
	}

	result, err := a.register.Register(c.Request.Context(), registration.Request{
		Name:        name,
		Password:    password,
		IP:          a.clientIP(c),
		CaptchaID:   captchaID,
		CaptchaCode: captchaCode,
		Phone:       phone,
		SmsCode:     smsCode,
		Email:       email,
		MailCode:    mailCode,
	})
	if err != nil {
		a.writeServiceError(c, registration.Code(err))
		return
	}

	if result.Pending {
		// v11 reg_status=false: the account is created (status=0) but no token
		// is issued — the response carries pending:true with no token.
		a.writeOK(c, gin.H{"pending": true})
		return
	}

	token, expiresIn, err := a.issuer.Issue(c.Request.Context(), result.UserID)
	if err != nil {
		a.writeDependencyError(c)
		return
	}
	setPageSession(c, token, expiresIn)
	a.writeOK(c, gin.H{"token": token, "expires_in": expiresIn})
}

// --- POST /api/auth/login ---

// loginView is the safe login user envelope (v11 login returns
// issueToken + ['user' => $user]; the adapter never echoes the stored password
// hash, so only id/name/email are exposed).
type loginView struct {
	ID    uint32 `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Login handles POST /api/auth/login. It shape-validates the body, runs the
// injected rate limiter (when wired), delegates to auth.Login, and maps the
// credential/limiter sentinels to the v11 machine codes.
func (a *Api) Login(c *gin.Context) {
	raw, ok := a.bindBody(c)
	if !ok {
		return
	}
	name, ok := requireString(raw, "name", 0)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	password, ok := requireString(raw, "password", 0)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	captchaID, ok := optionalString(raw, "captcha_id", 64)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	captchaCode, ok := optionalString(raw, "captcha_code", 20)
	if !ok {
		a.writeValidationFailed(c)
		return
	}

	var captchaIDPtr, captchaCodePtr *string
	if rawHas(raw, "captcha_id") {
		captchaIDPtr = &captchaID
	}
	if rawHas(raw, "captcha_code") {
		captchaCodePtr = &captchaCode
	}

	ip := a.clientIP(c)
	strict := a.loginCfg().StrictRateLimit

	// v11 rate-limits before password verification. The limiter's account
	// dimension keys off the normalized (trimmed) login name — the same
	// strings.Trim(name, phpTrimChars) auth.Service.Login applies to its
	// account lookup (auth.go:259) and v11 trims before computing the
	// rate-limit key (UserAuthService.php:858) — so a padded variant of the
	// same name cannot split the account/account+ip buckets (authlimit.Check
	// requires the already-normalized name). auth.Login still receives the raw
	// name because it trims internally.
	normalized := strings.Trim(name, phpTrimChars)
	if a.limiter != nil {
		if err := a.limiter.Check(c.Request.Context(), normalized, 0, ip, strict); err != nil {
			a.writeRateLimitError(c, err)
			return
		}
	}

	out, err := a.login.Login(c.Request.Context(), name, password, ip, captchaIDPtr, captchaCodePtr)
	if err != nil {
		a.writeServiceError(c, a.loginCode(err))
		return
	}

	if a.limiter != nil {
		if err := a.limiter.OnSuccess(c.Request.Context(), normalized, 0, ip, strict); err != nil {
			a.writeRateLimitError(c, err)
			return
		}
	}

	var user *loginView
	if out.User != nil {
		user = &loginView{ID: out.User.ID, Name: out.User.Name, Email: out.User.Email}
	}
	setPageSession(c, out.Token, out.ExpiresIn)
	a.writeOK(c, gin.H{"token": out.Token, "expires_in": out.ExpiresIn, "user": user})
}

// loginCode maps a login error to its v11 machine code: auth sentinels first,
// then the authlimit sentinel, then "" (unknown → internal_error).
func (a *Api) loginCode(err error) string {
	if code := svcauth.Code(err); code != "" {
		return code
	}
	if code := authlimit.Code(err); code != "" {
		return code
	}
	return ""
}

// --- POST /api/auth/logout ---

// Logout handles POST /api/auth/logout. It resolves the bearer token (401 when
// absent), delegates to auth.Logout, and maps a token-store failure to 503.
func setPageSession(request *gin.Context, token string, ttl int) {
	http.SetCookie(request.Writer, &http.Cookie{Name: "cmsai_user_token", Value: token, Path: "/", HttpOnly: true, Secure: request.Request.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: ttl})
}
func (a *Api) Logout(c *gin.Context) {
	token, ok := a.tokens.BearerToken(c)
	if !ok || token == "" {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return
	}
	setPageSession(c, "", -1)
	if err := a.logout.Logout(c.Request.Context(), token); err != nil {
		a.writeDependencyError(c)
		return
	}
	a.writeOK(c, gin.H{})
}

// --- GET /api/auth/me ---

// meView is the /api/auth/me data shape: the v11 base identity
// (id/name/nick_name/qq/email/phone) merged with UserProfileService::summary's
// extension fields (primary_group/groups/vip_end_at/points/invite_code/
// portrait/portrait_thumb).
type meView struct {
	ID            uint32              `json:"id"`
	Name          string              `json:"name"`
	NickName      string              `json:"nick_name"`
	QQ            string              `json:"qq"`
	Email         string              `json:"email"`
	Phone         string              `json:"phone"`
	PrimaryGroup  profileedit.Group   `json:"primary_group"`
	Groups        []profileedit.Group `json:"groups"`
	VipEndAt      *string             `json:"vip_end_at"`
	Points        uint32              `json:"points"`
	InviteCode    string              `json:"invite_code"`
	Portrait      string              `json:"portrait"`
	PortraitThumb string              `json:"portrait_thumb"`
}

// Me handles GET /api/auth/me. It resolves the member (401 guest, 503 resolver
// failure), aggregates the summary and returns the merged envelope.
func (a *Api) Me(c *gin.Context) {
	m, ok, err := a.me.ResolveUser(c)
	if err != nil {
		a.writeDependencyError(c)
		return
	}
	if !ok || m.ID == 0 {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return
	}

	summary, err := a.summary.Summary(c.Request.Context(), profileedit.User{
		ID:            m.ID,
		VipEndAt:      m.VipEndAt,
		Points:        m.Points,
		InviteCode:    m.InviteCode,
		Portrait:      m.Portrait,
		PortraitThumb: m.PortraitThumb,
	})
	if err != nil {
		a.writeDependencyError(c)
		return
	}

	a.writeOK(c, meView{
		ID:            m.ID,
		Name:          m.Name,
		NickName:      m.NickName,
		QQ:            m.QQ,
		Email:         m.Email,
		Phone:         m.Phone,
		PrimaryGroup:  summary.PrimaryGroup,
		Groups:        summary.Groups,
		VipEndAt:      summary.VipEndAt,
		Points:        summary.Points,
		InviteCode:    summary.InviteCode,
		Portrait:      summary.Portrait,
		PortraitThumb: summary.PortraitThumb,
	})
}

// --- POST /api/auth/register/check ---

// registerCheckType values (v11 RegisterCheckValidate type in:name,email,captcha).
var registerCheckTypes = map[string]struct{}{
	"name":    {},
	"email":   {},
	"captcha": {},
}

// RegisterCheck handles POST /api/auth/register/check: name/email availability
// or a one-time graphic-captcha check (type∈{name,email,captcha}). It is
// read-only except that type=captcha consumes the captcha's one-time quota
// (v11 UserAuthService::registerCheck).
func (a *Api) RegisterCheck(c *gin.Context) {
	raw, ok := a.bindBody(c)
	if !ok {
		return
	}
	typ, ok := requireString(raw, "type", 0)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	if _, known := registerCheckTypes[typ]; !known {
		a.writeValidationFailed(c)
		return
	}
	value, ok := requireString(raw, "value", 64)
	if !ok {
		a.writeValidationFailed(c)
		return
	}
	captchaID, ok := optionalString(raw, "captcha_id", 64)
	if !ok {
		a.writeValidationFailed(c)
		return
	}

	// v11 registerCheck trims value once before the type dispatch.
	normalized := strings.Trim(value, phpTrimChars)

	ctx := c.Request.Context()
	switch typ {
	case "name":
		exists, err := a.check.NameExists(ctx, normalized)
		if err != nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError)
			return
		}
		if exists {
			a.writeError(c, http.StatusUnprocessableEntity, codeUserNameDuplicate)
			return
		}
	case "email":
		exists, err := a.check.EmailExists(ctx, normalized)
		if err != nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError)
			return
		}
		if exists {
			a.writeError(c, http.StatusUnprocessableEntity, codeUserEmailDuplicate)
			return
		}
	case "captcha":
		verified, err := a.captcha.Verify(ctx, captchaID, normalized)
		if err != nil {
			a.writeError(c, http.StatusServiceUnavailable, codeCaptchaServiceUnavailable)
			return
		}
		if !verified {
			a.writeError(c, http.StatusUnprocessableEntity, codeCaptchaInvalid)
			return
		}
	}
	a.writeOK(c, gin.H{})
}

// --- request-body binding ---

// bindBody reads the JSON body once (bounded), rejecting a malformed body, an
// explicit non-object payload and trailing data — all 422 validation_failed,
// mirroring the v11 validate step.
func (a *Api) bindBody(c *gin.Context) (map[string]json.RawMessage, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.writeValidationFailed(c)
		return nil, false
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeValidationFailed(c)
		return nil, false
	}
	if raw == nil {
		// A JSON "null" body unmarshals into a nil map with no error; treat it
		// as absent, so every required field then fails validation.
		raw = map[string]json.RawMessage{}
	}
	return raw, true
}

// rawHas reports whether key is present in the decoded body.
func rawHas(raw map[string]json.RawMessage, key string) bool {
	_, ok := raw[key]
	return ok
}

// requireString applies the v11 `require|string|max:N` rule to one field: the
// key must be present, its value must be a JSON string, non-empty, and (when
// maxChars > 0) at most maxChars characters (mb_strlen). Unknown/non-string/
// null/empty/over-length values all fail.
func requireString(raw map[string]json.RawMessage, key string, maxChars int) (string, bool) {
	v, ok := raw[key]
	if !ok {
		return "", false
	}
	if isJSONNull(v) {
		return "", false
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", false
	}
	if s == "" {
		return "", false
	}
	if maxChars > 0 && utf8.RuneCountInString(s) > maxChars {
		return "", false
	}
	return s, true
}

// optionalString applies the v11 `string|max:N` rule to one field: an absent
// key yields ""; a present key must be a JSON string (null is rejected, a
// non-string type is rejected) and (when maxChars > 0) at most maxChars
// characters. An empty string is allowed (no `require`).
func optionalString(raw map[string]json.RawMessage, key string, maxChars int) (string, bool) {
	v, ok := raw[key]
	if !ok {
		return "", true
	}
	if isJSONNull(v) {
		return "", false
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", false
	}
	if maxChars > 0 && utf8.RuneCountInString(s) > maxChars {
		return "", false
	}
	return s, true
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// --- envelope helpers ---

// writeServiceError maps a service machine code to (HTTP status, machine
// code). An empty code (unrecognised error) becomes internal_error 500 and
// never echoes the underlying error text.
func (a *Api) writeServiceError(c *gin.Context, code string) {
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, codeInternalError)
		return
	}
	a.writeError(c, statusFor(code), code)
}

// writeRateLimitError emits a 429 too_many_requests with the Retry-After from
// the authlimit RateLimitError (at least 1 second), falling back to the v10
// window when the error carries no Retry-After.
func (a *Api) writeRateLimitError(c *gin.Context, err error) {
	var rle *authlimit.RateLimitError
	seconds := int64(authlimit.V10LoginIPWindow / time.Second)
	if errors.As(err, &rle) && rle.RetryAfter >= time.Second {
		seconds = int64((rle.RetryAfter + time.Second - 1) / time.Second)
	}
	c.Header("Retry-After", strconv.FormatInt(seconds, 10))
	a.writeError(c, http.StatusTooManyRequests, codeTooManyRequests)
}

// writeValidationFailed writes the 422 validation_failed envelope.
func (a *Api) writeValidationFailed(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
}

// writeDependencyError writes the 503 dependency_unavailable envelope with the
// v11 Retry-After (used for token-store / access-source failures).
func (a *Api) writeDependencyError(c *gin.Context) {
	c.Header("Retry-After", strconv.Itoa(dependencyRetryAfterSeconds))
	a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavailable)
}

// statusFor maps a v11 machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case codeInvalidCredentials, codeUnauthenticated:
		return http.StatusUnauthorized
	case codeUserRegistrationDisabled:
		return http.StatusForbidden
	case codeCaptchaServiceUnavailable, codeDependencyUnavailable:
		return http.StatusServiceUnavailable
	case codeTooManyRequests, codeUserRegisterIpDailyLimitExceeded:
		return http.StatusTooManyRequests
	case codeValidationFailed, codeCaptchaInvalid, codeUserNameDuplicate,
		codeUserEmailDuplicate, codeUserPhoneDuplicate, codeWordFilterRejected,
		codePasswordTooWeak, codeSmsVerifyCodeInvalid, codeMailVerifyCodeInvalid,
		codeEmailHostNotAllowed:
		return http.StatusUnprocessableEntity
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
	case "invalid_credentials":
		return "账号或密码错误"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "dependency_unavailable":
		return "依赖服务暂时不可用，请稍后重试"
	case "user_name_duplicate":
		return "该用户名已被占用"
	case "password_too_weak":
		return "密码强度不足，至少 8 位且需同时包含字母和数字"
	case "user_registration_disabled":
		return "会员注册功能已被站长关闭"
	case "user_register_ip_daily_limit_exceeded":
		return "该 IP 今日注册账号数已达上限，请明天再试"
	case "word_filter_rejected":
		return "内容包含敏感词，已被拒绝"
	case "mail_verify_code_invalid", "sms_verify_code_invalid":
		return "验证码错误、已过期或已失效"
	case "captcha_invalid":
		return "图形验证码错误或已过期"
	case "captcha_service_unavailable":
		return "图形验证码服务当前不可用，请稍后再试"
	case "user_email_duplicate":
		return "该邮箱已被其它会员使用"
	case "user_phone_duplicate":
		return "该手机号已被其它会员使用"
	case "email_host_not_allowed":
		return "邮箱域名不允许"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
}

// phpTrimChars is PHP trim()'s default character list, matching v11
// registerCheck's trim($value).
const phpTrimChars = " \t\n\r\x00\x0B"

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
