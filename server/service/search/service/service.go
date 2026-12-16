// Package service implements the D04 SearchService.Search orchestration slice:
// the three-tier degradation pipeline that ties the search slices together
// (v11 SearchService::search / buildSearch / resolveOrderedIds,
// app/common/service/SearchService.php:289/1002/1107). It is the only slice
// that owns the ordering and the data flow across guard, query, singleflight,
// gateway, l2cache and rebuild; each of those packages owns one narrow rule set
// and explicitly leaves the wiring here (see their "left to the integrator"
// notes).
//
// The pipeline, in order (mirroring v11 SearchService::search):
//
//  1. guard.AssertAllowed — search.enabled (403 search_disabled), search.verify
//     + X-Verify-Token (403 search_verification_required), per-identity rate
//     limit + same-parameter dedupe (429 too_many_requests + Retry-After).
//  2. query.NormalizeList — key whitelist, wd trim/empty/max-length, module
//     allow-list + `all` expansion, page/per_page bounds (422 validation_failed).
//  3. Valkey response cache — a hit returns the cached result directly
//     (v11 dataCache->get before buildSearch).
//  4. gateway.Search — Meili ordered {mid,id} recall; nil (not enabled /
//     breaker open / request failed) falls back to the MySQL path (v11 "失败
//     隔离承诺").
//  5. l2cache.Read — the vod_search second-level cache fresh hit (hit_count++
//     in place) before the expensive UNION.
//  6. singleflight.Flight — the SET NX EX lock so concurrent cold queries run
//     the UNION once; a search waiter that times out is rejected 429
//     (too_many_requests + Retry-After); the winner computes, writes vod_search
//     and publishes the ordered ids for waiters.
//  7. rebuild.QueryOrderedIDs — the seven-table UNION ALL LIKE live query over
//     all seven modules (not the caller's module filter; that runs after), merged
//     by updated_at DESC, mid ASC, id DESC, truncated to MaxCachedIDs.
//  8. l2cache.Write — the atomic INSERT ... ON DUPLICATE KEY UPDATE.
//  9. rebuild.FetchRowsForPage — the second-chance visibility check
//     (status=1 AND recycled_at IS NULL) so a delisted/recycled row never
//     returns even from a stale Meili / vod_search id list.
//
// 10. Valkey response cache write.
//
// Everything is injected: the guard/gateway/l2cache/rebuild/flight
// dependencies are constructed by the integrator, the Valkey response cache is
// a narrow Get/Set boundary (ResponseCache), and the search scope config is a
// ConfigProvider. Tests run against in-memory doubles only — no real
// Valkey/MySQL/Meili is touched. The integrator still owns: the HTTP adapter
// and route, the GORM/Valkey production adapters, the content-domain version
// prefix on the cache keys (bumpDomain invalidation), the type-visibility
// (dropHiddenTypes / typeVisibleSql) filter, and the Meili config wiring
// (issues.md D04 / inventory.json D04 gaps). A component is not the whole site.
package service

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/guard"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/l2cache"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/singleflight"
)

// Factory defaults mirroring v11 ConfigService (app/common/service/
// ConfigService.php) and DataCache (app/common/service/DataCache.php).
const (
	// DefaultCacheMinutes is search.cache_minutes (the vod_search freshness
	// window) — v11 factory default 20160 (14 days, v10 vod_search_optimise
	// cache minutes).
	DefaultCacheMinutes = 20160
	// DefaultDataTTL is page_cache.data_ttl_seconds — v11 DataCache::ttl()
	// factory default 3600 seconds.
	DefaultDataTTL = 3600 * time.Second
	// DefaultVodTTLCap is DataCache::VOD_PUBLIC_MAX_TTL_SECONDS (issue #1871):
	// a result containing vod must not live longer than 600s.
	DefaultVodTTLCap = 600 * time.Second
)

// Config is the resolved `search` scope snapshot the orchestration needs. The
// zero value uses every factory default (see normalizeConfig). The guard and
// the gateway have their own config providers (enabled/verify/rate for the
// guard; meili.enabled/index_uid for the gateway); this Config only carries
// what the orchestration itself decides.
type Config struct {
	// MaxKeywordLength is search.max_length (the wd truncation bound). Values
	// < 1 fall back to the query package default (50).
	MaxKeywordLength int
	// CacheMinutes is search.cache_minutes: the vod_search freshness window
	// (clamped to >= 1 by the l2cache slice).
	CacheMinutes int
	// DataTTL is page_cache.data_ttl_seconds: the response-cache TTL for
	// results that do not contain vod. Zero -> DefaultDataTTL.
	DataTTL time.Duration
	// VodTTLCap is the response-cache TTL cap applied when the result contains
	// vod (min(DataTTL, VodTTLCap)). Zero -> DefaultVodTTLCap.
	VodTTLCap time.Duration
	// L2CacheEnabled mirrors search.vod_search_optimise containing "frontend":
	// when false the search skips the vod_search read and write and always runs
	// the live UNION (the result is identical, just uncached — v11
	// resolveOrderedIds' `!in_array('frontend', ...)` fast path).
	L2CacheEnabled bool
	// MatchColumns shapes the native match-profile identity (the vod_search key
	// suffix). The zero value yields the default identity ("").
	MatchColumns l2cache.MatchColumns
	// FlightWait / FlightPoll are the single-flight waiter window / poll
	// interval. Zero falls back to the singleflight package defaults (5s / 20ms).
	// They are exposed so tests can exercise the wait-timeout overload without
	// sleeping the production 5s.
	FlightWait time.Duration
	FlightPoll time.Duration
}

