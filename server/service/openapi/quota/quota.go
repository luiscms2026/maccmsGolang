// Package quota implements the D17 「开放 API 配额 + 限流」 slice:
// OpenApiQuotaService.AssertWithinLimits and its two snapshot readers UsageOn /
// UsageReport, plus the quota middleware that must be mounted after the
// signature-auth middleware (v11 OpenApiQuotaService / OpenApiQuotaMiddleware,
// reference/domains/17-open.md §A3/§C/§D/§G4).
//
// The decision order is fixed: 先限流，后配额 (rate limit first, then quota).
// The rate limit is a short-term protective gate (keep the backend from being
// swamped); the quota is the per-day business usage ceiling. A request that the
// rate limiter rejects never reaches the quota INCR, so being rate-limited does
// not consume the day's quota — otherwise a client that retries after every
// too_many_requests (the response carries Retry-After) would burn its whole
// daily quota without ever being served, which is unfair to third-party retry
// strategies.
//
// The quota counter uses a single Valkey Lua script (INCR + first-hit EXPIRE,
// fixed window) — never GET-then-SET — so the read-check-set is atomic across
// processes and goroutines. On the first INCR of a window the key TTL is set
// (2 days for the quota counters, the caller's window for the rate-limit
// counter); the post-INCR count is returned and compared in-process. A quota
// over-limit request INCRs the separate rejected counter and returns
// open_app_quota_exceeded (429); the over-limit INCR is still counted (the
// v11 fixed-window "INCR then compare" convention, no pre-check GET).
//
// Failure semantics (v11):
//
//   - rate-limit failure, including Valkey unavailable, is fail-closed:
//     too_many_requests 429 with Retry-After (阶段 19V-3). The rate limit is a
//     protective gate, so an unreadable counter must mean "deny".
//   - quota-counter failure (the quota INCR or the rejected INCR) propagates
//     the raw Store error unchanged — the quota is a business fairness ceiling,
//     not a security boundary, so Valkey connection errors surface to the
//     framework (no downgrade), exactly like the rest of the codebase's Valkey
//     callers (17-open.md §C「不降级」).
//   - daily_quota <= 0 means "unlimited": the quota INCR is skipped entirely,
//     so UsageOn reads used=0/rejected=0 for such apps (a known limitation
//     documented in v11).
//   - Valkey restart clears the counters (availability over precision): the
//     day's consumed usage is "restored for free" once, accepted as a direct
//     consequence of keeping the counters in Valkey rather than a synchronous
//     store (17-open.md §C「可用性优先」).
//
// Key layout (mirroring v11 SocialRateLimiter::key, which the PHP quota service
// reuses — the Go social/ratelimit port does not export its INCR/peek, so this
// package owns the same single Lua script; see the P2 note in the delivery
// record about future export to avoid two copies):
//
//	ratelimit:openapi_call:<appID>                 — rate-limit counter
//	ratelimit:openapi_quota:<appID>:<Ymd>          — quota used counter
//	ratelimit:openapi_quota_rejected:<appID>:<Ymd> — quota rejected counter
//
// with an optional store-level physical prefix (v11 `cmsai:`) applied by the
// service before the Store call.
//
// The day boundary is the site-timezone (Asia/Shanghai, UTC+8 fixed — China has
// no DST) natural day, mirroring v11 date('Ymd') under the PHP default timezone
// and the same convention as service/ai/quota and service/aichat/chat.
//
// UsageReport reads today's value live from Valkey and, for every earlier day,
// consults the open_app_quota_daily archive table first (v11
// usageOnWithArchiveFallback): an archived (app_id, date) row is authoritative;
// only when no row is archived yet does it fall back to the live Valkey peek.
// This keeps the usage endpoint populated for days older than the Valkey
// 2-day key TTL, provided open-app-quota:archive runs on schedule.
//
// The slice is self-contained: the Valkey command surface is the narrow Store
// interface and the archive read is the narrow ArchiveReader interface, so the
// production go-redis adapter (redis.go), the GORM archive adapter (archive.go)
// and test fakes are interchangeable. No HTTP layer, logger, registry or config
// store is touched. Wiring the real client and mounting the middleware after
// auth are the integrator's serial steps (组件不等于整站).
package quota

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// Counter domains, mirroring v11 OpenApiQuotaService's RATE_LIMIT_DOMAIN /
// QUOTA_DOMAIN / QUOTA_REJECTED_DOMAIN (17-open.md §D lists them as the
// rate-limit/配额 domains). They are exported so the middleware, the HTTP
// adapter and tests can build the same keys without duplicating the strings.
const (
	// DomainRateLimit is the rate-limit counter domain (identity = "<appID>").
	DomainRateLimit = "openapi_call"
	// DomainQuota is the quota-used counter domain (identity = "<appID>:<Ymd>").
	DomainQuota = "openapi_quota"
	// DomainRejected is the quota over-limit rejection counter domain
	// (identity = "<appID>:<Ymd>").
	DomainRejected = "openapi_quota_rejected"
)

