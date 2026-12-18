package provide

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/content"
)

// Machine codes carried by this package's errors (reference/raw/errors.tsv:
// ProvideDisabled 403, Unauthenticated 401, NotFound 404, TooManyRequests 429).
const (
	// CodeProvideDisabled is the v11 provide_disabled machine string (403):
	// the enabled_<t> site switch is off.
	CodeProvideDisabled = "provide_disabled"
	// CodeUnauthenticated is the v11 unauthenticated machine string (401):
	// the site `?key=` token gate rejected the key (auth_<t> on, token empty or
	// hash_equals mismatch).
	CodeUnauthenticated = "unauthenticated"
	// CodeNotFound is the v11 not_found machine string (404): an unknown `:type`
	// (only vod/art/manga are valid).
	CodeNotFound = "not_found"
	// CodeTooManyRequests is the v11 too_many_requests machine string (429):
	// the per-(type, client-ip) fixed-window rate limit was exceeded.
	CodeTooManyRequests = "too_many_requests"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code/HTTPStatus map them back to their v11 machine codes and HTTP
// statuses.
var (
	// ErrProvideDisabled covers the enabled_<t> == false switch (403
	// provide_disabled). A nil Config is treated the same way (fail-closed).
	ErrProvideDisabled = errors.New("openapi/provide: provide_disabled")
	// ErrUnauthenticated covers the site `?key=` token gate: auth_<t> on with an
	// empty configured token (endpoint closed) or a constant-time mismatch.
	ErrUnauthenticated = errors.New("openapi/provide: unauthenticated")
	// ErrNotFound covers an unknown :type (vod/art/manga only).
	ErrNotFound = errors.New("openapi/provide: not_found")
	// ErrTooManyRequests covers the per-(type, client-ip) rate limit, fail-closed.
	ErrTooManyRequests = errors.New("openapi/provide: too_many_requests")
)

// Config reads the provide-scope site configuration (v11 ConfigService::get
// ('provide')). A nil Config means the endpoint is disabled (403) — the same
// fail-closed stance as the v11 empty config array.
//
// The v11 ConfigService schema applies defaults before any consumer reads it
// (ConfigService.php:907-926): enabled_<t> defaults to true, auth_<t> to true,
// token_<t> to "" (secret), cache_minutes_<t> to 5 (clamped [0, 1440]). The
// integration adapter MUST surface those schema defaults for Enabled /
// AuthRequired / Token. CacheMinutes is the one field where "absent" and
// "explicit 0" mean different things (absent → 5 minutes; 0 → no cache), so it
// carries an explicit presence flag and this package owns the default rather
// than trusting a zero value.
type Config interface {
	// Enabled returns enabled_<t> (the supply switch for the content type).
	// The adapter applies the v11 schema default (true) for an absent key.
	Enabled(t string) bool
	// AuthRequired returns auth_<t> (whether the site `?key=` token is enforced).
	// When false, the token gate is skipped entirely (v11 assertAuthorized). The
	// adapter applies the v11 schema default (true) for an absent key.
	AuthRequired(t string) bool
	// Token returns token_<t>. An empty token never matches, so a missing token
	// config is equivalent to "endpoint closed" for that type.
	Token(t string) string
	// CacheMinutes returns cache_minutes_<t> (the response-cache TTL in minutes)
	// and whether the key is present. When ok is false (key absent) Query falls
	// back to DefaultCacheMinutes (5, 17-open.md §E); when ok is true a value
	// <= 0 disables caching. The v11 schema default is 5 and an explicit 0 means
	// "no cache", so the presence flag is what keeps those two cases apart.
	CacheMinutes(t string) (minutes int, ok bool)
}

// Lister is the read-model dispatch boundary: it turns (type, query) into a
// paginated list using the public read models (service/vod/public for vod,
// service/catalog/publicapi for art/manga). *content.Controller satisfies it —
// its Index dispatches to exactly those models and enforces their query,
// filter, sort and visibility rules — so the provide package never re-implements
// any of them (17-open.md §A6 "不复制任何查询/过滤/可见性规则").
type Lister interface {
	Index(ctx context.Context, typ, lang, defaultLang string, query map[string]any) (content.ListResult, error)
}

// Cache is the domain-versioned response-cache boundary (v11 CacheKey). The
// domain is the content type ("vod"/"art"/"manga") so content updates that bump
// the domain invalidate every supply cache entry at once; key distinguishes
// entries within a domain (derived from the query + language). A read failure
// degrades to a miss (read-through, never fail the response); a write failure
// is fire-and-forget.
type Cache interface {
	Get(ctx context.Context, domain, key string) (payload []byte, hit bool, err error)
	Set(ctx context.Context, domain, key string, payload []byte, ttl time.Duration) error
}

// RateLimiter consumes the per-(type, client-ip) fixed-window bucket (v11
// ProvideService::assertRateLimit). It must be fail-closed: an over-limit count
// or an unavailable backend both surface as a non-nil error that Query maps to
// too_many_requests. A nil limiter disables rate limiting.
//
// The signature matches service/openapi/ingest.RateLimiter so the integrator can
// reuse one Valkey fixed-window adapter for both provide and ingest.
type RateLimiter interface {
	// Assert consumes one slot for (typ, clientIP) and returns nil when within
	// limits, or an error (over limit / backend down) otherwise.
	Assert(ctx context.Context, typ, clientIP string) error
}

// Request carries the inputs for one supply query. Key is the `?key=` site token
// ("" when absent) and is never part of the cached identity; Query is the
// remaining query (already stripped of the token) passed verbatim to the read
// models, which apply their own query/filter/visibility rules. Lang/DefaultLang
// feed the read models' i18n resolution (the site language set, v11
// Lang::getLangSet()); the integrator supplies them from the site config.
type Request struct {
	Type        string
	Key         string
	ClientIP    string
	Lang        string
	DefaultLang string
	Query       map[string]any
}

// Response is the supply list envelope (v11 ProvideService::query return shape
// {items, total, page, per_page}). Items carries the read model's concrete rows
// on a freshly built response (vod: []vodpublic.ListItem, art/manga:
// []publicapi.Item) and generic JSON values on a cache hit — both marshal to the
// same wire form.
type Response struct {
	Items   []any `json:"items"`
	Total   int   `json:"total"`
	Page    int   `json:"page"`
	PerPage int   `json:"per_page"`
}

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known rejections nor one of the delegated auth/quota/read-model
// rejections. It is the assertion hook for tests and HTTP adapters. Delegation
// goes through content.Code (which re-exports the auth/quota/vod-public/
// catalog-public codes) so the provide package stays a single-source dispatcher.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrProvideDisabled):
		return CodeProvideDisabled
	case errors.Is(err, ErrUnauthenticated):
		return CodeUnauthenticated
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	default:
		return content.Code(err)
	}
}

// HTTPStatus maps err to its HTTP status. The four site-level rejections map to
// 404/403/401/429; the application-level auth (401/403), quota (429) and
// read-model (404/422/503) rejections are delegated to content.HTTPStatus,
// which already encodes those mappings; anything else is 500.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrProvideDisabled):
		return http.StatusForbidden
	case errors.Is(err, ErrUnauthenticated):
		return http.StatusUnauthorized
	case errors.Is(err, ErrTooManyRequests):
		return http.StatusTooManyRequests
	default:
		return content.HTTPStatus(err)
	}
}
