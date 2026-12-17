// Package mail implements the D12 邮件通道 slice: the email verification-code
// ledger (EnqueueVerificationCode stores sha256, VerifyCode is one-time with an
// attempt cap), the signed unsubscribe token, the SMTP-host SSRF guard, the
// synchronous connection test and the read-only admin log list. It mirrors v11
// MailService (app/common/service/mail/MailService.php:67,126,230),
// MailUnsubscribeTokenService, MailHostGuard and SsrfGuard.
//
// Core facts reproduced from v11:
//
//   - EnqueueVerificationCode never stores the plaintext code: it writes
//     hash('sha256', code) into msg.code (varchar 64, always a 64-char hex
//     string). A fresh enqueue first marks every still-unconsumed row for the
//     same (target, scene, type=0) as consumed_at (old code invalidated).
//     driver == "" is "not configured": 403 mail_not_configured, before any
//     rate-limit check or msg write. The actual send is enqueued (mail.send
//     job), never performed inline — Deliver is the only place that calls the
//     Mailer boundary.
//   - VerifyCode returns the single 422 mail_verify_code_invalid for every
//     failure (no row, expired, already consumed, wrong code, attempts
//     exhausted) so an attacker cannot tell which check failed. A successful
//     verify marks consumed_at (one-time); a wrong code increments attempts and
//     marks consumed_at once attempts reaches verify_code_max_attempts.
//   - Unsubscribe verifies an HMAC-SHA256 token with a 30-day TTL
//     (base64url(uid|type|expireAt) . base64url(hex(hmac_sha256(payload,
//     secret)))); any tamper/expiry/malformed token -> 422
//     mail_unsubscribe_token_invalid.
//   - MailHostGuard reuses the shared SsrfGuard CIDR tables: a literal IP or a
//     DNS-resolved candidate inside private/loopback/link-local/169.254.0.0/16
//     /reserved space -> 422 mail_host_blocked on the config-save path
//     (AssertAllowed), or a blocked/connection-failed error on the send path
//     (AssertAllowedForSend, which pins the validated connect IP).
//   - TestConnection is synchronous: it never enqueues a job and never writes
//     msg. AdminListLogs is a read-only msg query; from/to must be paired and
//     within 90 days (validation_failed otherwise).
//
// The package is self-contained: persistence is expressed through the Store
// interface, configuration through ConfigSource, rate limits through
// RateLimiter, DNS through Resolver and outbound mail through Mailer/Dispatcher,
// so the integrator wires the real msg/user tables, config store, social rate
// limiter and queue without editing this package. Tests run against in-memory
// doubles with synthetic values only; no database, cache, network or real data
// is involved and no real mail is ever sent (the Mailer is an interface whose
// production implementation is a test double, not a network SMTP client).
//
// Out of scope for this slice (left to the HTTP adapter, the config domain or
// other slices): request-shape validation, the config.mail save path that calls
// MailHostGuard.AssertAllowed (01 config domain), the unsubscribe_secret
// auto-generation write (01 config domain), the mail.send job consumer that
// calls Deliver (16 jobs domain), template i18n (lang() fallbacks) and the
// notify-copy bridge (enqueueNotificationCopy).
package mail

