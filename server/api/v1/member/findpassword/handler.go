// Package findpassword is the HTTP adapter for the D08 「找回密码」 frontend
// endpoints (v11 app/api/controller/Auth.php findPassword/findPasswordCode/
// findPasswordReset, app/common/service/UserFindPasswordService.php,
// reference/raw/routes.tsv route.php:35-37):
//
//	POST /api/auth/find-password        — username + security question/answer + new password x2 + graphic captcha (V07060)
//	POST /api/auth/find-password/code   — send a one-time email/phone code (V07125)
//	POST /api/auth/find-password/reset  — reset with code + new password x2 (V07194)
//
// All three endpoints are anonymous (v11 mounts them without the UserAuth
// middleware — password recovery is by definition an unauthenticated flow), so
// this adapter holds no member identity resolver. The business rules live in
// the already-implemented service slice server/service/member/findpassword
// (Service.FindPassword / FindPasswordCode / FindPasswordReset); this adapter
// only performs the v11 controller-level duties: shape-validate the JSON body
// (require|string|max:… and channel in:email,phone exactly as the v11
// FindPassword*Validate classes), delegate to the service, and map its sentinel
// errors to the v11 frontend envelope
// {"status":"ok","data":{},"trace_id":"…"} / {"status":"error","error":"<code>",
// "message":"<本地化>","trace_id":"…"} (gva.md 信封口径).
//
// Error mapping (v11 ErrorCode.php state-mapping rows, errors.tsv):
//
//	validation_failed              422
//	password_too_weak              422
//	find_password_answer_mismatch  422
//	captcha_invalid                422
//	captcha_service_unavailable    503
//	sms_verify_code_invalid        422
//	mail_verify_code_invalid       422
//	not_found                      404
//	sms_not_configured             403
//	mail_not_configured            403
//	too_many_requests              429
//	dependency_unavailable         503 (Retry-After: 3)
//
// Dependency failure: both successful recovery paths call the token
// invalidator (v11 UserFindPasswordService::resetPassword →
// UserAuthService::invalidateAllTokens). In v11 a token-store outage throws
// dependency_unavailable (503 + Retry-After: 3); the Go findpassword.Service
// passes the injected TokenInvalidator's error through unchanged, so the
// integrator MUST wire the production invalidator (*member/auth.Service)
// through WrapInvalidator — the adapter then recognises it with errors.Is and
// emits 503 dependency_unavailable + Retry-After: 3 instead of 500
// internal_error. The distinct captcha_service_unavailable (a graphic-captcha
// store outage) stays 503 WITHOUT Retry-After, exactly as v11 CaptchaService
// (ApiException(CaptchaServiceUnavailable) with no headers).
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the GORM user-table adapter (findpassword.Store), the
// Valkey-backed CaptchaService, the real MailService/SmsService
// (SCENE_FIND_PASSWORD) and their rate limits, the bcrypt hasher, and the
// member auth.Service.InvalidateAllTokens wiring — all injected by the
// integrator through the service's Deps (the invalidator through
// WrapInvalidator). This file does not register routes into the global router
// (shared wiring stays with the integrator); InitRouter exposes the route group
// for mounting and tests.
package findpassword

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"unicode/utf8"

	svcfind "github.com/flipped-aurora/gin-vue-admin/server/service/member/findpassword"
	"github.com/gin-gonic/gin"
)

// Endpoint paths (v11 app/api/route/route.php:35-37).
const (
	FindPasswordPath      = "/api/auth/find-password"
	FindPasswordCodePath  = "/api/auth/find-password/code"
	FindPasswordResetPath = "/api/auth/find-password/reset"
)

// maxBodyBytes bounds the JSON request body. The real payload is a handful of
// small strings (name/question/answer/password x2/captcha + channel/target/
// code), so anything near this bound is already garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// dependencyRetryAfterSeconds is the v11 Retry-After for dependency_unavailable
// (UserAuthService::invalidateAllTokens uses Retry-After: 3).
const dependencyRetryAfterSeconds = 3

