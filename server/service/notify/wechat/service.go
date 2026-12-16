package wechat

import (
	"context"
	"errors"
	"strings"
	"time"
)

// errNoDispatcher is returned by dispatchBody when no Dispatcher is wired, so
// Receive maps it to BodySuccess (no reply) rather than treating the absence of
// a reply generator as a config failure.
var errNoDispatcher = errors.New("notify/wechat: no dispatcher wired")

// ConfigSource reads the weixin scope. The integrator wires it to the config
// store (v11 ConfigService::get('weixin')); tests use a synthetic source. A
// non-nil error is an infrastructure failure (the config store is down) and is
// propagated to the caller — it is distinct from the protocol failure branches
// (signature/timestamp/parse), which return "closed"/""/"success" and never an
// error.
type ConfigSource interface {
	Settings(ctx context.Context) (Settings, error)
}

// RateLimiter is the fixed-window counter for the wechat_webhook domain (v11
// SocialRateLimiter::incrementFixedWindow, a D11 concern). Increment increments
// the (domain, identity) counter with a windowSeconds TTL and returns the count
// AFTER this increment. A non-nil error means the backing store is unavailable;
// the service treats that as "not rate-limited" — fail open (v11: a Valkey
// blip must not reject every wechat push; the signature is the real boundary).
type RateLimiter interface {
	Increment(ctx context.Context, domain, identity string, windowSeconds int) (count int, err error)
}

// Dispatcher parses the already-verified raw XML body and assembles the reply
// (v11 WechatMessageDispatchService::dispatch — safe XML parse + keyword /
// search / event reply). It is a boundary because the reply generation depends
// on D04 SearchService and D05 UrlRuleService, which the integrator wires; this
// slice only enforces the ordering (verify before parse) and the failure
// mapping. A non-nil error means the body could not be parsed or replied to
// (malformed XML, unsupported type, dependency failure); Receive maps it to the
// opaque BodySuccess and never leaks the reason.
type Dispatcher interface {
	Dispatch(ctx context.Context, rawBody []byte) (content string, err error)
}

// WechatService implements the D12 WeChat Verify/Receive orchestration.
type WechatService struct {
	cfg      ConfigSource
	limiter  RateLimiter
	dispatch Dispatcher
	now      func() time.Time
}

// New returns a WechatService backed by cfg, limiter and dispatch. A nil
// limiter disables rate limiting (no counter is consulted); a nil dispatch
// makes Receive return BodySuccess after a successful signature+timestamp check
// (nothing to reply with, matching a not-yet-wired dispatcher). now defaults to
// time.Now and may be replaced by tests for deterministic timestamp checks.
func New(cfg ConfigSource, limiter RateLimiter, dispatch Dispatcher) *WechatService {
	return &WechatService{cfg: cfg, limiter: limiter, dispatch: dispatch, now: time.Now}
}

// Verify implements GET /api/wechat (v11 Wechat::verify): when disabled it
// returns "closed"; when the source is rate-limited or the signature is invalid
// (including an empty token or a missing parameter) it returns an empty body;
// otherwise it echoes echostr verbatim. The returned body is always served as
// 200 with ContentTypeText; the error is only non-nil on a config-source
// failure.
func (s *WechatService) Verify(ctx context.Context, q Query) (string, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return "", err
	}
	if !cfg.Enabled {
		return BodyClosed, nil
	}

	if s.rateLimited(ctx, q.ClientIP, cfg) {
		return "", nil
	}

	if !verifySignature(cfg.Token, q.Signature, q.Timestamp, q.Nonce) {
		return "", nil
	}

	// Echostr is echoed verbatim — no html-escaping, no tag stripping (v11
	// deliberately diverges from v10). An absent echostr is the empty string.
	return q.Echostr, nil
}

