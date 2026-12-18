// Package bind is the HTTP adapter for the D08 frontend member bind/unbind
// endpoints (v11 app/api/controller/UserBind.php, app/api/route/route.php
// :275-277, reference/raw/trace.tsv):
//
//	POST /api/user/bind/send-code   V07733 — send a one-time phone/email bind code
//	POST /api/user/bind             V07810 — current password + code → bind
//	POST /api/user/unbind           V07882 — current password → unbind (idempotent)
//
// The business rules all live in the already-implemented
// server/service/member/binding slice (the silent in-site contact transfer in
// one transaction, its failure rollback, the current-password re-authentication
// and its fixed-window limiter, the phone/email format and email host policy,
// and the one-time code consumption). This adapter only performs the v11
// controller-level duties: resolve the authenticated member identity
// (bearerAuth — the resolver returns the member's ID and stored password hash
// because bind/unbind re-authenticate the current password), shape-validate the
// JSON body (channel ∈ {phone,email}, target string ≤120 runes, code string
// ≤20 runes, password non-empty string), then map the service's sentinel
// errors and the code-sender's channel errors to the v11 machine codes and
// HTTP statuses.
//
// Error mapping (reference/raw/errors.tsv):
//
//	validation_failed          422   (adapter shape + binding format rules)
//	old_password_incorrect     422
//	email_host_not_allowed     422
//	sms_verify_code_invalid    422
//	mail_verify_code_invalid   422
//	sms_not_configured         403   (send-code, from the code sender)
//	mail_not_configured        403   (send-code, from the code sender)
//	too_many_requests          429
//	unauthenticated            401   (adapter auth gate)
//	internal_error             500   (unrecognised dependency failure)
//
// The frontend envelope mirrors v11 ApiResponse:
//
//	success {"status":"ok","data":{},"trace_id":"…"}          (200, data is the
//	         empty object — v11 ApiResponse::ok((object) []))
//	failure {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Out of scope here (recorded, not wired — component ≠ whole site): the global
// route registration, the member-auth middleware and the concrete UserResolver
// (member token store + three-state re-check via auth.Service.ResolveUser,
// mapped to binding.User), the concrete GORM user-table Store, the
// bcrypt/v10-legacy PasswordVerifier (auth.LegacyPasswordVerifier), the
// Valkey-backed current-password rate limiter, the SMS/Mail code sender and
// verifier (notify/sms + notify/mail with SCENE_BIND) and the email host
// config source — all injected by the integrator. InitRouter exposes the route
// group for mounting; this file does not register routes into the global
// router (shared wiring stays with the integrator).
package bind

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/binding"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/sms"
	"github.com/gin-gonic/gin"
)

// maxBodyBytes bounds the JSON request body (the bind payload is a few short
// strings; 1 MiB stops an unbounded read).
const maxBodyBytes = 1 << 20

// maxTargetRunes / maxCodeRunes mirror the v11 UserBind validate rules
// (target `max:120`, code `max:20`, both measured in runes via mb_strlen).
const (
	maxTargetRunes = 120
	maxCodeRunes   = 20
)

// Machine codes this adapter emits directly (shape/auth/internal). The bind
// and channel error codes are owned by the service packages and mapped through
// their Code functions.
const (
	codeValidationFailed = "validation_failed"
	codeUnauthenticated  = "unauthenticated"
	codeInternalError    = "internal_error"
)

// Service is the minimal slice of binding.Service this adapter needs. A
// concrete *binding.Service satisfies it; exposing only these methods keeps the
// adapter structurally unable to reach anything beyond the bind surface.
type Service interface {
	Bind(ctx context.Context, u binding.User, channel, target, code, currentPassword string) error
	Unbind(ctx context.Context, u binding.User, channel, currentPassword string) error
	SendCode(channel, target string) error
}

