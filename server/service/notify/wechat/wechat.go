// Package wechat implements the D12 微信公众号被动回复 slice: the
// WechatService orchestration for `GET /api/wechat` (Verify, the URL
// handshake) and `POST /api/wechat` (Receive, the message/event push),
// mirroring v11 `app/api/controller/Wechat.php:64/96` (verify()/receive())
// and `app/common/service/wechat/WechatSignatureService.php`.
//
// Core facts reproduced from v11:
//
//   - Both entries are anonymous (no UserAuth) and share the same signature
//     algorithm: sort [token, timestamp, nonce], join with "", SHA1, and
//     compare constant-time (v11 hash_equals; v10 used ==, a weakness v11
//     fixed). An empty token makes every signature fail (no "empty-token
//     triple" is ever accepted).
//   - weixin.status=false -> Verify and Receive both return the plain-text
//     "closed" and never compute a signature or parse the body.
//   - Verify: a valid signature echoes echostr verbatim (no html-escaping /
//     tag stripping — v11 deliberately diverges from v10); an invalid
//     signature, a missing signature/timestamp/nonce parameter, an empty
//     token, or a rate-limited source returns an empty body (200).
//   - Receive: rate-limited, invalid signature, or a non-fresh timestamp
//     (non-digit or |now-ts| > tolerance) returns the plain-text "success";
//     the body is parsed ONLY after signature+timestamp pass (先验签后解析),
//     and a parse/dispatch failure also yields "success" — never leaking the
//     failure reason (v11 设计 §5.5).
//   - Rate limiting: domain wechat_webhook, identity = client IP, fixed
//     window (default 120 per 60s, configurable via weixin.rate_limit_max /
//     rate_limit_window_seconds), fail-open on a backing-store error (v11:
//     a Valkey blip must not reject every push; the signature is the real
//     boundary).
//
// The package is self-contained: configuration, the fixed-window rate counter
// and the message dispatch are each a narrow interface, so the integrator can
// wire the real config store, the shared social rate limiter (a D11 concern)
// and the real message dispatch (which depends on D04 SearchService and D05
// UrlRuleService) without editing this package. Tests run against in-memory
// doubles with synthetic values only; no database, cache, network or real data
// is involved.
//
// Out of scope for this slice (left to the HTTP adapter or other slices): the
// message dispatch itself (safe XML parse + keyword/search/event reply —
// app/common/service/wechat/WechatMessageDispatchService), the HTTP route
// registration, the MaintenanceMode 503 gate (v11 does not exempt /api/wechat),
// client-IP resolution (v11 ClientIp::resolve, supplied here as Query.ClientIP),
// and the desensitized warning log on failed signature/timestamp.
package wechat

// Response bodies are plain text and fixed by the v11 contract; they are the
// only two literals an unauthenticated caller can observe, so they must never
// vary with the failure reason (v11 设计 §5.5).
const (
	// BodyClosed is the body returned by both entries when weixin.status=false.
	BodyClosed = "closed"
	// BodySuccess is the opaque "received, no reply" body (WeChat's legal
	// no-op reply) returned by Receive on every failure branch.
	BodySuccess = "success"
)

// Content-Type values, mirroring v11 plainText() and the receive() dispatch
// branch (application/xml when the reply starts with "<xml>", text/plain
// otherwise).
const (
	ContentTypeText = "text/plain; charset=utf-8"
	ContentTypeXML  = "application/xml; charset=utf-8"
)

// Query is the raw query string of GET/POST /api/wechat, mirroring v11
// $request->get() plus the resolved client address. The HTTP adapter fills it
// verbatim; this package performs no query normalization.
type Query struct {
	// Signature is the `signature` parameter (SHA1 hex of the sorted triple).
	Signature string
	// Timestamp is the `timestamp` parameter (decimal Unix seconds).
	Timestamp string
	// Nonce is the `nonce` parameter.
	Nonce string
	// Echostr is the `echostr` parameter, present only on the GET handshake.
	// When absent it is "", which Verify echoes verbatim (matching v11's
	// `isset(...) && is_scalar(...) ? (string)... : ''`).
	Echostr string
	// ClientIP is the resolved client address (v11 ClientIp::resolve), used as
	// the rate-limit identity. Resolution is the adapter's responsibility; this
	// package only uses it as an opaque identity string.
	ClientIP string
}

// Settings is the raw weixin scope as returned by the config store. The wechat
// package owns the business rule that resolves the rate-limit values (v11
// WechatSignatureService::resolveRateLimitParams): a missing or out-of-range
// value is treated as unset and falls back to the defaults.
type Settings struct {
	// Enabled is weixin.status. When false, Verify and Receive both return
	// "closed" and never compute a signature or parse the body.
	Enabled bool
	// Token is weixin.token (secret). Empty token -> every signature fails.
	Token string
	// TimestampToleranceSeconds is weixin.timestamp_tolerance_seconds
	// (POST-only freshness window). The config layer guarantees the default
	// (300) and range (60..3600); the package trusts the value as resolved.
	TimestampToleranceSeconds int
	// RateLimitMax / RateLimitWindowSeconds are weixin.rate_limit_max /
	// weixin.rate_limit_window_seconds. Missing or out-of-range values fall
	// back to DefaultRateLimitMax / DefaultRateLimitWindowSeconds.
	RateLimitMax           int
	RateLimitWindowSeconds int
}