// Character-count limits mirroring the v11 FindPassword*Validate `max:N` rules.
// think-validate's `max` measures mb_strlen (character count), not bytes.
const (
	maxNameQuestionAnswer = 255
	maxCaptchaID          = 64
	maxCaptchaCode        = 20
	maxTarget             = 255
	maxCode               = 20
)

// Machine codes this adapter emits directly (validation_failed on a shape
// violation, dependency_unavailable on a wrapped token-revocation outage,
// internal_error for an unrecognised service error). The remaining codes are
// owned by the service and mapped through svcfind.Code.
const (
	codeValidationFailed  = svcfind.CodeValidationFailed
	codeDependencyUnavail = "dependency_unavailable"
	codeInternalError     = "internal_error"
)

// ErrDependencyUnavailable is the sentinel the adapter maps to 503
// dependency_unavailable + Retry-After: 3. The service surfaces the
// TokenInvalidator's error verbatim, so the integrator wraps the production
// invalidator (*member/auth.Service) with WrapInvalidator to attach this
// sentinel (v11 UserAuthService::invalidateAllTokens turns a Valkey outage into
// ErrorCode::DependencyUnavailable with Retry-After: 3).
var ErrDependencyUnavailable = errors.New("findpassword: dependency unavailable")

// WrapInvalidator wraps a svcfind.TokenInvalidator so that any
// InvalidateAllTokens failure (including a nil inner — "not configured")
// carries ErrDependencyUnavailable (errors.Is). The integrator must wire the
// real token invalidator through this wrapper; otherwise a token-store outage
// inside find-password / find-password/reset would surface as 500
// internal_error instead of the v11 503 dependency_unavailable + Retry-After: 3.
func WrapInvalidator(inv svcfind.TokenInvalidator) svcfind.TokenInvalidator {
	return &dependencyInvalidator{inner: inv}
}

type dependencyInvalidator struct {
	inner svcfind.TokenInvalidator
}

func (d *dependencyInvalidator) InvalidateAllTokens(ctx context.Context, userID uint32) error {
	if d.inner == nil {
		return fmt.Errorf("%w: findpassword token invalidator not configured", ErrDependencyUnavailable)
	}
	if err := d.inner.InvalidateAllTokens(ctx, userID); err != nil {
		return fmt.Errorf("%w: invalidate all tokens: %v", ErrDependencyUnavailable, err)
	}
	return nil
}

// Service is the minimal slice of findpassword.Service this adapter needs. A
// concrete *svcfind.Service satisfies it; exposing only these three methods
// keeps the adapter structurally unable to reach anything beyond the frontend
// recovery surface.
type Service interface {
	FindPassword(ctx context.Context, name, question, answer, password, password2, captchaID, captchaCode string) error
	FindPasswordCode(ctx context.Context, channel, target string) error
	FindPasswordReset(ctx context.Context, channel, target, code, password, password2 string) error
}

// Api is the HTTP adapter for the three find-password endpoints.
type Api struct {
	svc Service
}

// NewApi builds the adapter. A nil svc is a programming error and panics
// immediately — the endpoints are never usable without the service.
func NewApi(svc Service) *Api {
	if svc == nil {
		panic("findpassword: nil service")
	}
	return &Api{svc: svc}
}

// InitRouter mounts the three endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware; the three
// recovery endpoints are anonymous in v11 and must NOT be mounted behind the
// member-auth middleware.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("auth/find-password", api.FindPassword)
	group.POST("auth/find-password/code", api.FindPasswordCode)
	group.POST("auth/find-password/reset", api.FindPasswordReset)
}

// FindPassword handles POST /api/auth/find-password: username + security
// question + answer + new password x2 + graphic captcha (always-on). Success
// returns an empty data object, exactly like v11 ApiResponse::ok((object) []).
func (a *Api) FindPassword(c *gin.Context) {
	raw, ok := a.bindBody(c)
	if !ok {
		return
	}
	req, ok := a.bindFindPassword(c, raw)
	if !ok {
		return
	}

	if err := a.svc.FindPassword(c.Request.Context(), req.name, req.question, req.answer, req.password, req.password2, req.captchaID, req.captchaCode); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c)
}