import (
	"errors"
	"time"
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeValidationFailed mirrors v11 validation_failed (422): an unregistered
	// scene, an invalid test recipient, or a malformed from/to log filter.
	CodeValidationFailed = "validation_failed"
	// CodeMailNotConfigured mirrors v11 mail_not_configured (403): config.mail
	// driver is empty, so sending a verification code is refused before any
	// rate-limit check or msg write.
	CodeMailNotConfigured = "mail_not_configured"
	// CodeMailHostBlocked mirrors v11 mail_host_blocked (422): the SMTP host
	// resolves to a private/loopback/link-local/reserved address (SSRF).
	CodeMailHostBlocked = "mail_host_blocked"
	// CodeMailVerifyCodeInvalid mirrors v11 mail_verify_code_invalid (422): the
	// unified verification-code failure (no row / expired / used / exhausted /
	// mismatch).
	CodeMailVerifyCodeInvalid = "mail_verify_code_invalid"
	// CodeMailUnsubscribeTokenInvalid mirrors v11 mail_unsubscribe_token_invalid
	// (422): the unsubscribe token signature is wrong, malformed or expired.
	CodeMailUnsubscribeTokenInvalid = "mail_unsubscribe_token_invalid"
	// CodeTooManyRequests mirrors v11 too_many_requests (429): a verification
	// code or test-connection fixed-window rate limit was exceeded.
	CodeTooManyRequests = "too_many_requests"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed            = errors.New("notify/mail: validation_failed")
	ErrMailNotConfigured           = errors.New("notify/mail: mail_not_configured")
	ErrMailHostBlocked             = errors.New("notify/mail: mail_host_blocked")
	ErrMailVerifyCodeInvalid       = errors.New("notify/mail: mail_verify_code_invalid")
	ErrMailUnsubscribeTokenInvalid = errors.New("notify/mail: mail_unsubscribe_token_invalid")
	ErrTooManyRequests             = errors.New("notify/mail: too_many_requests")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrMailNotConfigured):
		return CodeMailNotConfigured
	case errors.Is(err, ErrMailHostBlocked):
		return CodeMailHostBlocked
	case errors.Is(err, ErrMailVerifyCodeInvalid):
		return CodeMailVerifyCodeInvalid
	case errors.Is(err, ErrMailUnsubscribeTokenInvalid):
		return CodeMailUnsubscribeTokenInvalid
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (403/422/429), or 0 when err
// is not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrMailNotConfigured):
		return 403
	case errors.Is(err, ErrMailHostBlocked),
		errors.Is(err, ErrMailVerifyCodeInvalid),
		errors.Is(err, ErrMailUnsubscribeTokenInvalid),
		errors.Is(err, ErrValidationFailed):
		return 422
	case errors.Is(err, ErrTooManyRequests):
		return 429
	default:
		return 0
	}
}

// Verification-code scenes, mirroring MailService::SCENE_REGISTER /
// SCENE_FIND_PASSWORD / SCENE_BIND. register, find_password and bind are the
// three registered templates.
const (
	SceneRegister     = "register"
	SceneFindPassword = "find_password"
	SceneBind         = "bind"
)

// TypeEmail is msg.type for the email channel (v11 MailService::TYPE_EMAIL = 0;
// the sms slice uses 1).
const TypeEmail = 0

// Message is the msg ledger row view used by the verification-code slice,
// mirroring the migration columns
// (20260917000004_alter_msg_table_for_mail_codes.php:30).
type Message struct {
	ID         int64      // msg.id
	UserID     int64      // msg.user_id (0 for verification codes)
	Type       int        // msg.type (0 email, 1 sms)
	Scene      string     // msg.scene (register/find_password/bind)
	Status     int        // msg.status (0 pending/failed, 1 sent)
	Target     string     // msg.target (varchar 120)
	Code       string     // msg.code (sha256 hex, varchar 64)
	Content    string     // msg.content (subject, varchar 255)
	CreatedAt  time.Time  // msg.created_at
	ExpiresAt  *time.Time // msg.expires_at (verification codes only)
	Attempts   int        // msg.attempts (verification attempts so far)
	ConsumedAt *time.Time // msg.consumed_at (non-nil = one-time consumed/invalidated)
}

// LogRow is the msg ledger row returned by AdminListLogs, mirroring v11
// MailService::formatLogRow (id/user_id/type/scene/status/target/content/
// created_at).
type LogRow struct {
	ID        int64
	UserID    int64
	Type      int
	Scene     string
	Status    int
	Target    string
	Content   string
	CreatedAt *time.Time
}

// PageResult is the admin-list envelope, mirroring v11 adminListLogs'
// {items, total, page, per_page}.
type PageResult struct {
	Items   []LogRow
	Total   int64
	Page    int
	PerPage int
}

// TestResult mirrors v11 testConnection's {ok, reason}: a boolean plus a
// machine reason string (ok/not_configured/host_blocked/timeout/client_error/
// server_error/connection_failed/test_environment_blocked). It never echoes
// credentials.
type TestResult struct {
	OK     bool
	Reason string
}

// AdminListQuery is the already-shaped query of GET /admin/mail-logs, mirroring
// v11 adminListLogs' parameters. From/To are raw datetime strings ("2006-01-02
// 15:04:05" or "2006-01-02"); their pairing and 90-day bound are validated in
// the service, not the adapter (v11 MailLogAdminListValidate only does
// single-field shape). Type/Status are optional exact filters.
type AdminListQuery struct {
	Page    int
	PerPage int
	Target  string
	Scene   string
	Type    *int
	Status  *int
	From    string
	To      string
}