// UserResolver resolves the authenticated member identity for a bearer-auth
// request, returning the member's ID and stored password hash (bind/unbind
// re-authenticate the current password, so the hash is required; send-code
// needs only the 401 gate). A valid member session yields (user, true); an
// absent/malformed/expired token or a pending/banned member yields (zero,
// false) → 401. The concrete resolver is wired by the integrator (member token
// store + three-state re-check via auth.Service.ResolveUser, then mapped to
// binding.User). A nil resolver denies every request (401).
type UserResolver interface {
	ResolveUser(c *gin.Context) (binding.User, bool)
}

// Api is the HTTP adapter for the three bind endpoints.
type Api struct {
	svc   Service
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401); a
// nil svc is a programming error and panics immediately — the endpoints are
// never usable without the service.
func NewApi(svc Service, users UserResolver) *Api {
	if svc == nil {
		panic("bind: nil service")
	}
	return &Api{svc: svc, users: users}
}

// InitRouter mounts the three endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware; this
// adapter performs no token parsing of its own — it resolves identity through
// its UserResolver.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("user/bind/send-code", api.SendCode)
	group.POST("user/bind", api.Bind)
	group.POST("user/unbind", api.Unbind)
}

// SendCode handles POST /api/user/bind/send-code: authenticate (401 for a
// guest), shape-validate {channel,target}, then enqueue the code. v11 does no
// occupancy check here and requires no password — occupancy is resolved only
// inside Bind's transfer.
func (a *Api) SendCode(c *gin.Context) {
	if _, ok := a.resolveUser(c); !ok {
		return
	}
	channel, target, ok := a.bindSendCode(c)
	if !ok {
		return
	}
	if err := a.svc.SendCode(channel, target); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{})
}

// Bind handles POST /api/user/bind: authenticate, shape-validate
// {channel,target,code,password}, then delegate to the service (password →
// code → silent in-transaction transfer).
func (a *Api) Bind(c *gin.Context) {
	u, ok := a.resolveUser(c)
	if !ok {
		return
	}
	channel, target, code, password, ok := a.bindBind(c)
	if !ok {
		return
	}
	if err := a.svc.Bind(c.Request.Context(), u, channel, target, code, password); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{})
}

// Unbind handles POST /api/user/unbind: authenticate, shape-validate
// {channel,password}, then delegate to the service (channel → password → clear).
func (a *Api) Unbind(c *gin.Context) {
	u, ok := a.resolveUser(c)
	if !ok {
		return
	}
	channel, password, ok := a.bindUnbind(c)
	if !ok {
		return
	}
	if err := a.svc.Unbind(c.Request.Context(), u, channel, password); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeOK(c, gin.H{})
}

// --- body shape validation (v11 think-validate rules, controller level) ---

// bindSendCode shape-validates the send-code body: channel ∈ {phone,email},
// target a non-empty string ≤ maxTargetRunes runes. The phone/email format is
// NOT checked here — that is the service's job (v11 assertPhoneFormat /
// assertEmailFormat run inside UserBindService::sendCode after the controller
// validate).
func (a *Api) bindSendCode(c *gin.Context) (channel, target string, ok bool) {
	raw, ok := bindBody(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", false
	}
	channel, ok = requiredString(raw, "channel", 0)
	if !ok || !isChannel(channel) {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", false
	}
	target, ok = requiredString(raw, "target", maxTargetRunes)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", false
	}
	return channel, target, true
}

// bindBind shape-validates the bind body: channel ∈ {phone,email}, target a
// non-empty string ≤ maxTargetRunes runes, code a non-empty string ≤
// maxCodeRunes runes, password a non-empty string.
func (a *Api) bindBind(c *gin.Context) (channel, target, code, password string, ok bool) {
	raw, ok := bindBody(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", "", "", false
	}
	channel, ok = requiredString(raw, "channel", 0)
	if !ok || !isChannel(channel) {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", "", "", false
	}
	target, ok = requiredString(raw, "target", maxTargetRunes)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", "", "", false
	}
	code, ok = requiredString(raw, "code", maxCodeRunes)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", "", "", false
	}
	password, ok = requiredString(raw, "password", 0)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", "", "", false
	}
	return channel, target, code, password, true
}

