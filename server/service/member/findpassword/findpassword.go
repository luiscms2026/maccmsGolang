// Package findpassword implements the D08 「找回密码」 slice of the member
// password-recovery path (v11 UserFindPasswordService,
// app/common/service/UserFindPasswordService.php). v10 shipped two mutually
// independent recovery flows, both reproduced here:
//
//   - findByQuestion (v10 User::findpass): username + security question +
//     answer + new password x2 + graphic captcha. The captcha is ALWAYS
//     required — no config switch can disable it (v10 findpass unconditionally
//     calls captcha_check). The three fields (name/question/answer) must all
//     hit; when they do not, the single error find_password_answer_mismatch is
//     returned so an attacker cannot distinguish which one was wrong. The
//     answer comparison is byte-for-byte (hash_equals), NOT a SQL collation
//     match: the question/answer columns are utf8mb4_0900_ai_ci, where soft
//     hyphens, zero-width chars, BOM and empty strings compare equal — an
//     account with no security answer (factory empty string) would otherwise
//     be resettable by anyone. An account with no security question/answer
//     therefore fails with the same find_password_answer_mismatch code,
//     leaking nothing.
//   - sendCode + resetByCode (v10 User::findpass_msg/findpass_reset): send a
//     one-time email/phone code to the member's registered email/phone, then
//     reset with code + new password x2. No graphic captcha here — the code
//     channel itself is the identity factor. A target that is not registered
//     returns not_found (explicit, not anti-enumeration: v10 email_err/
//     phone_err semantics). resetByCode finds the member and validates the new
//     password BEFORE consuming the code, so a clearly-invalid submission does
//     not burn the user's single usable code.
//
// Both successful paths call invalidateAllTokens (v11 addition): a password
// recovery is a forced password change that did not verify the old password,
// so — exactly like PUT /api/user/password — every currently-live token of the
// member must die at once. The already-implemented auth slice owns that
// (server/service/member/auth, Service.InvalidateAllTokens); this package
// depends on it only through the injected TokenInvalidator port, so the
// production adapter passes *auth.Service unchanged and tests pass a synthetic
// recording double.
//
// Out of scope for this slice (separate owners / integrator): the HTTP
// request-shape validation (FindPasswordValidate / FindPasswordCodeValidate /
// FindPasswordResetValidate), the HTTP route wiring (/api/auth/find-password*),
// the GORM user-table adapter, the Valkey-backed CaptchaService, the real
// MailService/SmsService (SCENE_FIND_PASSWORD) and their rate limits, and the
// bcrypt hasher. The status column is deliberately NOT checked on any path —
// v11's recovery lookups (findByQuestion / findUserByChannel) match the name
// or contact without a user.status gate, so a pending or banned member can
// still recover their password (faithful v11 behaviour, not a decision).
package findpassword

import "errors"

// Channels recognised by the code path (v11 UserFindPasswordService's
// findUserByChannel: in_array($channel, ['email','phone'], true)). The column
// name on the user table equals the channel name.
const (
	ChannelPhone = "phone"
	ChannelEmail = "email"
)

// Password policy bounds mirroring v11 PasswordPolicy
// (app/common/util/PasswordPolicy.php): 8-72 bytes (bcrypt truncates at 72),
// with at least one ASCII letter and one ASCII digit.
const (
	PasswordMinLen = 8
	PasswordMaxLen = 72
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings (reference/raw/errors.tsv) so the HTTP adapter can map them 1:1.
// sms_not_configured / mail_not_configured / too_many_requests are surfaced by
// the injected code sender (v11 SmsService/MailService enqueueVerificationCode)
// and propagated verbatim by FindPasswordCode; the package defines their
// sentinels so the slice's Code() stays a complete, single mapping point.
const (
	CodeValidationFailed           = "validation_failed"
	CodeNotFound                   = "not_found"
	CodePasswordTooWeak            = "password_too_weak"
	CodeFindPasswordAnswerMismatch = "find_password_answer_mismatch"
	CodeCaptchaInvalid             = "captcha_invalid"
	CodeCaptchaServiceUnavailable  = "captcha_service_unavailable"
	CodeSmsVerifyCodeInvalid       = "sms_verify_code_invalid"
	CodeMailVerifyCodeInvalid      = "mail_verify_code_invalid"
	CodeSmsNotConfigured           = "sms_not_configured"
	CodeMailNotConfigured          = "mail_not_configured"
	CodeTooManyRequests            = "too_many_requests"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed           = errors.New("findpassword: validation_failed")
	ErrNotFound                   = errors.New("findpassword: not_found")
	ErrPasswordTooWeak            = errors.New("findpassword: password_too_weak")
	ErrFindPasswordAnswerMismatch = errors.New("findpassword: find_password_answer_mismatch")
	ErrCaptchaInvalid             = errors.New("findpassword: captcha_invalid")
	ErrCaptchaServiceUnavailable  = errors.New("findpassword: captcha_service_unavailable")
	ErrSmsVerifyCodeInvalid       = errors.New("findpassword: sms_verify_code_invalid")
	ErrMailVerifyCodeInvalid      = errors.New("findpassword: mail_verify_code_invalid")
	ErrSmsNotConfigured           = errors.New("findpassword: sms_not_configured")
	ErrMailNotConfigured          = errors.New("findpassword: mail_not_configured")
	ErrTooManyRequests            = errors.New("findpassword: too_many_requests")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrPasswordTooWeak):
		return CodePasswordTooWeak
	case errors.Is(err, ErrFindPasswordAnswerMismatch):
		return CodeFindPasswordAnswerMismatch
	case errors.Is(err, ErrCaptchaInvalid):
		return CodeCaptchaInvalid
	case errors.Is(err, ErrCaptchaServiceUnavailable):
		return CodeCaptchaServiceUnavailable
	case errors.Is(err, ErrSmsVerifyCodeInvalid):
		return CodeSmsVerifyCodeInvalid
	case errors.Is(err, ErrMailVerifyCodeInvalid):
		return CodeMailVerifyCodeInvalid
	case errors.Is(err, ErrSmsNotConfigured):
		return CodeSmsNotConfigured
	case errors.Is(err, ErrMailNotConfigured):
		return CodeMailNotConfigured
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return ""
	}
}
