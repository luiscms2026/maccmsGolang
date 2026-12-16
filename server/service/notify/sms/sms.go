// Package sms implements the D12 短信通道 slice: the SMS verification-code
// enqueue/verify flow and the admin connection test, mirroring v11 SmsService
// (app/common/service/sms/SmsService.php:65-261) together with the explicit
// driver registry (app/common/service/sms/SmsDriverRegistry.php) and the three
// provider drivers (AliyunSmsDriver / TencentSmsDriver / TencentV5SmsDriver).
//
// Core facts reproduced from v11:
//
//   - EnqueueVerificationCode validates the scene against the registered set
//     (register/bind/find_password — validation_failed otherwise), then
//     requires a configured driver (empty driver -> 403 sms_not_configured),
//     rate-limits per target (domain sms_verify_code) and the global hourly
//     cap (domain sms_hourly, identity global), generates a 6-digit code,
//     stores only hash('sha256', code) in msg.code (varchar 64 — the plaintext
//     never persists), invalidates any unconsumed prior (target, scene) code,
//     writes one msg row (type=1) and enqueues one sms.send job. The code only
//     leaves the service inside the queued job payload.
//   - VerifyCode reads the latest unconsumed (target, scene, type=1) row and
//     rejects a missing row, an expired row, or a mismatched hash with the
//     single unified machine code sms_verify_code_invalid (422) — no detail is
//     leaked to help brute-forcing. A correct hash marks consumed_at (one-time
//     use); a wrong hash increments attempts and marks consumed_at once
//     attempts reaches verify_code_max_attempts.
//   - resolveDriver is an explicit registry match (aliyun/tencent/tencent_v5):
//     an unregistered driver is sms_driver_invalid (422) — never a class name
//     assembled from the config value.
//   - TestConnection is synchronous: it never enqueues a job and never writes a
//     msg row (it is not a real business send). It reuses the same driver
//     resolution and credential assembly and maps send failures to
//     {ok:false, reason} without echoing any credentials.
//   - The three drivers all send through the injected HTTPClient boundary (the
//     SafeHttpClient equivalent); tencent_v5 judges success by response
//     result === 0 (v10's ErrorCode bug is not copied). Real outbound requests
//     are zero in this slice: the HTTPClient is a test double here and the
//     production wiring is the integrator's.
//
// The package is self-contained: persistence (msg table), rate limiting, queue
// enqueue and outbound HTTP are all expressed as interfaces so the integrator
// can wire the GORM msg adapter, the shared social rate limiter (a D11
// concern), the 16-jobs sms.send queue and the real SafeHttpClient without
// editing this package. Tests run against in-memory doubles with synthetic
// values only; no database, cache, network or real data is involved.
//
// Out of scope for this slice (left to the HTTP adapter or other slices): the
// HTTP routes (POST /api/auth/register/code, POST /api/auth/find-password/code,
// POST /api/user/bind/send-code — domain 08; POST /admin/config/sms/test —
// domain 01), the config.sms save-time driver registration check
// (assertSmsDriverRegistered, domain 01), and the sms.send job consumer that
// calls Deliver + MarkFailed (domain 16 jobs).
package sms

import "errors"

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeValidationFailed mirrors v11 validation_failed (422): an unregistered
	// verification scene.
	CodeValidationFailed = "validation_failed"
	// CodeSmsDriverInvalid mirrors v11 sms_driver_invalid (422): config.sms.driver
	// is not one of the registered driver codes.
	CodeSmsDriverInvalid = "sms_driver_invalid"
	// CodeSmsVerifyCodeInvalid mirrors v11 sms_verify_code_invalid (422): the
	// code is missing, expired, already used, attempt-capped, or mismatched.
	CodeSmsVerifyCodeInvalid = "sms_verify_code_invalid"
	// CodeSmsNotConfigured mirrors v11 sms_not_configured (403): config.sms.driver
	// is empty (SMS channel not enabled).
	CodeSmsNotConfigured = "sms_not_configured"
	// CodeTooManyRequests mirrors v11 too_many_requests (429): a verification or
	// connection-test rate limit was exceeded.
	CodeTooManyRequests = "too_many_requests"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed     = errors.New("notify/sms: validation_failed")
	ErrSmsDriverInvalid     = errors.New("notify/sms: sms_driver_invalid")
	ErrSmsVerifyCodeInvalid = errors.New("notify/sms: sms_verify_code_invalid")
	ErrSmsNotConfigured     = errors.New("notify/sms: sms_not_configured")
	ErrTooManyRequests      = errors.New("notify/sms: too_many_requests")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrSmsDriverInvalid):
		return CodeSmsDriverInvalid
	case errors.Is(err, ErrSmsVerifyCodeInvalid):
		return CodeSmsVerifyCodeInvalid
	case errors.Is(err, ErrSmsNotConfigured):
		return CodeSmsNotConfigured
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (422/403/429), or 0 when err
// is not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrValidationFailed),
		errors.Is(err, ErrSmsDriverInvalid),
		errors.Is(err, ErrSmsVerifyCodeInvalid):
		return 422
	case errors.Is(err, ErrSmsNotConfigured):
		return 403
	case errors.Is(err, ErrTooManyRequests):
		return 429
	default:
		return 0
	}
}
