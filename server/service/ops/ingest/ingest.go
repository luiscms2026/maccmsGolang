// Package ingest implements the D15 analytics ingest slice: the business rules
// behind the anonymous front-end beacon endpoints `POST /api/pv`,
// `POST /api/heartbeat` and `POST /api/events` (v11
// AnalyticsIngestService). It mirrors the v11 contract for this slice:
//
//   - Key whitelist: `/api/pv` accepts only {session_id, route, content_ref,
//     source}, `/api/heartbeat` only {session_id, route}, `/api/events` only
//     {session_id, events}. Any key outside the whitelist is rejected with
//     validation_failed (v11 Analytics::pv/heartbeat/events array_diff_key).
//   - session_id format is validated against the same pattern v11
//     SessionIdGenerator::isValid accepts (`^[0-9a-f]{32}$`, lowercase hex);
//     an absent session_id is generated server-side (random, never derived
//     from a user id — trade-off 8).
//   - A self-identified crawler User-Agent (DeviceCategoryClassifier::classify
//     == bot) never writes a pageview or a session, but the endpoint still
//     returns the session_id without revealing the classification.
//   - IP is truncated before it reaches the buffer (IpTruncator::truncate:
//     IPv4 /24, IPv6 /48); the raw client IP is never passed to any logger.
//   - Rate limiting is a double fixed-window bucket per endpoint, mirroring
//     guardRate: first the source-IP bucket (IPv6 aggregated to /64 via
//     ClientIp::rateLimitBucket), then the session_id bucket when one is
//     present. Over limit maps to too_many_requests (429), and the limiter is
//     fail-closed (backend unavailable is also too_many_requests, v11 stage
//     19V-3).
//
// Persistence is expressed through injected interfaces (RateLimiter, Buffer,
// ServerMark) so a Valkey adapter can plug in production while MemoryStore
// backs tests. The server-side pageview de-dup marks (RecordServerPV /
// consumeServerMark) and the pending-browse HMAC cookie (mac_ana_pend) live in
// serverpv.go. Out of scope for this slice and left to the integrator:
// region-code resolution (config.analytics.track_region, off by default) and
// the stat_* flush/rollup cron jobs (BufferFlushService).
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 422/429 responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeTooManyRequests  = "too_many_requests"
)

var (
	// ErrValidationFailed is the base sentinel for every 422 rejection in this
	// slice. The more specific sentinels below wrap it so tests can assert a
	// precise rule via errors.Is while Code still collapses to
	// validation_failed.
	ErrValidationFailed = errors.New("ingest: validation_failed")
	// ErrTooManyRequests is the 429 sentinel (guardRate over limit, or a
	// fail-closed rate-limiter backend).
	ErrTooManyRequests = errors.New("ingest: too_many_requests")
)

// Specific validation sentinels (all wrap ErrValidationFailed).
var (
	// ErrNotObject reports a request body that is not a JSON object.
	ErrNotObject = wrapValidation("body must be a JSON object")
	// ErrUnknownKey reports a top-level key outside the endpoint whitelist.
	ErrUnknownKey = wrapValidation("key outside whitelist")
	// ErrSessionIDFormat reports a session_id that does not match the
	// `^[0-9a-f]{32}$` pattern.
	ErrSessionIDFormat = wrapValidation("session_id format invalid")
	// ErrRouteRequired reports a missing or empty route.
	ErrRouteRequired = wrapValidation("route is required")
	// ErrRouteType reports a route that is not a JSON string.
	ErrRouteType = wrapValidation("route must be a string")
	// ErrRouteTooLong reports a route longer than 255 runes.
	ErrRouteTooLong = wrapValidation("route exceeds 255 runes")
	// ErrFieldType reports an optional string field that is present but not a
	// JSON string (an explicit null included).
	ErrFieldType = wrapValidation("field must be a string")
	// ErrFieldTooLong reports an optional string field exceeding its max runes.
	ErrFieldTooLong = wrapValidation("field exceeds maximum length")
	// ErrEventsRequired reports a missing, empty or non-array `events` field.
	ErrEventsRequired = wrapValidation("events must be a non-empty array")
	// ErrEventName reports an event whose `name` is not a JSON string.
	ErrEventName = wrapValidation("event name must be a string")
	// ErrEventNameNotAllowed reports an event name outside the allow-list (or
	// outside the v10 regex when the whitelist switch is off).
	ErrEventNameNotAllowed = wrapValidation("event name not allowed")
	// ErrEventProps reports invalid event properties (not a JSON object, a
	// property key outside the whitelist, or over the per-event byte cap).
	ErrEventProps = wrapValidation("event properties invalid")
	// ErrBatchTooLarge reports an events batch over batch_max_items or
	// batch_max_bytes.
	ErrBatchTooLarge = wrapValidation("event batch too large")
)