// FindPasswordCode handles POST /api/auth/find-password/code: send a one-time
// email/phone code to a registered contact. No captcha — the code channel is
// the identity factor (v11 sendCode).
func (a *Api) FindPasswordCode(c *gin.Context) {
	raw, ok := a.bindBody(c)
	if !ok {
		return
	}
	req, ok := a.bindFindPasswordCode(c, raw)
	if !ok {
		return
	}

	if err := a.svc.FindPasswordCode(c.Request.Context(), req.channel, req.target); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c)
}

// FindPasswordReset handles POST /api/auth/find-password/reset: verify the
// one-time code and write the new password + invalidate every token.
func (a *Api) FindPasswordReset(c *gin.Context) {
	raw, ok := a.bindBody(c)
	if !ok {
		return
	}
	req, ok := a.bindFindPasswordReset(c, raw)
	if !ok {
		return
	}

	if err := a.svc.FindPasswordReset(c.Request.Context(), req.channel, req.target, req.code, req.password, req.password2); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c)
}

// --- request binding ---

// findPasswordRequest is the POST /api/auth/find-password body, decoded and
// validated against the v11 FindPasswordValidate shape.
type findPasswordRequest struct {
	name        string
	question    string
	answer      string
	password    string
	password2   string
	captchaID   string
	captchaCode string
}

func (a *Api) bindFindPassword(c *gin.Context, raw map[string]json.RawMessage) (findPasswordRequest, bool) {
	var req findPasswordRequest
	var ok bool

	if req.name, ok = requireString(raw, "name", 0); !ok {
		a.writeValidationFailed(c)
		return findPasswordRequest{}, false
	}
	if req.question, ok = requireString(raw, "question", maxNameQuestionAnswer); !ok {
		a.writeValidationFailed(c)
		return findPasswordRequest{}, false
	}
	if req.answer, ok = requireString(raw, "answer", maxNameQuestionAnswer); !ok {
		a.writeValidationFailed(c)
		return findPasswordRequest{}, false
	}
	if req.password, ok = requireString(raw, "password", 0); !ok {
		a.writeValidationFailed(c)
		return findPasswordRequest{}, false
	}
	if req.password2, ok = requireString(raw, "password2", 0); !ok {
		a.writeValidationFailed(c)
		return findPasswordRequest{}, false
	}
	if req.captchaID, ok = requireString(raw, "captcha_id", maxCaptchaID); !ok {
		a.writeValidationFailed(c)
		return findPasswordRequest{}, false
	}
	if req.captchaCode, ok = requireString(raw, "captcha_code", maxCaptchaCode); !ok {
		a.writeValidationFailed(c)
		return findPasswordRequest{}, false
	}
	return req, true
}

// findPasswordCodeRequest is the POST /api/auth/find-password/code body.
type findPasswordCodeRequest struct {
	channel string
	target  string
}

func (a *Api) bindFindPasswordCode(c *gin.Context, raw map[string]json.RawMessage) (findPasswordCodeRequest, bool) {
	channel, ok := requireString(raw, "channel", 0)
	if !ok || !isKnownChannel(channel) {
		a.writeValidationFailed(c)
		return findPasswordCodeRequest{}, false
	}
	target, ok := requireString(raw, "target", maxTarget)
	if !ok {
		a.writeValidationFailed(c)
		return findPasswordCodeRequest{}, false
	}
	return findPasswordCodeRequest{channel: channel, target: target}, true
}

// findPasswordResetRequest is the POST /api/auth/find-password/reset body.
type findPasswordResetRequest struct {
	channel   string
	target    string
	code      string
	password  string
	password2 string
}

