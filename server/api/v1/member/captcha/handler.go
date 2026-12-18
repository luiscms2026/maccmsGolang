// Package captcha is the HTTP adapter for the D08 「前台图形验证码与验证码墙
// 通行令牌」 endpoints (v11 app/api/controller/Captcha.php show() and
// app/api/controller/Verify.php check(),
// app/common/service/captcha/CaptchaService.php and
// app/common/service/captcha/VerifyChallengeService.php,
// reference/raw/routes.tsv route.php:54-55):
//
//	GET  /api/captcha      — mint a one-time graphic challenge (V07263)
//	POST /api/verify/check — verify the answer and issue a pass token (V07317)
//
// Both endpoints are anonymous (v11 mounts them without any auth middleware),
// so this adapter holds no member identity resolver. The business rules all
// live in the already-implemented service slice
// server/service/member/captcha (Service.Generate / Issue, the Go port of
// CaptchaService::generate / VerifyChallengeService::issue); this adapter only
// performs the v11 controller-level duties: shape-validate the JSON body of
// /api/verify/check (require|string|max:64 / require|string|max:20 and
// type in:search,ai_chat,show exactly as VerifyCheckValidate), delegate to the
// service, and map its sentinel errors to the v11 frontend envelope
// {"status":"ok","data":…,"trace_id":"…"} /
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}.
//
// Error mapping (v11 ErrorCode.php state-mapping rows, errors.tsv):
//
//	validation_failed             422
//	captcha_invalid               422
//	captcha_service_unavailable   503
//
// GET /api/captcha returns data {"captcha_id":"…","image":"data:image/png;base64,…"};
// POST /api/verify/check returns data {"token":"…","expires_in":N} on success
// (the pass token is reusable within its TTL and is carried by the caller on
// later requests, e.g. X-Verify-Token on GET /api/search). A wrong/expired/
// already-used answer is captcha_invalid 422 and MUST NOT issue a token; a
// Valkey outage is captcha_service_unavailable 503 (fail-closed), never a
// silent success or a bogus 422.
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration into the shared router, the production Valkey-backed
// captcha.Store (go-redis + project/environment/site key prefix), the
// ConfigProvider snapshot from ConfigService, and the per-IP generation rate
// limit (v11 SocialRateLimiter domain captcha_generate) — all injected by the
// integrator. This file does not register routes into the global router;
// InitRouter exposes the route group for mounting and tests.
package captcha

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"unicode/utf8"

	svccaptcha "github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:54-55).
const (
	CaptchaPath     = "/api/captcha"
	VerifyCheckPath = "/api/verify/check"
)

// maxBodyBytes bounds the JSON request body of /api/verify/check. The real
// payload is three small strings (type / captcha_id ≤ 64 / captcha_code ≤ 20),
// so anything near this bound is already garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// Character-count limits mirroring the v11 VerifyCheckValidate `max:N` rules.
// think-validate's `max` measures mb_strlen (character count), not bytes.
const (
	maxCaptchaID   = 64
	maxCaptchaCode = 20
)

// codeInternalError is the machine code for an unrecognised service error
// (never echoed to the client).
const codeInternalError = "internal_error"

// Service is the minimal slice of captcha.Service this adapter needs. A
// concrete *svccaptcha.Service satisfies it; exposing only these two methods
// keeps the adapter structurally unable to reach anything beyond the public
// captcha surface (e.g. the D04 SearchApiGuard Check consumer is untouched).
type Service interface {
	Generate(ctx context.Context) (svccaptcha.Challenge, error)
	Issue(ctx context.Context, typ, captchaID, captchaCode string) (svccaptcha.PassToken, error)
}

// Api is the HTTP adapter for the two anonymous captcha endpoints.
type Api struct {
	svc Service
}

// NewApi builds the adapter. A nil svc is a programming error and panics
// immediately — the endpoints are never usable without the service.
func NewApi(svc Service) *Api {
	if svc == nil {
		panic("captcha: nil service")
	}
	return &Api{svc: svc}
}