func wrapValidation(msg string) error {
	return fmt.Errorf("ingest: %s: %w", msg, ErrValidationFailed)
}

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Config carries the analytics configuration this slice needs. The zero value
// means "all rate limits disabled" for the rate fields; use DefaultConfig for
// the v11 defaults.
type Config struct {
	// RateWindowSec is the fixed-window length in seconds (v11
	// analytics.rate_window_sec). <= 0 disables both buckets.
	RateWindowSec int
	// RateLimitIP is the per source-IP (IPv6 /64) bucket limit (v11
	// analytics.rate_limit_ip). <= 0 disables the IP bucket.
	RateLimitIP int
	// RateLimitVisitor is the per session_id bucket limit (v11
	// analytics.rate_limit_visitor). <= 0 disables the visitor bucket.
	RateLimitVisitor int

	// ServerTrack toggles the server-side pageview de-dup (v11
	// analytics.server_track, off by default = v10). When on, RecordPV consumes
	// the mark RecordServerPV leaves for the same session+route, so a page
	// rendered by the SSR and then re-reported by the front-end beacon counts
	// once, not twice (issue #839 / issues.md D15「SSR 与浏览器同访问不双计」).
	ServerTrack bool

	// EventsWhitelist toggles the v11 analytics.events_whitelist switch
	// (off = v10 regex judgement for event names, no property-key filter).
	EventsWhitelist bool
	// Events is the event-name allow-list when EventsWhitelist is on.
	Events []string
	// EventPropKeys is the property-key allow-list when EventsWhitelist is on.
	EventPropKeys []string
	// EventPropsMaxBytes is the per-event properties JSON byte cap.
	EventPropsMaxBytes int
	// BatchMaxItems is the per-batch event count cap.
	BatchMaxItems int
	// BatchMaxBytes is the per-batch serialized byte cap.
	BatchMaxBytes int
}

// DefaultConfig returns the v11 analytics defaults (ConfigService.php 阶段 16
// "analytics" scope). Rate limits are intentionally high for the capacity
// target documented there; tests override them with small values.
func DefaultConfig() Config {
	return Config{
		RateWindowSec:      60,
		RateLimitIP:        60000,
		RateLimitVisitor:   600,
		EventsWhitelist:    false,
		Events:             []string{"vod_play_start", "vod_play_complete", "vod_favorite", "vod_share", "search_submit", "user_register", "user_login", "ad_click", "page_leave", "ad_impression"},
		EventPropKeys:      []string{"mid", "rid", "type_id", "keyword", "duration", "value", "source", "stay_ms", "path"},
		EventPropsMaxBytes: 2048,
		BatchMaxItems:      50,
		BatchMaxBytes:      65536,
	}
}

// PVRequest is a validated `POST /api/pv` body. SessionID is "" when the key
// was absent (the service then generates one); the decode layer guarantees a
// present session_id is valid.
type PVRequest struct {
	SessionID  string
	Route      string
	ContentRef string
	Source     string
}

// HeartbeatRequest is a validated `POST /api/heartbeat` body. It carries only
// the two whitelisted keys (session_id, route).
type HeartbeatRequest struct {
	SessionID string
	Route     string
}

// EventsRequest is a validated `POST /api/events` body. Events holds the raw
// event objects in input order; per-event validation happens in RecordEvents
// because the allow-lists and byte caps come from Config.
type EventsRequest struct {
	SessionID string
	// Events holds the raw event objects in input order; per-event validation
	// happens in RecordEvents because the allow-lists and byte caps come from
	// Config.
	Events []json.RawMessage
}

// RecordPVResult is the `POST /api/pv` / `POST /api/heartbeat` response
// envelope (v11 {session_id}).
type RecordPVResult struct {
	SessionID string
}

// RecordEventsResult is the `POST /api/events` response envelope
// (v11 {session_id, accepted}).
type RecordEventsResult struct {
	SessionID string
	Accepted  int
}

// Service implements the D15 analytics ingest slice.
type Service struct {
	cfg        Config
	limiter    RateLimiter
	buffer     Buffer
	serverMark ServerMark
	// secret is the HMAC signing secret for the mac_ana_pend pending-browse
	// cookie (v11 uses the database password digest; empty disables the cookie
	// — no cookie is issued or accepted).
	secret string
}