// QuotaKeyTTL is the quota counter key TTL: 2 days (v11 QUOTA_KEY_TTL = 172800
// seconds). Two days rather than one leaves margin for open-app-quota:archive to
// read "today" and "yesterday" from Valkey even when the archive runs late.
const QuotaKeyTTL = 172800 * time.Second

// UsageReport day bounds and default (v11 OpenApiQuotaService USAGE_MIN_DAYS /
// USAGE_MAX_DAYS / USAGE_DEFAULT_DAYS). The lower bound rejects days<=0 (an
// empty/ambiguous range) and the upper bound caps a single request from issuing
// dozens of Valkey peek + archive reads.
const (
	UsageMinDays     = 1
	UsageMaxDays     = 90
	UsageDefaultDays = 7
)

// Machine codes (reference/raw/errors.tsv: TooManyRequests 429,
// OpenAppQuotaExceeded 429, ValidationFailed 422).
const (
	// CodeTooManyRequests is the v11 too_many_requests machine string (429 with
	// Retry-After) for a rate-limit rejection.
	CodeTooManyRequests = "too_many_requests"
	// CodeQuotaExceeded is the v11 open_app_quota_exceeded machine string (429).
	CodeQuotaExceeded = "open_app_quota_exceeded"
	// CodeValidationFailed is the v11 validation_failed machine string (422) for
	// an out-of-range days argument to UsageReport.
	CodeValidationFailed = "validation_failed"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code/HTTPStatus map them back to their v11 machine codes.
var (
	// ErrQuotaExceeded mirrors v11 open_app_quota_exceeded (429): the day's
	// quota is exhausted. The over-limit request has already been INCRed into
	// the used counter and the rejected counter, so the caller can retry and the
	// counts keep rising (v11 fixed-window convention).
	ErrQuotaExceeded = errors.New("openapi/quota: open_app_quota_exceeded")
	// ErrRateLimited is the sentinel for a rate-limit rejection (v11
	// too_many_requests 429 with Retry-After). RateLimitError carries the
	// per-call Retry-After and Is-matches this sentinel.
	ErrRateLimited = errors.New("openapi/quota: too_many_requests")
	// ErrValidationFailed mirrors v11 validation_failed (422): UsageReport was
	// given a days value outside [UsageMinDays, UsageMaxDays].
	ErrValidationFailed = errors.New("openapi/quota: validation_failed")
)

// RateLimitError carries the Retry-After duration for a rate-limit rejection.
// It Is-matches ErrRateLimited regardless of the per-call Retry-After value, so
// errors.Is(err, ErrRateLimited) is the uniform too_many_requests test.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string { return "openapi/quota: too_many_requests" }

// Is reports whether target is ErrRateLimited (the machine-code-agnostic
// sentinel), so the Retry-After-carrying concrete value matches errors.Is.
func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimited }

// Code returns the v11 machine code of err, or "" when err is not one of this
// package's known rejections (an infrastructure error, e.g. a raw Store error
// from the quota INCR). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrQuotaExceeded):
		return CodeQuotaExceeded
	case errors.Is(err, ErrRateLimited):
		return CodeTooManyRequests
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// HTTPStatus maps err to its HTTP status. Rate-limit and quota rejections are
// 429; a bad UsageReport days argument is 422; everything else (including a raw
// Store error) is 500.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrQuotaExceeded), errors.Is(err, ErrRateLimited):
		return http.StatusTooManyRequests
	case errors.Is(err, ErrValidationFailed):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// RetryAfter returns the Retry-After duration carried by a rate-limit rejection,