func (a *Api) bindFindPasswordReset(c *gin.Context, raw map[string]json.RawMessage) (findPasswordResetRequest, bool) {
	channel, ok := requireString(raw, "channel", 0)
	if !ok || !isKnownChannel(channel) {
		a.writeValidationFailed(c)
		return findPasswordResetRequest{}, false
	}
	target, ok := requireString(raw, "target", maxTarget)
	if !ok {
		a.writeValidationFailed(c)
		return findPasswordResetRequest{}, false
	}
	code, ok := requireString(raw, "code", maxCode)
	if !ok {
		a.writeValidationFailed(c)
		return findPasswordResetRequest{}, false
	}
	password, ok := requireString(raw, "password", 0)
	if !ok {
		a.writeValidationFailed(c)
		return findPasswordResetRequest{}, false
	}
	password2, ok := requireString(raw, "password2", 0)
	if !ok {
		a.writeValidationFailed(c)
		return findPasswordResetRequest{}, false
	}
	return findPasswordResetRequest{channel: channel, target: target, code: code, password: password, password2: password2}, true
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

// isKnownChannel reports whether channel is one of the two v11 channels
// (in:email,phone — an exact, case-sensitive match).
func isKnownChannel(channel string) bool {
	return channel == svcfind.ChannelEmail || channel == svcfind.ChannelPhone
}

// --- envelope helpers ---

// writeServiceError maps a service error to (HTTP status, machine code). A
// wrapped token-revocation outage (ErrDependencyUnavailable) maps to 503
// dependency_unavailable + Retry-After: 3 first; known svcfind sentinels map
// 1:1; anything unrecognised becomes internal_error (500) and never echoes the
// underlying error text.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if errors.Is(err, ErrDependencyUnavailable) {
		c.Header("Retry-After", strconv.Itoa(dependencyRetryAfterSeconds))
		a.writeError(c, http.StatusServiceUnavailable, codeDependencyUnavail)
		return
	}
	code := svcfind.Code(err)
	if code == "" {
		a.writeError(c, http.StatusInternalServerError, codeInternalError)
		return
	}
	a.writeError(c, statusFor(code), code)
}

func (a *Api) writeValidationFailed(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
}

// statusFor maps a v11 machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case svcfind.CodeValidationFailed, svcfind.CodePasswordTooWeak,
		svcfind.CodeFindPasswordAnswerMismatch, svcfind.CodeCaptchaInvalid,
		svcfind.CodeSmsVerifyCodeInvalid, svcfind.CodeMailVerifyCodeInvalid:
		return http.StatusUnprocessableEntity
	case svcfind.CodeNotFound:
		return http.StatusNotFound
	case svcfind.CodeSmsNotConfigured, svcfind.CodeMailNotConfigured:
		return http.StatusForbidden
	case svcfind.CodeTooManyRequests:
		return http.StatusTooManyRequests
	case svcfind.CodeCaptchaServiceUnavailable, codeDependencyUnavail:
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
	case "not_found":
		return "请求的资源不存在"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "password_too_weak":
		return "密码强度不足，至少 8 位且需同时包含字母和数字"
	case "mail_verify_code_invalid", "sms_verify_code_invalid":
		return "验证码错误、已过期或已失效"
	case "mail_not_configured":
		return "未配置邮箱发送服务"
	case "sms_not_configured":
		return "未配置短信发送服务"
	case "captcha_invalid":
		return "图形验证码错误或已过期"
	case "captcha_service_unavailable":
		return "图形验证码服务当前不可用，请稍后再试"
	case "find_password_answer_mismatch":
		return "用户名、密保问题或答案不匹配"
	case "dependency_unavailable":
		return "依赖服务暂时不可用，请稍后重试"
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
// {"status":"ok","data":{},"trace_id":"…"} with the X-Trace-Id response header
// (v11 ApiResponse::ok((object) [], …)).
func (a *Api) writeOK(c *gin.Context) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     gin.H{},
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

// compile-time guard: *svcfind.Service satisfies the adapter's Service port.
var _ Service = (*svcfind.Service)(nil)