// bindUnbind shape-validates the unbind body: channel ∈ {phone,email},
// password a non-empty string.
func (a *Api) bindUnbind(c *gin.Context) (channel, password string, ok bool) {
	raw, ok := bindBody(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", false
	}
	channel, ok = requiredString(raw, "channel", 0)
	if !ok || !isChannel(channel) {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", false
	}
	password, ok = requiredString(raw, "password", 0)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed)
		return "", "", false
	}
	return channel, password, true
}

// bindBody reads the JSON object body once (bounded) and returns it as a map
// of raw values, rejecting a malformed JSON document, a non-object body or an
// over-limit read (all mapped to validation_failed by the caller).
func bindBody(c *gin.Context) (map[string]json.RawMessage, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		return nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, false
	}
	return raw, true
}

// requiredString extracts a required string field, mirroring the v11
// think-validate `require|string` (and optional `max:N`) rules: a missing key,
// an explicit JSON null, a non-string value, an empty string, or a string
// longer than maxRunes (when maxRunes > 0) all fail.
func requiredString(raw map[string]json.RawMessage, key string, maxRunes int) (string, bool) {
	v, present := raw[key]
	if !present || isJSONNull(v) {
		return "", false
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", false
	}
	if s == "" {
		return "", false
	}
	if maxRunes > 0 && utf8.RuneCountInString(s) > maxRunes {
		return "", false
	}
	return s, true
}

func isJSONNull(v json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}

// isChannel reports whether s is one of the two bindable channels (v11
// UserBind validate `in:phone,email`, strict).
func isChannel(s string) bool {
	return s == binding.ChannelPhone || s == binding.ChannelEmail
}

// --- identity / response helpers ---

// resolveUser resolves the member identity and enforces bearerAuth, returning
// false after writing the 401 failure response for a guest or a nil resolver
// (default deny).
func (a *Api) resolveUser(c *gin.Context) (binding.User, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return binding.User{}, false
	}
	u, ok := a.users.ResolveUser(c)
	if !ok || u.ID == 0 {
		a.writeError(c, http.StatusUnauthorized, codeUnauthenticated)
		return binding.User{}, false
	}
	return u, true
}

// writeServiceError maps a service error to the v11 machine code and status.
// Tier 1: the binding package's own sentinels (old_password_incorrect /
// too_many_requests / validation_failed / email_host_not_allowed /
// sms_verify_code_invalid / mail_verify_code_invalid). Tier 2: the code
// sender's channel errors surfaced verbatim by SendCode (v11 SmsService/
// MailService enqueueVerificationCode): sms_not_configured / mail_not_configured
// (403), too_many_requests (429), and the remaining notify-channel sentinels.
// Anything unrecognised is internal_error (500); the underlying error text is
// never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := binding.Code(err); code != "" {
		a.writeError(c, bindingStatusFor(code), code)
		return
	}
	if code := sms.Code(err); code != "" {
		a.writeError(c, sms.HTTPStatus(err), code)
		return
	}
	if code := mail.Code(err); code != "" {
		a.writeError(c, mail.HTTPStatus(err), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, codeInternalError)
}

// bindingStatusFor maps a binding machine code to its HTTP status: every code
// except too_many_requests is 422 (reference/raw/errors.tsv).
func bindingStatusFor(code string) int {
	if code == binding.CodeTooManyRequests {
		return http.StatusTooManyRequests
	}
	return http.StatusUnprocessableEntity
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
// (v11 ApiResponse::ok((object) [], traceId)).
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
	case codeInternalError:
		return "服务器内部错误，请稍后再试"
	case binding.CodeTooManyRequests:
		return "请求过于频繁，请稍后再试"
	case binding.CodeOldPasswordIncorrect:
		return "原密码不正确"
	case binding.CodeEmailHostNotAllowed:
		return "邮箱域名不允许"
	case binding.CodeSmsVerifyCodeInvalid, binding.CodeMailVerifyCodeInvalid:
		return "验证码错误、已过期或已失效"
	case sms.CodeSmsNotConfigured:
		return "未配置短信发送服务"
	case mail.CodeMailNotConfigured:
		return "未配置邮件发送服务"
	default:
		return "内部错误"
	}
}
