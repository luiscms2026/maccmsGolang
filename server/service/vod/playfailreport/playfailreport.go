// Package playfailreport implements the D02 「播放失败反馈」 rate-limit and
// counter-buffer slice that the pure playfail package leaves to its caller
// (see service/vod/playfail/playfail.go "Out of scope"). It owns exactly the
// three parts named in the task, applied in v11 report() order after a
// successful playfail.Normalize / NormalizeLegacy:
//
//  1. the two SocialRateLimiter fixed-window assertions — the generic IP
//     limit (play_fail_report, 60s/30 per IP) and the per-route limit
//     (play_fail_report_route, 300s/1 per IP per (vod_id,sid,nid));
//  2. the playback-route existence check (routeExists: nid=0 checks only that
//     the (vod_id,sid) source exists; nid!=0 additionally requires that the
//     (vod_id,sid,nid) play URL exists), applied after the rate limits and
//     before any counter write, mirroring v11 report() order;
//  3. the CounterBuffer accumulation — fail increments fail_count and first
//     remembers the client IP as last_fail_ip (v11 PlayFailIpStore::remember
//     + CounterBuffer::incr('vod_play_fail', member, 'fail_count')); switch
//     increments switch_count only.
//
// The package is self-contained and side-effect free: the Valkey fixed-window
// counter (SocialRateLimiter), the DB route lookup (vod_play_source /
// vod_play_url), the counter sink (CounterBuffer) and the last-fail-IP store
// (PlayFailIpStore) are injected ports; tests run against in-memory fakes with
// synthetic values only. No database, cache, network or real data is touched.
//
// Because it consumes the already-normalized playfail.Report produced by
// service/vod/playfail, both native report entries — POST /api/play-fails and
// the deprecated POST /api/vods/{id}/play-fail — converge on this single
// Report call, so no path bypasses the rate limits or the route check.
package playfailreport

import (
	"context"
	"encoding/hex"
	"errors"
	"net/netip"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playfail"
)

// Rate-limit domains and windows, mirroring v11 PlayFailReportService:
// the generic per-IP window (60s / 30) and the per-IP-per-route window
// (300s / 1). Both are asserted through the same injected SocialRateLimiter
// (the v11 class is the single shared fixed-window limiter), which returns a
// non-nil error when the identity exceeds its window; this package maps that
// to ErrTooManyRequests (429 too_many_requests).
const (
	DomainReport = "play_fail_report"       // generic IP limit domain
	DomainRoute  = "play_fail_report_route" // per-IP-per-route limit domain
	IPMax        = 30                       // per-IP window: 30 reports
	IPWindow     = 60                       // per-IP window: 60 seconds
	RouteMax     = 1                        // per-route window: 1 report
	RouteWindow  = 300                      // per-route window: 300 seconds
)

// CounterName is the v11 CounterBuffer name for playback-failure counters
// (config/buffer.php `vod_play_fail`, fields fail_count / switch_count).
const CounterName = "vod_play_fail"

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses
// (too_many_requests -> 429, validation_failed -> 422).
const (
	// CodeValidationFailed reuses the playfail slice's code: the route does
	// not exist (v11 throws validation_failed, not a 404, because the report
	// body is valid but points at a non-existent playback route).
	CodeValidationFailed = playfail.CodeValidationFailed
	// CodeTooManyRequests is 429 in v11: the identity is over its window.
	CodeTooManyRequests = "too_many_requests"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("playfailreport: validation_failed")
	ErrTooManyRequests  = errors.New("playfailreport: too_many_requests")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return ""
	}
}

// RateLimiter is the injected fixed-window limiter (v11 SocialRateLimiter::
// assert). Assert returns a non-nil error when the (domain, identity) pair has
// exceeded `max` within `window` seconds; the service maps that to
// ErrTooManyRequests. Max or Window <= 0 means "no limit" and is the limiter
// implementation's concern (v11 assert returns early).
type RateLimiter interface {
	Assert(domain, identity string, max, window int) error
}

// Router is the injected playback-route existence check (v11
// PlayFailReportService::routeExists). It reports whether the (vodID, sid)
// source exists and, when nid != 0, whether that line's nid play URL exists.
// nid == 0 means "the whole line", so only the source must exist. The
// implementation owns the vod_play_source / vod_play_url lookup and its cache;
// this package only declares the contract and applies it after the rate
// limits, mirroring v11 report() order.
type Router interface {
	RouteExists(ctx context.Context, vodID, sid, nid int) (bool, error)
}

