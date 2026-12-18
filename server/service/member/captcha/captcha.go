// Package captcha implements the D08 「前台图形验证码与验证码墙通行令牌」
// slice (v11 CaptchaService + VerifyChallengeService,
// app/common/service/captcha/CaptchaService.php and
// app/common/service/captcha/VerifyChallengeService.php, 阶段 19C「图形验证码
// 与找回密码」新增). It owns exactly the two publicly reachable, unauthenticated
// pieces of the captcha wall:
//
//   - Generate: mint a one-time graphic challenge — a random captcha_id plus a
//     PNG data URI — and store the answer hash in Valkey with a TTL
//     (v11 `captcha:<captcha_id>` -> sha256(uppercase(trim(code)))).
//   - Verify: one-time, atomic answer check (GETDEL): the answer is consumed
//     the moment it is read, regardless of whether it matches, so a wrong code
//     or an expired/already-used id both report failure. The comparison is
//     case-insensitive (uppercase before hashing) and constant-time.
//   - Issue: verify a challenge and, on success, mint an opaque, reusable
//     pass token for a captcha-wall domain (search / ai_chat / show), stored in
//     Valkey under `verify:pass:<type>:<sha256(token)>` with
//     pass_token_ttl_seconds. v10 wrote a session flag
//     (`session($type.'_verify','1')`); v11's stateless equivalent is this
//     token, carried on later requests (e.g. `X-Verify-Token` on
//     `GET /api/search`).
//   - Check: non-consuming pass-token validation for a domain (v11
//     VerifyChallengeService::check). It reports only valid/invalid — a Valkey
//     outage means "not verified" (false), never a service error, exactly like
//     v11's catch RedisException → return false.
//
// Failure semantics are deliberately asymmetric and fail-closed: generate /
// verify / issue all return ErrCaptchaServiceUnavailable (HTTP 503) when the
// store is unreachable, so a captcha outage can never be misreported as "wrong
// code" (422) and the wall can never be silently skipped. Check instead returns
// false, because "is this request already verified" failing must keep the
// caller's own gate closed (e.g. search_verification_required 403).
//
// The package is pure logic plus one injected boundary: Store (the Valkey
// GETDEL/GET/SET primitives). The real go-redis/Valkey adapter, the
// ConfigService snapshot, the HTTP route wiring (/api/captcha, /api/verify/check)
// and the D04 SearchApiGuard VerifyChecker adapter are the integrator's job
// (issues.md D08 / inventory.json#D08 gaps). The per-IP generation rate limit
// (v11 SocialRateLimiter, domain captcha_generate, rate_max/rate_window) is a
// shared limiter slice, deliberately out of scope here.
package captcha

import "errors"

// Pass-token domains (v11 VerifyChallengeService::TYPES). `search` is consumed
// by D04 SearchApiGuard (X-Verify-Token), `ai_chat` by the AI chat gate, and
// `show` by the content-list gate. The HTTP adapter validates `type` against
// this set before calling Issue (mirroring VerifyCheckValidate); Issue also
// rejects an unknown type with ErrValidationFailed as a defence in depth.
const (
	TypeSearch = "search"
	TypeAiChat = "ai_chat"
	TypeShow   = "show"
)

var passTokenTypes = map[string]struct{}{
	TypeSearch: {},
	TypeAiChat: {},
	TypeShow:   {},
}

// IsValidType reports whether t is one of the three captcha-wall domains.
func IsValidType(t string) bool {
	_, ok := passTokenTypes[t]
	return ok
}

// Factory defaults of the `captcha` scope (v11 ConfigService::CAPTCHA_DEFAULTS).
// The ConfigProvider resolves these when the stored config omits a key; the
// slice re-applies them on read so a zero Config still yields a working
// captcha (the service has no enable switch — it is always on).
const (
	// DefaultCodeSet is captcha.code_set's factory default (digits only, v10
	// application/extra/captcha.php codeSet).
	DefaultCodeSet = "1234567890"
	// DefaultLength is captcha.length's factory default (4 digits, v10 length).
	DefaultLength = 4
	// DefaultFontSize is captcha.font_size's factory default (16, v10 fontSize).
	DefaultFontSize = 16
	// DefaultTTLSeconds is captcha.ttl_seconds's factory default (1800s —
	// think-captcha Captcha::expire, not overridden by v10 extra/captcha.php).
	DefaultTTLSeconds = 1800
	// DefaultPassTokenTTLSeconds is captcha.pass_token_ttl_seconds's factory
	// default (3600s, a v11-decided value — v10 used a session flag whose
	// lifetime had no fixed seconds value).
	DefaultPassTokenTTLSeconds = 3600
)

// Config is the resolved `captcha` scope snapshot the service needs for one
// operation. The zero value is a fully working captcha with factory defaults
// (normalizeConfig fills them), mirroring v11 ConfigService::get('captcha')
// which always returns defaults. The rate-limit keys (rate_max/rate_window)
// are intentionally absent: generation rate limiting belongs to the shared
// SocialRateLimiter slice, not this package.
type Config struct {
	// CodeSet is the character pool the code is drawn from (captcha.code_set).
	CodeSet string
	// Length is the number of characters (captcha.length), clamped to >= 1.
	Length int
	// FontSize controls the rendered glyph size (captcha.font_size).
	FontSize int
	// UseNoise / UseCurve enable the noise dots / interference curve on the
	// rendered image (captcha.use_noise / use_curve, both default false).
	UseNoise bool
	UseCurve bool
	// TTLSeconds is the challenge answer's lifetime (captcha.ttl_seconds).
	TTLSeconds int
	// PassTokenTTLSeconds is the pass token's lifetime
	// (captcha.pass_token_ttl_seconds).
	PassTokenTTLSeconds int
}

// ConfigProvider returns the resolved captcha config for one request, mirroring
// ConfigService::get('captcha') read fresh per call.
type ConfigProvider func() Config

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings (reference/raw/errors.tsv) so the HTTP adapter maps them 1:1:
// captcha_invalid / validation_failed → 422, captcha_service_unavailable → 503.
const (
	CodeCaptchaInvalid            = "captcha_invalid"
	CodeCaptchaServiceUnavailable = "captcha_service_unavailable"
	CodeValidationFailed          = "validation_failed"
)

// Sentinel errors, comparable via errors.Is.
var (
	ErrCaptchaInvalid            = errors.New("captcha: captcha_invalid")
	ErrCaptchaServiceUnavailable = errors.New("captcha: captcha_service_unavailable")
	ErrValidationFailed          = errors.New("captcha: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrCaptchaInvalid):
		return CodeCaptchaInvalid
	case errors.Is(err, ErrCaptchaServiceUnavailable):
		return CodeCaptchaServiceUnavailable
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Challenge is the Generate result (v11 CaptchaService::generate's
// {captcha_id, image} array). Image is a `data:image/png;base64,...` data URI.
type Challenge struct {
	CaptchaID string
	Image     string
}

// PassToken is the Issue result (v11 VerifyChallengeService::issue's
// {token, expires_in} array). ExpiresIn is the TTL in whole seconds.
type PassToken struct {
	Token     string
	ExpiresIn int
}