// ConfigProvider returns the resolved search config for one request. It must be
// cheap and must not panic; the service calls it once per Search.
type ConfigProvider func() Config

// ResponseCache is the Valkey response-cache boundary. The integrator wires it
// to the domain cache (CacheKey.make('search', lang, 'index:'+rest) with the
// content-domain version suffix); tests use an in-memory map. Get returns the
// cached result payload and whether a fresh value existed; Set stores it for
// ttl. The orchestrator owns the JSON encode/decode and the TTL decision
// (min(VodTTLCap, DataTTL) when vod is in the modules).
type ResponseCache interface {
	Get(ctx context.Context, key string) (value []byte, found bool, err error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
}

// Input carries one GET /api/search request: the raw query map plus the
// identity/gate inputs that are not in the query string.
type Input struct {
	// Raw is the raw query-parameter map (wd/module/page/per_page/lang).
	Raw map[string]string
	// UserID is the resolved member id (0 for guests).
	UserID int64
	// IP is the client IP used for the rate-limit identity.
	IP string
	// Lang is the resolved language (route/locale), not raw["lang"]. It feeds
	// the guard dedupe key and the response-cache key.
	Lang string
	// VerifyToken is the X-Verify-Token header value (may be empty).
	VerifyToken string
	// ExcludeTypeIDs are hidden type ids for the Meili filter and the cache key
	// (v11 search()'s excludeTypeIds, normalized to sorted unique). The MySQL
	// dropHiddenTypes filter is the integrator's concern (rebuild.go note).
	ExcludeTypeIDs []int
}

// Item is one merged search result item in the v11 public envelope shape
// (SearchService::formatItem): id/module/type_id/name/pic/pic_thumb/remarks/
// score/hits/updated_at. Module is the content module name, derived from the
// row's mid.
type Item struct {
	ID        int32     `json:"id"`
	Module    string    `json:"module"`
	TypeID    int16     `json:"type_id"`
	Name      string    `json:"name"`
	Pic       string    `json:"pic"`
	PicThumb  string    `json:"pic_thumb"`
	Remarks   string    `json:"remarks"`
	Score     float64   `json:"score"`
	Hits      int32     `json:"hits"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Result is the merged search response (v11 `{items,total,page,per_page}`).
type Result struct {
	Items   []Item `json:"items"`
	Total   int    `json:"total"`
	Page    int    `json:"page"`
	PerPage int    `json:"per_page"`
}

// Deps holds the injected dependencies for SearchService. Guard, L2, Rebuild
// are required (a nil value is a programming error that panics on first use);
// Gateway and Cache may be nil (Meili unavailable / response cache disabled);
// Flight may be nil (the UNION runs without single-flight dedupe — correct
// result, just no concurrency coalescing).
type Deps struct {
	Guard   *guard.Guard
	Gateway *gateway.MeiliGateway
	L2      *l2cache.Service
	Rebuild *rebuild.Service
	Flight  *singleflight.Flight
	Cache   ResponseCache
	Config  ConfigProvider
}

// SearchService orchestrates the D04 search three-tier degradation pipeline.
// It owns no state that must outlive a request.
type SearchService struct {
	guard   *guard.Guard
	gateway *gateway.MeiliGateway
	l2      *l2cache.Service
	rebuild *rebuild.Service
	flight  *singleflight.Flight
	cache   ResponseCache
	config  ConfigProvider
	now     func() time.Time
}

// Option configures a SearchService.
type Option func(*SearchService)

// WithClock overrides the wall clock (vod_search freshness). Tests use it for
// deterministic expiry.
func WithClock(now func() time.Time) Option {
	return func(s *SearchService) { s.now = now }
}

// New returns a SearchService from deps. A nil Config defaults to the factory
// config, and a nil Cache disables the response cache (a miss on every read, a
// no-op write).
func New(deps Deps, opts ...Option) *SearchService {
	s := &SearchService{
		guard:   deps.Guard,
		gateway: deps.Gateway,
		l2:      deps.L2,
		rebuild: deps.Rebuild,
		flight:  deps.Flight,
		cache:   deps.Cache,
		config:  deps.Config,
		now:     time.Now,
	}
	if s.config == nil {
		s.config = func() Config { return Config{} }
	}
	if s.cache == nil {
		s.cache = nopCache{}
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// nopCache disables the response cache when no ResponseCache is wired.
type nopCache struct{}

func (nopCache) Get(context.Context, string) ([]byte, bool, error) { return nil, false, nil }
func (nopCache) Set(context.Context, string, []byte, time.Duration) error {
	return nil
}

// normalizeConfig fills the factory defaults for the orchestration's own
// decisions. The guard/gateway config providers own their own defaults.
func normalizeConfig(cfg Config) Config {
	if cfg.CacheMinutes < 1 {
		cfg.CacheMinutes = DefaultCacheMinutes
	}
	if cfg.DataTTL <= 0 {
		cfg.DataTTL = DefaultDataTTL
	}
	if cfg.VodTTLCap <= 0 {
		cfg.VodTTLCap = DefaultVodTTLCap
	}
	return cfg
}