// Counters is the injected async counter sink (v11 CounterBuffer::incr). The
// report path increments either fail_count or switch_count of the
// "vod_id:sid:nid" member under CounterName. v11's CounterBuffer swallows its
// own errors (degrade, never fail the report); the adapter implements that
// policy, so a non-nil error here is surfaced unchanged.
type Counters interface {
	Incr(ctx context.Context, name, member, field string, by int) error
}

// IPStore is the injected last-fail-IP store (v11 PlayFailIpStore::remember).
// A fail event first remembers the (truncated) client IP under the member key
// before the counter increment, so a synchronous buffer flush can already read
// it into vod_play_fail.last_fail_ip. Like v11, the adapter is expected to
// degrade gracefully; a non-nil error is surfaced unchanged.
type IPStore interface {
	Remember(ctx context.Context, member, ip string) error
}

// Service implements the D02 playback-failure report slice: two rate-limit
// assertions, the route-existence check, then the counter/IP write.
type Service struct {
	limiter  RateLimiter
	router   Router
	counters Counters
	ips      IPStore
}

// New returns a Service backed by the given ports. router, counters and ips
// are required (a nil value makes Report panic — there is no safe fallback for
// a missing route check or counter sink); a nil limiter never blocks (rate
// limiting disabled), matching the cards/binding/gbook slices' no-op fallback.
func New(limiter RateLimiter, router Router, counters Counters, ips IPStore) *Service {
	if limiter == nil {
		limiter = noopLimiter{}
	}
	return &Service{
		limiter:  limiter,
		router:   router,
		counters: counters,
		ips:      ips,
	}
}

// noopLimiter is the nil-limiter fallback: never blocks.
type noopLimiter struct{}

func (noopLimiter) Assert(_, _ string, _, _ int) error { return nil }

// Report applies v11 report()'s post-normalization steps, in order:
//
//  1. generic IP limit — domain play_fail_report, identity ip:<bucket>,
//     60s/30;
//  2. per-route limit — domain play_fail_report_route, identity
//     ip:<bucket>:<vod_id>:<sid>:<nid>, 300s/1;
//  3. route existence — non-existent route yields ErrValidationFailed (422);
//  4. counter write — fail remembers the truncated client IP then increments
//     fail_count; switch increments switch_count.
//
// A rate-limit miss yields ErrTooManyRequests (429). Errors from the router,
// counter sink or IP store are returned unchanged (the v11 adapters degrade
// gracefully and only the shared limiter throws too_many_requests).
func (s *Service) Report(ctx context.Context, clientIP string, r playfail.Report) error {
	bucket := RateLimitBucket(clientIP)
	identity := "ip:" + bucket

	if err := s.limiter.Assert(DomainReport, identity, IPMax, IPWindow); err != nil {
		return ErrTooManyRequests
	}
	if err := s.limiter.Assert(DomainRoute, identity+":"+r.Member(), RouteMax, RouteWindow); err != nil {
		return ErrTooManyRequests
	}

	ok, err := s.router.RouteExists(ctx, r.VodID, r.SID, r.NID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrValidationFailed
	}

	member := r.Member()
	if r.RecordsFail() {
		if err := s.ips.Remember(ctx, member, playfail.TruncateIP(clientIP)); err != nil {
			return err
		}
	}
	return s.counters.Incr(ctx, CounterName, member, r.CounterField(), 1)
}

// RateLimitBucket mirrors v11 ClientIp::rateLimitBucket: it aggregates the
// client IP into the bucket used to compute the rate-limit identity.
//
//   - invalid addresses and IPv4 (4-byte) addresses are returned unchanged;
//   - IPv4-mapped IPv6 (::ffff:a.b.c.d) is unmapped to its IPv4 form so a
//     dual-stack deployment does not collapse every IPv4 client into one /64
//     bucket;
//   - any other IPv6 is truncated to its first 64 bits and returned as
//     "<hex-of-first-8-bytes>::/64".
func RateLimitBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr.Is4In6() {
		// IPv4-mapped IPv6 (::ffff:a.b.c.d): unmap to its IPv4 form so a
		// dual-stack deployment does not collapse every IPv4 client into one
		// /64 bucket.
		return addr.Unmap().String()
	}
	if addr.Is4() {
		// Native IPv4: unchanged.
		return ip
	}
	b := addr.As16()
	return hex.EncodeToString(b[:8]) + "::/64"
}