// Option configures a Service.
type Option func(*Service)

// WithServerMark injects the Valkey de-dup boundary (analytics:ss:*/ and
// analytics:pend:* keys). The integrator passes a thin go-redis adapter at
// wiring time; tests use MemoryStore.
func WithServerMark(sm ServerMark) Option {
	return func(s *Service) { s.serverMark = sm }
}

// WithSecret injects the mac_ana_pend HMAC signing secret (v11 derives it from
// the database password). An empty secret disables the cookie: PendingServerPV
// returns "" and ConfirmPendingServerPV always rejects.
func WithSecret(secret string) Option {
	return func(s *Service) { s.secret = secret }
}

// New returns a Service backed by the given limiter and buffer. A nil limiter
// never blocks (no rate limit); a nil buffer drops writes (no-op). The
// server-mark boundary defaults to a no-op (de-dup disabled, over-count
// preserved) unless WithServerMark is supplied; the pending cookie is disabled
// unless WithSecret is supplied.
func New(cfg Config, limiter RateLimiter, buffer Buffer, opts ...Option) *Service {
	if limiter == nil {
		limiter = noopLimiter{}
	}
	if buffer == nil {
		buffer = noopBuffer{}
	}
	s := &Service{cfg: cfg, limiter: limiter, buffer: buffer, serverMark: noopServerMark{}}
	for _, o := range opts {
		o(s)
	}
	if s.serverMark == nil {
		s.serverMark = noopServerMark{}
	}
	return s
}

// RecordPV validates-free business path for one pageview. The request body is
// already key-whitelist / session_id / type validated by DecodePV; this method
// applies the bot short-circuit, the double rate-limit bucket, IP truncation,
// the server-mark de-dup and the buffer write. It mirrors v11
// AnalyticsIngestService::recordPv without the pending-browse cookie (the
// mac_ana_pend cookie is wired through RecordPVWithPending).
func (s *Service) RecordPV(ctx context.Context, ip, userAgent string, req PVRequest) (*RecordPVResult, error) {
	return s.recordPV(ctx, ip, userAgent, req, "")
}

// RecordPVWithPending is RecordPV plus the mac_ana_pend pending-browse cookie.
// When a valid session_id is claimed and the cookie confirms a pending
// server-rendered browse, the browse is written once and the request returns
// without consuming a rate-limit slot (the pending confirm runs before
// guardRate in v11 recordPv). The HTTP adapter reads the mac_ana_pend cookie
// and calls this instead of RecordPV once wired.
func (s *Service) RecordPVWithPending(ctx context.Context, ip, userAgent string, req PVRequest, pendingCookie string) (*RecordPVResult, error) {
	return s.recordPV(ctx, ip, userAgent, req, pendingCookie)
}

// recordPV mirrors v11 AnalyticsIngestService::recordPv in order: bot
// short-circuit → pending-browse confirm (before rate limit) → guardRate →
// server-mark de-dup (after rate limit) → writePv.
func (s *Service) recordPV(ctx context.Context, ip, userAgent string, req PVRequest, pendingCookie string) (*RecordPVResult, error) {
	if isBot(userAgent) {
		return &RecordPVResult{SessionID: resolveSessionID(req.SessionID)}, nil
	}

	// 待确认浏览确认先于限频：真人首访不因限频丢首次浏览。
	if req.SessionID != "" && s.ConfirmPendingServerPV(ctx, pendingCookie, ip, userAgent, req.SessionID) {
		return &RecordPVResult{SessionID: req.SessionID}, nil
	}

	if err := s.guardRate(domainPV, domainPVVisitor, ip, req.SessionID); err != nil {
		return nil, err
	}

	// issue #839：服务端渲染已记过同会话同路由，前端再报一次不重复计数；
	// 一个标记只抵消一次。
	if s.cfg.ServerTrack && req.SessionID != "" && s.consumeServerMark(ctx, req.SessionID, req.Route) {
		return &RecordPVResult{SessionID: req.SessionID}, nil
	}

	return &RecordPVResult{SessionID: s.writePV(ctx, ip, userAgent, req.SessionID, req.Route, req.ContentRef, req.Source)}, nil
}

// RecordHeartbeat is RecordPV for the heartbeat beacon: an independent rate
// domain, no server-mark consumption, and no content_ref/source. It writes one
// ordinary stat_pv (v11 recordHeartbeat).
func (s *Service) RecordHeartbeat(ctx context.Context, ip, userAgent string, req HeartbeatRequest) (*RecordPVResult, error) {
	if isBot(userAgent) {
		return &RecordPVResult{SessionID: resolveSessionID(req.SessionID)}, nil
	}
	if err := s.guardRate(domainHeartbeat, domainHeartbeatVisitor, ip, req.SessionID); err != nil {
		return nil, err
	}
	return &RecordPVResult{SessionID: s.writePV(ctx, ip, userAgent, req.SessionID, req.Route, "", "")}, nil
}