// Receive implements POST /api/wechat (v11 Wechat::receive): when disabled it
// returns "closed"; when the source is rate-limited, the signature is invalid,
// or the timestamp is not fresh it returns "success"; only after the
// signature+timestamp gate passes does it parse the body via the dispatcher,
// and a dispatch failure also returns "success" — the failure reason never
// leaks. The content type is application/xml when the reply starts with
// "<xml>", text/plain otherwise (v11 receive()'s str_starts_with branch).
//
// The returned error is only non-nil on a config-source failure; every other
// outcome is a (body, contentType) pair served as 200.
func (s *WechatService) Receive(ctx context.Context, q Query, rawBody []byte) (content string, contentType string, err error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return "", "", err
	}
	if !cfg.Enabled {
		return BodyClosed, ContentTypeText, nil
	}

	if s.rateLimited(ctx, q.ClientIP, cfg) {
		return BodySuccess, ContentTypeText, nil
	}

	if !verifySignature(cfg.Token, q.Signature, q.Timestamp, q.Nonce) {
		return BodySuccess, ContentTypeText, nil
	}
	// v11 short-circuits: a failed signature skips the timestamp check (and
	// the body parse) entirely; a non-fresh timestamp is the next gate. The
	// dispatcher is never invoked before both pass (先验签后解析).
	if !isTimestampFresh(q.Timestamp, cfg.TimestampToleranceSeconds, s.now()) {
		return BodySuccess, ContentTypeText, nil
	}

	content, err = s.dispatchBody(ctx, rawBody)
	if err != nil {
		return BodySuccess, ContentTypeText, nil
	}
	return content, contentTypeFor(content), nil
}

// dispatchBody calls the dispatcher, tolerating a nil dispatcher (treated as
// "nothing wired -> no reply", which Receive maps to BodySuccess).
func (s *WechatService) dispatchBody(ctx context.Context, rawBody []byte) (string, error) {
	if s.dispatch == nil {
		return "", errNoDispatcher
	}
	return s.dispatch.Dispatch(ctx, rawBody)
}

// settings reads the config source and resolves the rate-limit parameters,
// mirroring v11 WechatSignatureService::resolveRateLimitParams (an invalid
// value is treated as unset and falls back to the defaults).
func (s *WechatService) settings(ctx context.Context) (Settings, error) {
	cfg, err := s.cfg.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	cfg.RateLimitMax, cfg.RateLimitWindowSeconds = resolveRateLimit(cfg.RateLimitMax, cfg.RateLimitWindowSeconds)
	return cfg, nil
}

// rateLimited mirrors v11 WechatSignatureService::isRateLimited: increment the
// fixed-window counter and return whether the count now exceeds the limit. A
// backing-store error fails open (not rate-limited); an empty identity cannot
// be rate-limited.
func (s *WechatService) rateLimited(ctx context.Context, ip string, cfg Settings) bool {
	if s.limiter == nil || ip == "" {
		return false
	}
	count, err := s.limiter.Increment(ctx, RateLimitDomain, ip, cfg.RateLimitWindowSeconds)
	if err != nil {
		return false // fail open
	}
	return count > cfg.RateLimitMax
}

// contentTypeFor mirrors v11 receive(): application/xml when the reply starts
// with "<xml>", text/plain otherwise.
func contentTypeFor(content string) string {
	if strings.HasPrefix(content, "<xml>") {
		return ContentTypeXML
	}
	return ContentTypeText
}

// RateLimitDomain is the fixed-window domain for the wechat_webhook counter
// (v11 WechatSignatureService::RATE_LIMIT_DOMAIN). It must not collide with any
// other social rate-limit domain.
const RateLimitDomain = "wechat_webhook"

// Default rate-limit parameters, mirroring v11 WechatSignatureService::
// RATE_LIMIT_MAX / RATE_LIMIT_WINDOW_SECONDS and the weixin scope definition.
const (
	DefaultRateLimitMax           = 120
	DefaultRateLimitWindowSeconds = 60
)

// Rate-limit bounds mirroring the weixin scope definition
// (rate_limit_max min/max 1..100000, rate_limit_window_seconds min/max
// 1..3600). A value outside its bound is treated as unset and falls back to the
// default (v11 resolveRateLimitParams).
const (
	rateLimitMaxLower = 1
	rateLimitMaxUpper = 100000
	rateLimitWinLower = 1
	rateLimitWinUpper = 3600
)

// resolveRateLimit applies the v11 range/fallback rule for the two rate-limit
// parameters.
func resolveRateLimit(max, window int) (int, int) {
	if max < rateLimitMaxLower || max > rateLimitMaxUpper {
		max = DefaultRateLimitMax
	}
	if window < rateLimitWinLower || window > rateLimitWinUpper {
		window = DefaultRateLimitWindowSeconds
	}
	return max, window
}
