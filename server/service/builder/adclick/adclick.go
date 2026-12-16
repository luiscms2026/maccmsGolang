// Package adclick implements the D06 builder slice for the ad click redirect
// `GET /ad/click?t=<token>` (v11 app/common/service/ad/AdClickService.php,
// issue #2308/#2324).
//
// Handle is the only service entry point. It parses the {id,slot,ts}
// AES-256-GCM token (MACENC1 prefix, see token.go), resolves the redirect
// target exclusively from the persisted site configuration (never from request
// parameters — there is no open redirect), records one
// stat_event(ad_click, {slot, link_ts, row_id}) through the D15-ops write
// boundary, and returns the target. Every failure degrades to the "/" fallback:
// an unparseable token, an unknown slot, a missing row or an empty link all
// return "/" without writing an event; a stat_event write failure only logs a
// warning and never changes the redirect (v11 Log::warning, jump unchanged).
//
// Out of scope (integrator / later slices): the HTTP route (GET /ad/click), the
// token-secret provisioning (security.ad_click_token_secret — AdClickTokenService
// secret generation / write-back belongs to the config slice), the lulu-theme
// link resolver against the real site config, and the 15-ops stat_event adapter
// (this package only calls the placeholder StatEventWriter; the production
// adapter is the analytics ingest slice's server-side event entry point, v11
// AnalyticsIngestService::recordServerEvent, the same buffered stat_event path
// as POST /api/events).
package adclick

import (
	"context"
	"strings"

	"go.uber.org/zap"
)

// Fallback is the redirect target when the token is invalid or the link cannot
// be resolved (v11 AdClickService::FALLBACK).
const Fallback = "/"

// AdClickEvent is the stat_event(ad_click) properties payload (v11
// recordServerEvent name "ad_click", properties {slot, link_ts, row_id}):
// LinkTS is the token's ts and RowID is the token's config-row id, so the admin
// event detail can look up the material (issue #2324).
type AdClickEvent struct {
	Slot   string `json:"slot"`
	LinkTS int64  `json:"link_ts"`
	RowID  int64  `json:"row_id"`
}

// LinkResolver resolves the raw redirect target for a slot + config-row id (v11
// LuluThemeConfig::adRowLink). The target comes only from the persisted site
// configuration — never from request parameters — so there is no open redirect
// surface. An unknown slot, a missing row, or a row without a link yields "".
type LinkResolver interface {
	AdRowLink(ctx context.Context, slot string, id int64) (string, error)
}

// EventRecord is one server-side ad_click stat_event write: the event
// properties plus the request context the 15-ops adapter uses to build the
// event ext (visitor id / user id / session / ip / user agent).
type EventRecord struct {
	IP        string
	UserAgent string
	SessionID *string
	VisitorID *string
	UserID    int64
	Event     AdClickEvent
}

// StatEventWriter is the D15-ops stat_event write boundary. The production
// adapter is the analytics ingest slice's server-side event entry point (v11
// AnalyticsIngestService::recordServerEvent — the same buffered stat_event
// path as POST /api/events), which enriches the event ext with the
// visitor/region context. This is a placeholder until 15-ops exposes that entry
// point; this package only ever calls it best-effort (a failure is logged and
// the redirect proceeds unchanged).
type StatEventWriter interface {
	RecordAdClick(ctx context.Context, rec EventRecord) error
}

// Service implements the ad click redirect. Construct with New; the zero value
// is not usable (secret, links and events are set by New).
type Service struct {
	secret string
	links  LinkResolver
	events StatEventWriter
	log    *zap.Logger
}

// Option configures a Service.
type Option func(*Service)

// WithLogger overrides the warning logger (default zap.NewNop).
func WithLogger(log *zap.Logger) Option {
	return func(s *Service) { s.log = log }
}

// New returns a Service that parses tokens with secret, resolves targets via
// links and records ad_click events via events. A nil links is treated as "no
// link" (always Fallback); a nil events drops the event write (no-op).
func New(secret string, links LinkResolver, events StatEventWriter, opts ...Option) *Service {
	s := &Service{
		secret: secret,
		links:  links,
		events: events,
		log:    zap.NewNop(),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Handle resolves one GET /ad/click?t=<token> request to its 302 target (v11
// AdClickService::handle). It never fails: an unparseable token, an unknown
// slot, a missing row, an empty link, or a link-lookup error all return
// Fallback; a stat_event write failure is logged and the resolved target is
// still returned.
//
// The signature keeps the v11 handle() inputs (ip, ua, sessionId, visitorId,
// userId) so the wiring layer can pass them straight through to the 15-ops
// event record; unlike the spec F sketch it returns just the target string,
// because v11 handle() never surfaces an error (every failure degrades to "/").
func (s *Service) Handle(ctx context.Context, token, ip, ua string, sessionID, visitorID *string, userID int64) string {
	parsed := Parse(token, s.secret)
	if parsed == nil {
		return Fallback
	}

	var link string
	if s.links != nil {
		resolved, err := s.links.AdRowLink(ctx, parsed.Slot, parsed.ID)
		if err != nil {
			s.log.Warn("ad_click link lookup failed, redirecting home",
				zap.String("slot", parsed.Slot),
				zap.Int64("row_id", parsed.ID),
				zap.Error(err),
			)
			return Fallback
		}
		link = strings.TrimSpace(resolved)
	}
	if link == "" {
		return Fallback
	}

	if s.events != nil {
		rec := EventRecord{
			IP:        ip,
			UserAgent: ua,
			SessionID: sessionID,
			VisitorID: visitorID,
			UserID:    userID,
			Event: AdClickEvent{
				Slot:   parsed.Slot,
				LinkTS: parsed.TS,
				RowID:  parsed.ID,
			},
		}
		if err := s.events.RecordAdClick(ctx, rec); err != nil {
			s.log.Warn("ad_click stat_event write failed (redirect continues)",
				zap.String("slot", parsed.Slot),
				zap.Int64("row_id", parsed.ID),
				zap.Error(err),
			)
		}
	}
	return link
}
