// Package password implements the D08 「会员改密」 slice: v11
// UserProfileService::changePassword
// (app/common/service/UserProfileService.php:244), which powers
// PUT /api/user/password.
//
// changePassword owns exactly the rules v11 enforces on that endpoint, in the
// v11 order:
//
//  1. a fixed-window brute-force limiter keyed by user id
//     (ratelimit:user_change_password:id:<id>, 5 attempts per 900 seconds)
//     incremented BEFORE the old password is checked, so a wrong attempt is
//     counted whether or not the old password was right; when the backing
//     store (Valkey) is unavailable or the window is exhausted the whole
//     operation fails closed with too_many_requests (429);
//  2. the old password is verified with the same verifier as login
//     (LegacyPasswordVerifier, issue #526 — bcrypt or a v10 legacy md5 form);
//     a miss is old_password_incorrect;
//  3. a new password that verifies against the stored hash — i.e. equals the
//     old password — is validation_failed, not a silent no-op (阶段 7B 返工
//     P3);
//  4. PasswordPolicy strength (8-72 bytes, at least one ASCII letter and one
//     ASCII digit); a weak password is password_too_weak and has no side
//     effect (password unchanged, tokens untouched);
//  5. on success the new bcrypt hash is written, then every live token of the
//     member is invalidated (the already-implemented auth slice's
//     InvalidateAllTokens).
//
// The slice is self-contained: persistence, password verification/hashing,
// token invalidation and the rate limiter are all injected ports (the
// production password verifier is auth.LegacyPasswordVerifier; the production
// hasher is a real bcrypt hasher — the nil-Hasher default is bcrypt at
// bcrypt.DefaultCost, matching utils.BcryptHash; the production token
// invalidator is *member/auth.Service). The HTTP request-shape validation, the
// 422/429 status mapping and the Retry-After header are the integrator's
// concern (待联调).
//
// The operation requires an already-authenticated caller: the member's current
// password hash is supplied by the caller (the auth middleware loads the user),
// mirroring v11 changePassword(User $user, ...), which does not look the user
// up again. The slice deliberately does not re-read the stored hash, so it
// carries v11's same read-then-write TOCTOU: two concurrent changes that both
// read the old hash will each verify against it. This is faithful v11
// behaviour, not a decision.
package password

import "errors"

// Password policy bounds mirroring v11 PasswordPolicy
// (app/common/util/PasswordPolicy.php): 8-72 bytes (bcrypt truncates at 72),
// with at least one ASCII letter and one ASCII digit.
const (
	PasswordMinLen = 8
	PasswordMaxLen = 72
)

// Old-password brute-force limiter (v11 UserProfileService::
// OLD_PASSWORD_RATE_LIMIT_WINDOW / OLD_PASSWORD_RATE_LIMIT_MAX): 5 attempts
// per 900-second fixed window per user id.
const (
	RateLimitMax    = 5
	RateLimitWindow = 900
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings (reference/raw/errors.tsv) so the HTTP adapter can map them 1:1:
// old_password_incorrect / validation_failed / password_too_weak → 422,
// too_many_requests → 429.
const (
	CodeOldPasswordIncorrect = "old_password_incorrect"
	CodePasswordTooWeak      = "password_too_weak"
	CodeValidationFailed     = "validation_failed"
	CodeTooManyRequests      = "too_many_requests"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrOldPasswordIncorrect = errors.New("password: old_password_incorrect")
	ErrPasswordTooWeak      = errors.New("password: password_too_weak")
	ErrValidationFailed     = errors.New("password: validation_failed")
	ErrTooManyRequests      = errors.New("password: too_many_requests")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrOldPasswordIncorrect):
		return CodeOldPasswordIncorrect
	case errors.Is(err, ErrPasswordTooWeak):
		return CodePasswordTooWeak
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return ""
	}
}