// RecordEvents validates the batch (count/bytes), each event's name and
// properties against Config, then rate-limits (one slot per request, not per
// event) and writes the events. It mirrors v11 recordEvents.
func (s *Service) RecordEvents(ctx context.Context, ip, userAgent string, req EventsRequest) (*RecordEventsResult, error) {
	// guardRate runs before batch validation, matching v11 recordEvents.
	if err := s.guardRate(domainEvents, domainEventsVisitor, ip, req.SessionID); err != nil {
		return nil, err
	}

	if len(req.Events) > s.cfg.BatchMaxItems {
		return nil, ErrBatchTooLarge
	}
	if batchBytes(req.Events) > s.cfg.BatchMaxBytes {
		return nil, ErrBatchTooLarge
	}

	normalized := make([]normalizedEvent, 0, len(req.Events))
	for _, raw := range req.Events {
		ne, err := validateEvent(raw, s.cfg)
		if err != nil {
			return nil, err
		}
		normalized = append(normalized, ne)
	}

	sessionID := resolveSessionID(req.SessionID)
	deviceCategory := Classify(userAgent)
	ipTruncated := Truncate(ip)
	// Events do not carry a source (v11: source is a first-touch-only concept).
	_ = s.buffer.TouchSession(ctx, sessionID, "", deviceCategory, ipTruncated)
	for _, ne := range normalized {
		_ = s.buffer.LogEvent(ctx, sessionID, ne.name, ne.propertiesJSON)
	}
	return &RecordEventsResult{SessionID: sessionID, Accepted: len(normalized)}, nil
}

// guardRate consumes the two fixed-window buckets in v11 order: first the
// source-IP bucket (IPv6 /64 aggregated), then the session_id bucket when a
// session_id is present. It returns ErrTooManyRequests when either bucket is
// over limit.
func (s *Service) guardRate(ipDomain, visitorDomain, ip, sessionID string) error {
	window := s.cfg.RateWindowSec
	if err := s.limiter.Assert(ipDomain, RateLimitBucket(ip), s.cfg.RateLimitIP, window); err != nil {
		return ErrTooManyRequests
	}
	if sessionID != "" {
		if err := s.limiter.Assert(visitorDomain, sessionID, s.cfg.RateLimitVisitor, window); err != nil {
			return ErrTooManyRequests
		}
	}
	return nil
}

// writePV touches the session and logs one pageview, returning the effective
// session id. Buffer write failures are swallowed (v11 Log::error only; the
// beacon must not fail the request).
func (s *Service) writePV(ctx context.Context, ip, userAgent, sessionID, route, contentRef, source string) string {
	sid := resolveSessionID(sessionID)
	deviceCategory := Classify(userAgent)
	ipTruncated := Truncate(ip)
	_ = s.buffer.TouchSession(ctx, sid, source, deviceCategory, ipTruncated)
	_ = s.buffer.LogPageview(ctx, sid, route, contentRef)
	return sid
}

// resolveSessionID returns the claimed session id when present, otherwise a
// freshly generated one (v11 resolveSessionId).
func resolveSessionID(sessionID string) string {
	if sessionID != "" {
		return sessionID
	}
	return GenerateSessionID()
}

// Rate-limit domains mirror v11 guardRate's `analytics_<action>` and
// `analytics_<action>_visitor` keys.
const (
	domainPV               = "analytics_pv"
	domainPVVisitor        = "analytics_pv_visitor"
	domainHeartbeat        = "analytics_heartbeat"
	domainHeartbeatVisitor = "analytics_heartbeat_visitor"
	domainEvents           = "analytics_events"
	domainEventsVisitor    = "analytics_events_visitor"
)

// noopLimiter never blocks (used when no RateLimiter is injected).
type noopLimiter struct{}

func (noopLimiter) Assert(string, string, int, int) error { return nil }

// noopBuffer drops every write (used when no Buffer is injected).
type noopBuffer struct{}

func (noopBuffer) TouchSession(context.Context, string, string, string, string) error { return nil }
func (noopBuffer) LogPageview(context.Context, string, string, string) error          { return nil }
func (noopBuffer) LogEvent(context.Context, string, string, string) error             { return nil }