// InitRouter mounts the two endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware; the two
// endpoints are anonymous in v11 and must NOT be mounted behind a member-auth
// middleware.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.GET("captcha", api.Show)
	group.POST("verify/check", api.Check)
}

// Show handles GET /api/captcha (V07263): mint a one-time graphic challenge and
// return its id + PNG data URI. The v11 controller applies a per-IP generation
// rate limit (SocialRateLimiter domain captcha_generate) BEFORE calling the
// service — that shared limiter slice is the integrator's wiring, not this
// adapter.
func (a *Api) Show(c *gin.Context) {
	ch, err := a.svc.Generate(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"captcha_id": ch.CaptchaID, "image": ch.Image})
}

// Check handles POST /api/verify/check (V07317): verify the one-time answer and,
// on success, issue a reusable pass token for the captcha-wall domain. The
// request body is shape-validated exactly like v11 VerifyCheckValidate before
// the service is called.
func (a *Api) Check(c *gin.Context) {
	raw, ok := a.bindBody(c)
	if !ok {
		return
	}
	req, ok := a.bindCheck(c, raw)
	if !ok {
		return
	}

	tok, err := a.svc.Issue(c.Request.Context(), req.typ, req.captchaID, req.captchaCode)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{"token": tok.Token, "expires_in": tok.ExpiresIn})
}

// --- request binding ---

// checkRequest is the POST /api/verify/check body, decoded and validated
// against the v11 VerifyCheckValidate shape.
type checkRequest struct {
	typ         string
	captchaID   string
	captchaCode string
}

func (a *Api) bindCheck(c *gin.Context, raw map[string]json.RawMessage) (checkRequest, bool) {
	typ, ok := requireString(raw, "type", 0)
	if !ok || !svccaptcha.IsValidType(typ) {
		a.writeValidationFailed(c)
		return checkRequest{}, false
	}
	captchaID, ok := requireString(raw, "captcha_id", maxCaptchaID)
	if !ok {
		a.writeValidationFailed(c)
		return checkRequest{}, false
	}
	captchaCode, ok := requireString(raw, "captcha_code", maxCaptchaCode)
	if !ok {
		a.writeValidationFailed(c)
		return checkRequest{}, false
	}
	return checkRequest{typ: typ, captchaID: captchaID, captchaCode: captchaCode}, true
}

// bindBody reads the JSON body once (bounded), rejecting a malformed body, an
// explicit non-object payload (array/string/number/boolean) and trailing data —
// all 422 validation_failed, mirroring the v11 validate step.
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

// requireString applies the v11 `require|string|max:N` rule to one field: the
// key must be present, its value must be a JSON string, non-empty, and (when
// maxChars > 0) at most maxChars characters (mb_strlen). Unknown/non-string/
// null/empty/over-length values all fail. Note that think-validate's `require`
// accepts "0" (the `|| '0' == $value` clause) while rejecting "" — so only a
// zero-length string is rejected here.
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

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// --- envelope helpers ---

// writeServiceError maps a service sentinel error to (HTTP status, machine
// code). Known svccaptcha sentinels map 1:1; anything unrecognised becomes
// internal_error (500) and never echoes the underlying error text.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	code := svccaptcha.Code(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, codeInternalError)
		return
	}
	a.writeError(c, statusFor(code), code)
}

func (a *Api) writeValidationFailed(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, svccaptcha.CodeValidationFailed)
}

// statusFor maps a v11 machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case svccaptcha.CodeValidationFailed, svccaptcha.CodeCaptchaInvalid:
		return http.StatusUnprocessableEntity
	case svccaptcha.CodeCaptchaServiceUnavailable:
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
	case "captcha_invalid":
		return "图形验证码错误或已过期"
	case "captcha_service_unavailable":
		return "图形验证码服务当前不可用，请稍后再试"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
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

// compile-time guard: *svccaptcha.Service satisfies the adapter's Service port.
var _ Service = (*svccaptcha.Service)(nil)
