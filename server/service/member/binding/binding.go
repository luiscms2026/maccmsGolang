// Package binding implements the D08 member slice for contact (phone/email)
// binding. It owns exactly the rules named in the task — the in-site contact
// transfer and its failure rollback, plus the v11 verification order kept
// intact — and nothing else. It mirrors v11 UserBindService
// (app/common/service/UserBindService.php).
//
// The slice is self-contained: the password verifier, the bind-scene code
// verifier/sender, the current-password rate limiter, the email host policy
// inputs and the user-table persistence are all injected ports, so a later
// GORM/Valkey adapter can wire them without touching this package. Tests run
// against an in-memory store with synthetic values only; no database, cache,
// network or real data is involved.
//
// v11 facts reproduced here (see UserBindService class doc, two audit rounds):
//
//   - Occupancy is a silent transfer, not a rejection. After the code
//     verifies, bind() clears whatever row currently holds the phone/email
//     (with no id <> acting-user filter) and then writes it to the acting
//     member, both in one transaction. The user_phone_duplicate /
//     user_email_duplicate codes are register-only and are NOT raised here.
//   - Order is preserved: bind() checks the current password first, then the
//     code; unbind() checks the channel first, then the password; sendCode()
//     checks neither a password nor occupancy.
//   - unbind() needs no code and is idempotent (already-empty column still
//     succeeds).
//
// Out of scope for this slice (kept for later slices / adapters): the actual
// bcrypt/v10 legacy password hash check, the Valkey-backed fixed-window limiter
// and the SMS/Mail code stores, the email host config source, and the HTTP
// status-code mapping (all failures except too_many_requests are 422).
package binding

import "errors"

// Channels recognised by the bind/unbind/send-code paths (v11
// UserBindService::CHANNEL_PHONE / CHANNEL_EMAIL). The column name on the user
// table equals the channel name.
const (
	ChannelPhone = "phone"
	ChannelEmail = "email"
)

// Validation bounds mirroring v11 UserBindService constants.
const (
	// PhoneMinDigits / PhoneMaxDigits mirror PHONE_PATTERN `^\d{5,20}$`.
	PhoneMinDigits = 5
	PhoneMaxDigits = 20
	// EmailMaxLength mirrors EMAIL_MAX_LENGTH: the rune cap on the email
	// (checked with mb_strlen, i.e. utf8 rune count, not bytes).
	EmailMaxLength = 120
)

// Current-password re-authentication rate limit (v11 UserBindService): a
// fixed window of PwdCheckRateMax attempts per PwdCheckRateWindow seconds per
// user id, mirroring UserProfileService::changePassword's existing threshold.
const (
	PwdCheckRateMax    = 5
	PwdCheckRateWindow = 900
)

// pwdCheckDomain is the Valkey window domain for the bind/unbind current-
// password check (v11 'user_bind_pwd_check').
const pwdCheckDomain = "user_bind_pwd_check"

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	CodeOldPasswordIncorrect  = "old_password_incorrect"
	CodeTooManyRequests       = "too_many_requests"
	CodeValidationFailed      = "validation_failed"
	CodeEmailHostNotAllowed   = "email_host_not_allowed"
	CodeSmsVerifyCodeInvalid  = "sms_verify_code_invalid"
	CodeMailVerifyCodeInvalid = "mail_verify_code_invalid"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrOldPasswordIncorrect  = errors.New("binding: old_password_incorrect")
	ErrTooManyRequests       = errors.New("binding: too_many_requests")
	ErrValidationFailed      = errors.New("binding: validation_failed")
	ErrEmailHostNotAllowed   = errors.New("binding: email_host_not_allowed")
	ErrSmsVerifyCodeInvalid  = errors.New("binding: sms_verify_code_invalid")
	ErrMailVerifyCodeInvalid = errors.New("binding: mail_verify_code_invalid")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrOldPasswordIncorrect):
		return CodeOldPasswordIncorrect
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrEmailHostNotAllowed):
		return CodeEmailHostNotAllowed
	case errors.Is(err, ErrSmsVerifyCodeInvalid):
		return CodeSmsVerifyCodeInvalid
	case errors.Is(err, ErrMailVerifyCodeInvalid):
		return CodeMailVerifyCodeInvalid
	default:
		return ""
	}
}