// or 0 when err is not one.
func RetryAfter(err error) time.Duration {
	var e *RateLimitError
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// UsageSnapshot is one (app, day) quota usage snapshot, mirroring the v11
// usageOn return shape {date, used, rejected}. used counts every request that
// reached the quota-decision stage (including the over-limit one and every
// retry after it); rejected counts the subset of those that were rejected for
// exceeding the quota. used - rejected is the number actually served. A
// daily_quota<=0 app always reads 0/0 (its quota INCR was skipped).
type UsageSnapshot struct {
	Date     string // Ymd form, e.g. "20260920"
	Used     int64
	Rejected int64
}

// Store is the Valkey boundary for the quota counters. IncrementFixedWindow is
// the single INCR + first-hit EXPIRE Lua script (the atomic read-check-set the
// spec §A3 requires); Peek reads without incrementing; TTL supplies the
// remaining window for Retry-After. A production adapter runs the Lua against
// go-redis; test fakes reproduce the exact semantics with a mutex + map.
type Store interface {
	// IncrementFixedWindow atomically INCRs the counter at key and, when this
	// is the first call of the window (count == 1), sets its TTL. It returns
	// the post-INCR count. Implementations must use a single INCR + first-hit
	// EXPIRE Lua script so concurrent calls cannot race a read-then-write.
	IncrementFixedWindow(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// Peek returns the current counter value at key without incrementing. A
	// missing key reads 0 (v11 peek's `?? 0`: indistinguishable from "never
	// counted" or "previous window expired").
	Peek(ctx context.Context, key string) (int64, error)
	// TTL returns the remaining TTL of key, or 0 when the key is absent or
	// persistent.
	TTL(ctx context.Context, key string) (time.Duration, error)
}

// ArchiveReader is the archive-table read boundary for UsageReport's past-day
// fallback (v11 OpenApiQuotaService::usageOnWithArchiveFallback reads
// open_app_quota_daily before falling back to the live Valkey peek). The
// production adapter (archive.go) queries the (app_id, date) unique index; a
// nil ArchiveReader means "no archive wired", so UsageReport falls back to the
// live peek for every past day (acceptable for a slice not yet wired to MySQL).
type ArchiveReader interface {
	// Find returns the archived snapshot for (appID, ymd), or found=false when
	// no row exists. A read error (connection failure) is returned unchanged —
	// v11 lets the Db::find exception propagate rather than silently masking a
	// database outage with a live-peek fallback.
	Find(ctx context.Context, appID uint64, ymd int) (snap *UsageSnapshot, found bool, err error)
}

// siteLocation is the site-timezone day boundary (Asia/Shanghai, UTC+8 fixed —
// China has no DST). The Ymd day key is computed in this zone, mirroring v11
// date('Ymd') under the PHP Asia/Shanghai default timezone.
var siteLocation = time.FixedZone("Asia/Shanghai", 8*3600)

// OpenApiQuotaService implements the v11 OpenApiQuotaService decision (spec §A3/
// §C/§F): AssertWithinLimits (先限流后配额) plus the two snapshot readers
// UsageOn / UsageReport. It is safe for concurrent use; the atomicity lives in
// the Store's Lua script.
type OpenApiQuotaService struct {
	store   Store
	archive ArchiveReader
	prefix  string
	now     func() time.Time
	loc     *time.Location
}

// Option configures an OpenApiQuotaService.
type Option func(*OpenApiQuotaService)

// WithClock overrides the time source (default time.Now). Tests use it to pin
// the day boundary deterministically.
func WithClock(now func() time.Time) Option {
	return func(s *OpenApiQuotaService) { s.now = now }
}

// WithLocation overrides the site-timezone day boundary (default Asia/Shanghai).
func WithLocation(loc *time.Location) Option {
	return func(s *OpenApiQuotaService) { s.loc = loc }
}

// WithPrefix sets the store-level physical key prefix applied to every counter
// key (v11 `cmsai:`). It may be empty (tests) or an extra project/environment
// isolation layer.
func WithPrefix(prefix string) Option {
	return func(s *OpenApiQuotaService) { s.prefix = prefix }
}

// WithArchive wires the archive-table reader used by UsageReport's past-day
// fallback. A nil reader is allowed and disables the fallback (every day reads
// live Valkey), which is the correct behaviour for a slice not yet wired to
// MySQL. The GORM adapter in archive.go is the production implementation.
func WithArchive(r ArchiveReader) Option {
	return func(s *OpenApiQuotaService) { s.archive = r }
}

// New returns an OpenApiQuotaService over store. A nil store is a programming
// error and panics on first use only when the quota path runs — the rate-limit
// path with rateMax<=0 && windowSec<=0 and a daily_quota<=0 short-circuit before
// touching the store, mirroring the "no limit" configuration being observable
// without Valkey.
func New(store Store, opts ...Option) *OpenApiQuotaService {
	s := &OpenApiQuotaService{
		store: store,
		now:   time.Now,
		loc:   siteLocation,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// AssertWithinLimits runs the fixed decision order (v11
// OpenApiQuotaService::assertWithinLimits): rate limit first, then quota. A
// rate-limit rejection returns ErrRateLimited (too_many_requests) and never
// reaches the quota INCR, so being rate-limited does not consume the daily
// quota. dailyQuota<=0 means "unlimited" and skips the quota entirely. A quota
// over-limit INCRs the rejected counter and returns ErrQuotaExceeded. The
// rate-limit counter failure is fail-closed (ErrRateLimited); the quota-counter
// failure propagates the raw Store error unchanged (no downgrade).
func (s *OpenApiQuotaService) AssertWithinLimits(ctx context.Context, appID uint64, dailyQuota, rateMax, windowSec int) error {
	// 先限流: a rate-limited request must not reach the quota INCR below.
	if err := s.assertRateLimit(ctx, appID, rateMax, windowSec); err != nil {
		return err
	}

	// 后配额: daily_quota<=0 means unlimited — no Valkey write at all.
	if dailyQuota <= 0 {
		return nil
	}

	identity := strconv.FormatUint(appID, 10) + ":" + s.today()
	count, err := s.store.IncrementFixedWindow(ctx, s.physicalKey(counterKey(DomainQuota, identity)), QuotaKeyTTL)
	if err != nil {
		// Quota-counter failure propagates (no downgrade, 17-open.md §C).
		return err
	}

	if count > int64(dailyQuota) {
		// The over-limit attempt is still counted in `used` (this INCR), and a
		// separate rejected counter records the rejection.
		if _, err := s.store.IncrementFixedWindow(ctx, s.physicalKey(counterKey(DomainRejected, identity)), QuotaKeyTTL); err != nil {
			return err
		}
		return ErrQuotaExceeded
	}
	return nil
}

// assertRateLimit implements the 先限流 gate (v11 SocialRateLimiter::assert,
// which OpenApiQuotaService reuses for the openapi_call domain). max<=0 or
// windowSec<=0 means "no limit" (v11 assert's guard against EXPIRE 0 deleting
// the key immediately). The INCR counter failure is fail-closed (阶段 19V-3):
// an unreadable counter maps to ErrRateLimited with the full window as the
// Retry-After fallback, never a raw 500.
func (s *OpenApiQuotaService) assertRateLimit(ctx context.Context, appID uint64, max, windowSec int) error {
	if max <= 0 || windowSec <= 0 {
		return nil
	}

	key := s.physicalKey(counterKey(DomainRateLimit, strconv.FormatUint(appID, 10)))
	count, err := s.store.IncrementFixedWindow(ctx, key, time.Duration(windowSec)*time.Second)
	if err != nil {
		return &RateLimitError{RetryAfter: time.Duration(windowSec) * time.Second}
	}

	if count > int64(max) {
		return &RateLimitError{RetryAfter: s.retryAfter(ctx, key, windowSec)}
	}
	return nil
}

// UsageOn reads the quota snapshot for one (app, ymd) without counting (v11
// OpenApiQuotaService::usageOn / peek). ymd is the YYYYMMDD integer (the
// open_app_quota_daily.date shape and the same integer the archive command
// passes). The date in the returned snapshot is the zero-padded Ymd string.
func (s *OpenApiQuotaService) UsageOn(ctx context.Context, appID uint64, ymd int) (*UsageSnapshot, error) {
	identity := strconv.FormatUint(appID, 10) + ":" + strconv.Itoa(ymd)
	used, err := s.store.Peek(ctx, s.physicalKey(counterKey(DomainQuota, identity)))
	if err != nil {
		return nil, err
	}
	rejected, err := s.store.Peek(ctx, s.physicalKey(counterKey(DomainRejected, identity)))
	if err != nil {
		return nil, err
	}
	return &UsageSnapshot{Date: strconv.Itoa(ymd), Used: used, Rejected: rejected}, nil
}

// UsageReport reads the quota snapshots for the last `days` calendar days
// (inclusive of today), newest first (v11 OpenApiQuotaService::usageReport).
// days must be within [UsageMinDays, UsageMaxDays]; otherwise ErrValidationFailed
// is returned (v11 assertDays). The HTTP adapter maps the "days absent" query to
// UsageDefaultDays.
//
// Today (offset 0) is always read live from Valkey. Every earlier day consults
// the open_app_quota_daily archive first and only falls back to the live peek
// when no row is archived yet (v11 usageOnWithArchiveFallback), so days older
// than Valkey's 2-day key TTL still resolve once open-app-quota:archive has run.
func (s *OpenApiQuotaService) UsageReport(ctx context.Context, appID uint64, days int) ([]UsageSnapshot, error) {
	if days < UsageMinDays || days > UsageMaxDays {
		return nil, ErrValidationFailed
	}

	now := s.now().In(s.loc)
	items := make([]UsageSnapshot, 0, days)
	for offset := 0; offset < days; offset++ {
		ymd := ymdInt(now.Add(-time.Duration(offset) * 86400 * time.Second))
		var (
			snap *UsageSnapshot
			err  error
		)
		if offset == 0 {
			snap, err = s.UsageOn(ctx, appID, ymd)
		} else {
			snap, err = s.usageOnWithArchiveFallback(ctx, appID, ymd)
		}
		if err != nil {
			return nil, err
		}
		items = append(items, *snap)
	}
	return items, nil
}

// usageOnWithArchiveFallback implements v11 usageOnWithArchiveFallback: read the
// open_app_quota_daily row for (appID, ymd) first; when present it is
// authoritative (returned as-is); otherwise fall back to the live Valkey peek.
// An archive read error propagates (v11 lets the Db::find exception surface
// rather than masking a DB outage with a live-peek fallback). When no archive
// reader is wired, this degenerates to the live peek for every past day.
func (s *OpenApiQuotaService) usageOnWithArchiveFallback(ctx context.Context, appID uint64, ymd int) (*UsageSnapshot, error) {
	if s.archive != nil {
		snap, found, err := s.archive.Find(ctx, appID, ymd)
		if err != nil {
			return nil, err
		}
		if found {
			return snap, nil
		}
	}
	return s.UsageOn(ctx, appID, ymd)
}

// retryAfter returns the Retry-After for a rate-limit rejection: the key's
// remaining TTL when positive, otherwise the whole window (v11 ttl() + max(1, …)
// convention).
func (s *OpenApiQuotaService) retryAfter(ctx context.Context, key string, windowSec int) time.Duration {
	ttlSec := windowSec
	if d, err := s.store.TTL(ctx, key); err == nil {
		ttlSec = int(d / time.Second)
	}
	return time.Duration(retryAfterSeconds(ttlSec, windowSec)) * time.Second
}

// retryAfterSeconds mirrors v11's `max(1, ttl ?: window)`: at least one second,
// and the whole window when the remaining TTL is unknown/non-positive.
func retryAfterSeconds(ttlSec, window int) int {
	s := ttlSec
	if s <= 0 {
		s = window
	}
	if s < 1 {
		s = 1
	}
	return s
}

// counterKey builds the logical INCR counter key: ratelimit:<domain>:<identity>
// (v11 SocialRateLimiter::key).
func counterKey(domain, identity string) string {
	return "ratelimit:" + domain + ":" + identity
}

// physicalKey applies the store-level prefix to a logical key.
func (s *OpenApiQuotaService) physicalKey(key string) string {
	return s.prefix + key
}

// today returns the current Ymd string in the site timezone (v11
// date('Ymd', Clock::now())).
func (s *OpenApiQuotaService) today() string {
	return s.now().In(s.loc).Format("20060102")
}

// ymdInt returns the YYYYMMDD integer for t in t's own location. Callers pass a
// time already converted to the site timezone (s.now().In(s.loc)).
func ymdInt(t time.Time) int {
	return t.Year()*10000 + int(t.Month())*100 + t.Day()
}
